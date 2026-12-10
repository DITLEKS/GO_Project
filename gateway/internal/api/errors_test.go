package api

import (
	"errors"
	"net/http"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Every gRPC code from Ledger must become the agreed HTTP status.
func TestGRPCCodesMapToHTTPStatuses(t *testing.T) {
	for _, tc := range []struct {
		name    string
		err     error
		status  int
		message string
	}{
		{"invalid_argument", status.Error(codes.InvalidArgument, "bad amount"), http.StatusBadRequest, "bad amount"},
		{"failed_precondition", status.Error(codes.FailedPrecondition, "budget exceeded"), http.StatusConflict, "budget exceeded"},
		{"aborted", status.Error(codes.Aborted, "budget exceeded"), http.StatusConflict, "budget exceeded"},
		{"deadline_exceeded", status.Error(codes.DeadlineExceeded, "slow"), http.StatusGatewayTimeout, timeoutMessage},
		{"canceled", status.Error(codes.Canceled, "gone"), http.StatusGatewayTimeout, timeoutMessage},
		{"internal", status.Error(codes.Internal, "secret details"), http.StatusInternalServerError, "internal server error"},
		{"unavailable", status.Error(codes.Unavailable, "ledger down"), http.StatusInternalServerError, "internal server error"},
		{"plain_error", errors.New("boom"), http.StatusInternalServerError, "internal server error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeLedger()
			f.failWith = tc.err
			h := newTestRouter(f)
			for _, req := range []struct{ method, path, body string }{
				{"GET", "/api/transactions", ""},
				{"GET", "/api/budgets", ""},
				{"POST", "/api/transactions", `{"amount":-1,"category":"еда"}`},
				{"POST", "/api/budgets", `{"category":"еда","limit":1}`},
				{"POST", "/api/transactions/bulk", `[{"amount":-1,"category":"еда"}]`},
			} {
				requireError(t, doRequest(h, req.method, req.path, req.body), tc.status, tc.message)
			}
		})
	}
}

func TestReportInvalidArgumentIsFixedMessage(t *testing.T) {
	f := newFakeLedger()
	h := newTestRouter(f)
	// from > to is rejected by Ledger with InvalidArgument; the HTTP message stays the documented one.
	requireError(t, doRequest(h, "GET", "/api/reports/summary?from=2026-12-01&to=2026-11-01", ""), http.StatusBadRequest, reportRangeMessage)
	f.failWith = status.Error(codes.Internal, "x")
	requireError(t, doRequest(h, "GET", "/api/reports/summary?from=2026-11-01&to=2026-12-01", ""), http.StatusInternalServerError, "internal server error")
}
