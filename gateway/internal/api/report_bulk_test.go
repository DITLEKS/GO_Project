package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	ledgerv1 "github.com/DITLEKS/GO_Project/gateway/ledger/v1"
)

func TestReportSummaryHTTP(t *testing.T) {
	h, _ := newRouter(t)
	requireJSON(t, doRequest(h, http.MethodPost, "/api/budgets", `{"category":"еда","limit":1000}`), http.StatusCreated)
	requireJSON(t, doRequest(h, http.MethodPost, "/api/transactions", `{"amount":-125.50,"category":"еда","date":"2026-11-01"}`), http.StatusCreated)
	requireJSON(t, doRequest(h, http.MethodPost, "/api/transactions", `{"amount":300,"category":"зарплата","date":"2026-11-02"}`), http.StatusCreated)
	rec := doRequest(h, http.MethodGet, "/api/reports/summary?from=2026-11-01&to=2026-11-30", "")
	requireJSON(t, rec, http.StatusOK)
	report := decodeBody[ReportSummaryResponse](t, rec)
	if report.Expenses != 125.50 || report.Income != 300 || report.Balance != 174.50 || len(report.Categories) != 2 {
		t.Fatalf("unexpected report: %+v", report)
	}
	// Categories come from a map on the wire, so Gateway must return them sorted.
	if report.Categories[0].Category != "еда" || report.Categories[0].Total != -125.50 || report.Categories[1].Category != "зарплата" {
		t.Fatalf("categories: %+v", report.Categories)
	}
	if report.From != "2026-11-01" || report.To != "2026-11-30" {
		t.Fatalf("range: %+v", report)
	}
	for _, query := range []string{"", "?from=no&to=2026-11-30", "?from=2026-12-01&to=2026-11-01"} {
		requireError(t, doRequest(h, http.MethodGet, "/api/reports/summary"+query, ""), http.StatusBadRequest, "")
	}
	requireError(t, doRequest(h, http.MethodPost, "/api/reports/summary", ""), http.StatusMethodNotAllowed, "method not allowed")
}

func TestEmptyReportHasEmptyCategoriesArray(t *testing.T) {
	h, _ := newRouter(t)
	rec := doRequest(h, http.MethodGet, "/api/reports/summary?from=2026-11-01&to=2026-11-30", "")
	requireJSON(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"categories":[]`) {
		t.Fatal(rec.Body.String())
	}
}

func TestBulkImportHandler(t *testing.T) {
	stub := newFakeLedger()
	stub.importRes = &ledgerv1.ImportTransactionsResponse{Accepted: 2, Rejected: 1, Errors: []*ledgerv1.ImportError{{Index: 1, Error: "budget exceeded"}}}
	h := newTestRouterWithTimeout(stub, time.Second)
	body := `[{"amount":-10,"category":" еда ","description":"обед","date":"2026-11-01"},{"amount":-99,"category":"еда"},{"amount":5,"category":"подарок"}]`
	rec := doRequest(h, "POST", "/api/transactions/bulk?workers=2", body)
	// Partial rejection is still 200: the client gets the full report.
	requireJSON(t, rec, http.StatusOK)
	got := decodeBody[ImportResult](t, rec)
	if got.Accepted != 2 || got.Rejected != 1 || len(got.Errors) != 1 || got.Errors[0] != (ImportError{Index: 1, Error: "budget exceeded"}) {
		t.Fatalf("unexpected summary: %+v", got)
	}
	if stub.importReq.GetWorkers() != 2 || len(stub.importReq.GetTransactions()) != 3 {
		t.Fatalf("ledger got %v", stub.importReq)
	}
	first := stub.importReq.GetTransactions()[0]
	if first.GetAmount() != -10 || first.GetCategory() != "еда" || first.GetDescription() != "обед" || first.GetDate() != "2026-11-01" {
		t.Fatalf("first transaction: %v", first)
	}

	// Without ?workers the Ledger default is used (0 is passed down).
	stub.importRes = &ledgerv1.ImportTransactionsResponse{}
	rec = doRequest(h, "POST", "/api/transactions/bulk", `[]`)
	requireJSON(t, rec, http.StatusOK)
	if stub.importReq.GetWorkers() != 0 || len(stub.importReq.GetTransactions()) != 0 {
		t.Fatalf("ledger got %v", stub.importReq)
	}
	if !strings.Contains(rec.Body.String(), `"errors":[]`) {
		t.Fatalf("errors must be an empty array: %s", rec.Body.String())
	}
}

func TestBulkImportValidation(t *testing.T) {
	h, _ := newRouter(t)
	for _, tc := range []struct{ name, path, body string }{
		{"workers_zero", "/api/transactions/bulk?workers=0", `[]`},
		{"workers_too_many", "/api/transactions/bulk?workers=9", `[]`},
		{"workers_nan", "/api/transactions/bulk?workers=x", `[]`},
		{"not_array", "/api/transactions/bulk", `{}`},
		{"null", "/api/transactions/bulk", `null`},
		{"bad_json", "/api/transactions/bulk", `[`},
	} {
		t.Run(tc.name, func(t *testing.T) { requireError(t, doRequest(h, "POST", tc.path, tc.body), http.StatusBadRequest, "") })
	}
	requireError(t, doRequest(h, "GET", "/api/transactions/bulk", ""), http.StatusMethodNotAllowed, "method not allowed")
}
