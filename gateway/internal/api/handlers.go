package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	authv1 "github.com/DITLEKS/GO_Project/gateway/auth/v1"
	ledgerv1 "github.com/DITLEKS/GO_Project/gateway/ledger/v1"
)

const (
	contentTypeJSON    = "application/json; charset=utf-8"
	maxBodyBytes       = 1 << 20
	reportRangeMessage = "from/to must be YYYY-MM-DD and from <= to"
)

// Handler depends only on the generated gRPC client of Ledger.
// Validation, the budget rule and storage live on the other side of the wire.
type Handler struct {
	ledger ledgerv1.LedgerServiceClient
	// auth is the Auth gRPC client; verifier validates JWTs locally. Both are set by WithAuth.
	auth     authv1.AuthServiceClient
	verifier *Verifier
	// importTimeout is the deadline of the CSV import endpoint.
	importTimeout time.Duration
	// ready reports whether Ledger can serve requests (used by /ready); nil means always ready.
	ready func(ctx context.Context) error
}

func NewHandler(client ledgerv1.LedgerServiceClient) *Handler { return &Handler{ledger: client} }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", contentTypeJSON)
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("ошибка записи ответа: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, ErrorResponse{Error: msg})
}

func methodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	writeError(w, http.StatusMethodNotAllowed, "method not allowed")
}

func notFound(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusNotFound, "not found")
}

func ping(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "pong"})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("после JSON-объекта есть лишние данные")
	}
	return nil
}

// isCancelled reports whether the call failed because the request context
// was cancelled or its timeout expired (locally or on the gRPC side).
func isCancelled(r *http.Request, code codes.Code, err error) bool {
	return code == codes.DeadlineExceeded || code == codes.Canceled ||
		errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || r.Context().Err() != nil
}

// writeServiceError maps gRPC errors of Ledger to the HTTP contract:
//
//	InvalidArgument              -> 400 with the validation message
//	FailedPrecondition / Aborted -> 409 "budget exceeded"
//	DeadlineExceeded / Canceled  -> 504
//	everything else              -> 500
func writeServiceError(w http.ResponseWriter, r *http.Request, op string, err error) {
	st, _ := status.FromError(err)
	switch {
	case st.Code() == codes.InvalidArgument:
		writeError(w, http.StatusBadRequest, st.Message())
	case st.Code() == codes.FailedPrecondition || st.Code() == codes.Aborted:
		writeError(w, http.StatusConflict, "budget exceeded")
	case isCancelled(r, st.Code(), err):
		log.Printf("%s прерван по таймауту/отмене: %v", op, err)
		writeError(w, http.StatusGatewayTimeout, timeoutMessage)
	default:
		log.Printf("неожиданная ошибка %s: %v", op, err)
		writeError(w, http.StatusInternalServerError, "internal server error")
	}
}

func (h *Handler) Transactions(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.listTransactions(w, r)
	case http.MethodPost:
		h.createTransaction(w, r)
	default:
		methodNotAllowed(w, "GET, POST")
	}
}

func (h *Handler) Budgets(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.listBudgets(w, r)
	case http.MethodPost:
		h.createBudget(w, r)
	default:
		methodNotAllowed(w, "GET, POST")
	}
}

func (h *Handler) createTransaction(w http.ResponseWriter, r *http.Request) {
	var req CreateTransactionRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный JSON: "+err.Error())
		return
	}
	created, err := h.ledger.AddTransaction(r.Context(), req.ToProto())
	if err != nil {
		writeServiceError(w, r, "AddTransaction", err)
		return
	}
	writeJSON(w, http.StatusCreated, NewTransactionResponse(created))
}

func (h *Handler) listTransactions(w http.ResponseWriter, r *http.Request) {
	resp, err := h.ledger.ListTransactions(r.Context(), &emptypb.Empty{})
	if err != nil {
		writeServiceError(w, r, "ListTransactions", err)
		return
	}
	writeJSON(w, http.StatusOK, NewTransactionResponses(resp.GetTransactions()))
}

func (h *Handler) createBudget(w http.ResponseWriter, r *http.Request) {
	var req CreateBudgetRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный JSON: "+err.Error())
		return
	}
	saved, err := h.ledger.SetBudget(r.Context(), req.ToProto())
	if err != nil {
		writeServiceError(w, r, "SetBudget", err)
		return
	}
	writeJSON(w, http.StatusCreated, NewBudgetResponse(saved))
}

func (h *Handler) listBudgets(w http.ResponseWriter, r *http.Request) {
	resp, err := h.ledger.ListBudgets(r.Context(), &emptypb.Empty{})
	if err != nil {
		writeServiceError(w, r, "ListBudgets", err)
		return
	}
	writeJSON(w, http.StatusOK, NewBudgetResponses(resp.GetBudgets()))
}

// ReportSummary: GET /api/reports/summary?from=YYYY-MM-DD&to=YYYY-MM-DD.
// Bad dates → 400; cancellation or timeout → 504.
func (h *Handler) ReportSummary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	fromRaw, toRaw := r.URL.Query().Get("from"), r.URL.Query().Get("to")
	_, errFrom := time.Parse("2006-01-02", fromRaw)
	_, errTo := time.Parse("2006-01-02", toRaw)
	if errFrom != nil || errTo != nil {
		writeError(w, http.StatusBadRequest, reportRangeMessage)
		return
	}
	report, err := h.ledger.GetReportSummary(r.Context(), &ledgerv1.ReportSummaryRequest{From: fromRaw, To: toRaw})
	if err != nil {
		if status.Code(err) == codes.InvalidArgument {
			writeError(w, http.StatusBadRequest, reportRangeMessage)
			return
		}
		writeServiceError(w, r, "GetReportSummary", err)
		return
	}
	writeJSON(w, http.StatusOK, NewReportSummaryResponse(report))
}

// readyTimeout limits one readiness probe.
const readyTimeout = time.Second

// Ready: GET /ready. 200 when Ledger answers its gRPC health check, 503 otherwise
// (also while Gateway is shutting down). /ping only says the process is alive.
func (h *Handler) Ready(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	if h.ready != nil {
		ctx, cancel := context.WithTimeout(r.Context(), readyTimeout)
		defer cancel()
		if err := h.ready(ctx); err != nil {
			log.Printf("ready: not ready: %v", err)
			writeError(w, http.StatusServiceUnavailable, "not ready")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}
