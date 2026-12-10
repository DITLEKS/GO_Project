package api

import (
	"context"
	"net/http"
	"time"

	authv1 "github.com/DITLEKS/GO_Project/gateway/auth/v1"
	ledgerv1 "github.com/DITLEKS/GO_Project/gateway/ledger/v1"
)

// DefaultImportTimeout is the deadline of POST /api/transactions/import (GATEWAY_IMPORT_TIMEOUT).
const DefaultImportTimeout = 30 * time.Second

// Option customizes the router.
type Option func(*Handler)

// WithReadiness sets the check behind GET /ready.
// check returns nil when Ledger can serve requests.
func WithReadiness(check func(ctx context.Context) error) Option {
	return func(h *Handler) { h.ready = check }
}

// WithAuth enables authentication: the Auth gRPC client serves /api/auth/* and the verifier
// protects every other /api/ route. Without it all protected routes answer 401 (fail closed).
func WithAuth(client authv1.AuthServiceClient, v *Verifier) Option {
	return func(h *Handler) { h.auth, h.verifier = client, v }
}

// WithImportTimeout overrides the deadline of the CSV import endpoint.
func WithImportTimeout(d time.Duration) Option {
	return func(h *Handler) { h.importTimeout = d }
}

// NewRouter builds the HTTP routes on top of the Ledger gRPC client.
// The request timeout comes from GATEWAY_REQUEST_TIMEOUT (default 2s).
func NewRouter(client ledgerv1.LedgerServiceClient, opts ...Option) http.Handler {
	return NewRouterWithTimeout(client, RequestTimeout(), opts...)
}

// NewRouterWithTimeout is NewRouter with an explicit request timeout.
//
// Public:    /ping, /ready, /docs, /openapi.yaml, /api/auth/register, /api/auth/login.
// Protected: everything else under /api/ (JWT Bearer token required).
// The Timeout middleware wraps every /api/ route; its context is the gRPC deadline.
func NewRouterWithTimeout(client ledgerv1.LedgerServiceClient, timeout time.Duration, opts ...Option) http.Handler {
	h := NewHandler(client)
	h.importTimeout = ImportTimeout()
	for _, opt := range opts {
		opt(h)
	}
	authenticate := Authenticate(h.verifier)

	protected := http.NewServeMux()
	protected.HandleFunc("/transactions", h.Transactions)
	protected.HandleFunc("/transactions/bulk", h.TransactionsBulk)
	protected.HandleFunc("/transactions/export.csv", h.ExportCSV)
	protected.HandleFunc("/budgets", h.Budgets)
	protected.HandleFunc("/reports/summary", h.ReportSummary)
	protected.HandleFunc("/", notFound)

	public := http.NewServeMux()
	public.HandleFunc("/auth/register", h.Register)
	public.HandleFunc("/auth/login", h.Login)
	public.HandleFunc("/auth/", notFound)

	apiMux := http.NewServeMux()
	apiMux.Handle("/auth/", public)
	apiMux.Handle("/", authenticate(protected))

	mux := http.NewServeMux()
	// CSV import may take longer than a normal request, so it has its own deadline.
	mux.Handle("/api/transactions/import", http.StripPrefix("/api", Timeout(h.importTimeout)(authenticate(http.HandlerFunc(h.ImportCSV)))))
	mux.Handle("/api/", http.StripPrefix("/api", Timeout(timeout)(apiMux)))
	mux.HandleFunc("/ping", ping)
	mux.HandleFunc("/ready", h.Ready)
	mux.HandleFunc("/docs", docsPage)
	mux.HandleFunc("/openapi.yaml", openAPISpec)
	mux.HandleFunc("/", notFound)
	return Chain(mux, Logging, SecurityHeaders, JSONContentType)
}
