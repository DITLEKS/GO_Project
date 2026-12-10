// Ledger gRPC server: business logic + PostgreSQL + Redis behind LedgerService.
//
// Environment:
//
//	LEDGER_GRPC_PORT  listen port, default 50051 (the server listens on 0.0.0.0)
//	LEDGER_METRICS_PORT  HTTP port of GET /metrics (cache counters), default 9091
//	SHUTDOWN_TIMEOUT  time given to in-flight RPCs on SIGTERM/SIGINT, default 10s
//	DATABASE_URL      PostgreSQL DSN (or DB_HOST/DB_PORT/DB_USER/DB_PASS/DB_NAME)
//	REDIS_ADDR, REDIS_DB, REDIS_PASSWORD  cache of reports and budgets (fail-open)
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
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

	"github.com/DITLEKS/GO_Project/ledger/internal/app"
	"github.com/DITLEKS/GO_Project/ledger/internal/grpcserver"
	ledgerv1 "github.com/DITLEKS/GO_Project/ledger/ledger/v1"
)

const (
	defaultPort            = "50051"
	defaultMetricsPort     = "9091"
	defaultShutdownTimeout = 10 * time.Second
	readinessInterval      = 2 * time.Second
	readinessTimeout       = time.Second
)

func listenAddr() (string, error) {
	port := os.Getenv("LEDGER_GRPC_PORT")
	if port == "" {
		port = defaultPort
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("LEDGER_GRPC_PORT=%q is not a valid port", port)
	}
	return net.JoinHostPort("0.0.0.0", port), nil
}

func shutdownTimeout() time.Duration {
	raw := os.Getenv("SHUTDOWN_TIMEOUT")
	if raw == "" {
		return defaultShutdownTimeout
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		log.Printf("SHUTDOWN_TIMEOUT=%q is not a positive duration; using %s", raw, defaultShutdownTimeout)
		return defaultShutdownTimeout
	}
	return d
}

// serveMetrics exposes GET /metrics with the cache counters on LEDGER_METRICS_PORT.
func serveMetrics(metrics http.Handler) (stop func(), err error) {
	port := os.Getenv("LEDGER_METRICS_PORT")
	if port == "" {
		port = defaultMetricsPort
	}
	lis, err := net.Listen("tcp", net.JoinHostPort("0.0.0.0", port))
	if err != nil {
		return nil, fmt.Errorf("listen for metrics on port %q: %w", port, err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", metrics)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := srv.Serve(lis); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("Ledger: metrics server: %v", err)
		}
	}()
	log.Printf("Ledger metrics on :%s/metrics", port)
	return func() { _ = srv.Close() }, nil
}

// logUnary logs every RPC with its status code: this is how you see in the
// logs that the HTTP requests really reach Ledger over gRPC.
func logUnary(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	start := time.Now()
	resp, err := next(ctx, req)
	log.Printf("grpc %s code=%s duration=%s", info.FullMethod, status.Code(err), time.Since(start).Round(time.Microsecond))
	return resp, err
}

// watchReadiness mirrors the database state into the gRPC health service.
func watchReadiness(ctx context.Context, h *health.Server, ping func(context.Context) error) {
	ticker := time.NewTicker(readinessInterval)
	defer ticker.Stop()
	last := healthpb.HealthCheckResponse_SERVING
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pctx, cancel := context.WithTimeout(ctx, readinessTimeout)
			err := ping(pctx)
			cancel()
			if ctx.Err() != nil {
				return // shutting down: do not report a false NOT_SERVING
			}
			state := healthpb.HealthCheckResponse_SERVING
			if err != nil {
				state = healthpb.HealthCheckResponse_NOT_SERVING
			}
			if state != last {
				log.Printf("Ledger readiness changed: %s (db ping: %v)", state, err)
				last = state
			}
			h.SetServingStatus("", state)
			h.SetServingStatus(ledgerv1.LedgerService_ServiceDesc.ServiceName, state)
		}
	}
}

func run() error {
	addr, err := listenAddr()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	svc, ping, metrics, closeFn, err := app.NewServer(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if err := closeFn(); err != nil {
			log.Printf("Ledger: closing resources: %v", err)
		}
	}()

	stopMetrics, err := serveMetrics(metrics)
	if err != nil {
		return err
	}
	defer stopMetrics()

	lis, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}
	srv := grpc.NewServer(grpc.ChainUnaryInterceptor(logUnary, grpcserver.UserInterceptor))
	ledgerv1.RegisterLedgerServiceServer(srv, grpcserver.New(svc))
	hs := health.NewServer()
	healthpb.RegisterHealthServer(srv, hs)
	hs.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	hs.SetServingStatus(ledgerv1.LedgerService_ServiceDesc.ServiceName, healthpb.HealthCheckResponse_SERVING)

	watchCtx, stopWatch := context.WithCancel(ctx)
	defer stopWatch()
	go watchReadiness(watchCtx, hs, ping)

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(lis) }()
	log.Printf("Ledger gRPC server listening on %s", addr)

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	// Graceful shutdown: stop being ready, let running RPCs finish, then force.
	log.Print("Ledger: shutdown signal received, draining RPCs")
	stopWatch()
	hs.Shutdown()
	stopped := make(chan struct{})
	go func() { srv.GracefulStop(); close(stopped) }()
	select {
	case <-stopped:
		log.Print("Ledger: all RPCs finished, stopped gracefully")
	case <-time.After(shutdownTimeout()):
		log.Print("Ledger: shutdown timeout, forcing stop")
		srv.Stop()
	}
	return nil
}

// healthcheck is used by the Compose healthcheck: `ledger healthcheck` asks the
// local server for its gRPC health status and exits 0 only when it is SERVING.
func healthcheck() error {
	port := os.Getenv("LEDGER_GRPC_PORT")
	if port == "" {
		port = defaultPort
	}
	conn, err := grpc.NewClient(net.JoinHostPort("127.0.0.1", port), grpc.WithTransportCredentials(insecure.NewCredentials()))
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
		log.Fatalf("Ledger startup failed: %v", err)
	}
}
