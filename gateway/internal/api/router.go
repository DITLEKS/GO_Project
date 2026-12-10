package api

import (
	"context"
	"net/http"
	"time"

	ledgerv1 "github.com/DITLEKS/GO_Project/gateway/ledger/v1"
)

// Option customizes the router.
type Option func(*Handler)

// WithReadiness sets the check behind GET /ready.
// check returns nil when Ledger can serve requests.
func WithReadiness(check func(ctx context.Context) error) Option {
	return func(h *Handler) { h.ready = check }
}

// NewRouter builds the HTTP routes on top of the Ledger gRPC client.
// The request timeout comes from GATEWAY_REQUEST_TIMEOUT (default 2s).
func NewRouter(client ledgerv1.LedgerServiceClient, opts ...Option) http.Handler {
	return NewRouterWithTimeout(client, RequestTimeout(), opts...)
}

// NewRouterWithTimeout is NewRouter with an explicit request timeout.
// The Timeout middleware wraps every /api/ route; its context is what the
// gRPC calls use as deadline.
func NewRouterWithTimeout(client ledgerv1.LedgerServiceClient, timeout time.Duration, opts ...Option) http.Handler {
	h := NewHandler(client)
	for _, opt := range opts {
		opt(h)
	}
	apiMux := http.NewServeMux()
	apiMux.HandleFunc("/transactions", h.Transactions)
	apiMux.HandleFunc("/transactions/bulk", h.TransactionsBulk)
	apiMux.HandleFunc("/budgets", h.Budgets)
	apiMux.HandleFunc("/reports/summary", h.ReportSummary)
	apiMux.HandleFunc("/", notFound)
	mux := http.NewServeMux()
	mux.Handle("/api/", http.StripPrefix("/api", Timeout(timeout)(apiMux)))
	mux.HandleFunc("/ping", ping)
	mux.HandleFunc("/ready", h.Ready)
	mux.HandleFunc("/", notFound)
	return Chain(mux, Logging, JSONContentType)
}
