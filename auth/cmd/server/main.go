// Auth gRPC server: registration and login, issues JWT access tokens.
//
// Environment:
//
//	AUTH_GRPC_PORT   listen port, default 50052
//	SHUTDOWN_TIMEOUT time given to in-flight RPCs on SIGTERM/SIGINT, default 10s
//	DATABASE_URL     PostgreSQL DSN (or DB_HOST/DB_PORT/DB_USER/DB_PASS/DB_NAME)
//	JWT_SECRET       HMAC secret, at least 32 characters (the same value as in Gateway)
//	JWT_TTL          token lifetime, default 24h
package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"

	authv1 "github.com/DITLEKS/GO_Project/auth/auth/v1"
	"github.com/DITLEKS/GO_Project/auth/internal/app"
	"github.com/DITLEKS/GO_Project/auth/internal/grpcserver"
)

const (
	defaultPort            = "50052"
	defaultShutdownTimeout = 10 * time.Second
	readinessInterval      = 2 * time.Second
)

func port() (string, error) {
	p := os.Getenv("AUTH_GRPC_PORT")
	if p == "" {
		p = defaultPort
	}
	if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("AUTH_GRPC_PORT=%q is not a valid port", p)
	}
	return p, nil
}

func shutdownTimeout() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("SHUTDOWN_TIMEOUT")); err == nil && d > 0 {
		return d
	}
	return defaultShutdownTimeout
}

// logUnary logs the method and the status code only: requests contain passwords and are never logged.
func logUnary(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	start := time.Now()
	resp, err := next(ctx, req)
	log.Printf("grpc %s code=%s duration=%s", info.FullMethod, status.Code(err), time.Since(start).Round(time.Microsecond))
	return resp, err
}

func watchReadiness(ctx context.Context, h *health.Server, ping func(context.Context) error) {
	ticker := time.NewTicker(readinessInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pctx, cancel := context.WithTimeout(ctx, time.Second)
			err := ping(pctx)
			cancel()
			if ctx.Err() != nil {
				return
			}
			state := healthpb.HealthCheckResponse_SERVING
			if err != nil {
				state = healthpb.HealthCheckResponse_NOT_SERVING
			}
			h.SetServingStatus("", state)
			h.SetServingStatus(authv1.AuthService_ServiceDesc.ServiceName, state)
		}
	}
}

func run() error {
	p, err := port()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	svc, ping, closeFn, err := app.Build(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if err := closeFn(); err != nil {
			log.Printf("Auth: closing resources: %v", err)
		}
	}()

	lis, err := net.Listen("tcp", net.JoinHostPort("0.0.0.0", p))
	if err != nil {
		return err
	}
	srv := grpc.NewServer(grpc.UnaryInterceptor(logUnary))
	authv1.RegisterAuthServiceServer(srv, grpcserver.New(svc))
	hs := health.NewServer()
	healthpb.RegisterHealthServer(srv, hs)
	hs.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	hs.SetServingStatus(authv1.AuthService_ServiceDesc.ServiceName, healthpb.HealthCheckResponse_SERVING)

	watchCtx, stopWatch := context.WithCancel(ctx)
	defer stopWatch()
	go watchReadiness(watchCtx, hs, ping)

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(lis) }()
	log.Printf("Auth gRPC server listening on %s", lis.Addr())

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}
	log.Print("Auth: shutdown signal received, draining RPCs")
	stopWatch()
	hs.Shutdown()
	stopped := make(chan struct{})
	go func() { srv.GracefulStop(); close(stopped) }()
	select {
	case <-stopped:
		log.Print("Auth: stopped gracefully")
	case <-time.After(shutdownTimeout()):
		log.Print("Auth: shutdown timeout, forcing stop")
		srv.Stop()
	}
	return nil
}

// healthcheck is used by the Compose healthcheck: exit 0 only if the local server is SERVING.
func healthcheck() error {
	p, err := port()
	if err != nil {
		return err
	}
	conn, err := grpc.NewClient(net.JoinHostPort("127.0.0.1", p), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return err
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	resp, err := healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{})
	if err != nil {
		return err
	}
	if resp.GetStatus() != healthpb.HealthCheckResponse_SERVING {
		return fmt.Errorf("status %s", resp.GetStatus())
	}
	return nil
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		if err := healthcheck(); err != nil {
			fmt.Fprintln(os.Stderr, "unhealthy:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		log.Fatalf("Auth startup failed: %v", err)
	}
}
