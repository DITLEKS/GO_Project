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
	"sync/atomic"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	"github.com/DITLEKS/GO_Project/gateway/internal/api"
	ledgerv1 "github.com/DITLEKS/GO_Project/gateway/ledger/v1"
)

const (
	defaultLedgerAddr      = "localhost:50051"
	defaultPort            = "8080"
	defaultShutdownTimeout = 10 * time.Second
	startupProbeTimeout    = 5 * time.Second
)

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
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

func run() error {
	ledgerAddr := envOr("LEDGER_ADDR", defaultLedgerAddr)
	port := envOr("GATEWAY_PORT", defaultPort)
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("GATEWAY_PORT=%q is not a valid port", port)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// The client is lazy and reconnects by itself, so Gateway can start before Ledger.
	conn, err := grpc.NewClient(ledgerAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return fmt.Errorf("create Ledger gRPC client for LEDGER_ADDR=%q: %w", ledgerAddr, err)
	}
	defer conn.Close()
	client := ledgerv1.NewLedgerServiceClient(conn)
	health := healthpb.NewHealthClient(conn)

	var shuttingDown atomic.Bool
	ready := func(ctx context.Context) error {
		if shuttingDown.Load() {
			return errors.New("gateway is shutting down")
		}
		resp, err := health.Check(ctx, &healthpb.HealthCheckRequest{})
		if err != nil {
			return fmt.Errorf("ledger health check: %w", err)
		}
		if resp.GetStatus() != healthpb.HealthCheckResponse_SERVING {
			return fmt.Errorf("ledger status is %s", resp.GetStatus())
		}
		return nil
	}

	probeCtx, cancelProbe := context.WithTimeout(ctx, startupProbeTimeout)
	if err := ready(probeCtx); err != nil {
		log.Printf("Gateway: Ledger at %s is not reachable yet (%v); /ready will answer 503 until it is", ledgerAddr, err)
	} else {
		log.Printf("Gateway: connected to Ledger at LEDGER_ADDR=%s", ledgerAddr)
	}
	cancelProbe()

	srv := &http.Server{
		Addr:              net.JoinHostPort("", port),
		Handler:           api.NewRouter(client, api.WithReadiness(ready)),
		ReadHeaderTimeout: 5 * time.Second,
	}
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe() }()
	log.Printf("Gateway HTTP server started on :%s (Ledger via gRPC at %s)", port, ledgerAddr)

	select {
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		// Graceful shutdown: /ready turns 503, running requests are given time to finish.
		log.Print("Gateway: shutdown signal received, draining HTTP requests")
		shuttingDown.Store(true)
		shutdown, cancel := context.WithTimeout(context.Background(), shutdownTimeout())
		defer cancel()
		if err := srv.Shutdown(shutdown); err != nil {
			_ = srv.Close()
			return err
		}
		log.Print("Gateway: stopped gracefully")
		return nil
	}
}

func main() {
	if err := run(); err != nil {
		log.Fatalf("Gateway startup failed: %v", err)
	}
}
