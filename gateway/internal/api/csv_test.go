package api

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	ledgerv1 "github.com/DITLEKS/GO_Project/gateway/ledger/v1"
)

func csvRequest(h http.Handler, method, path, contentType, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+tokenFor(testUserID))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestExportCSV(t *testing.T) {
	h, f := newRouter(t)
	rec := doRequest(h, "GET", "/api/transactions/export.csv?from=2026-11-01&to=2026-11-30", "")
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") {
		t.Fatalf("Content-Type %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") || !strings.Contains(cd, "transactions.csv") {
		t.Fatalf("Content-Disposition %q", cd)
	}
	if !strings.HasPrefix(rec.Body.String(), "date,amount,category,description\n") {
		t.Fatalf("body %q", rec.Body)
	}
	if f.exportReq.GetFrom() != "2026-11-01" || f.exportReq.GetTo() != "2026-11-30" {
		t.Fatalf("Ledger got %v", f.exportReq)
	}
	if rec := doRequest(h, "POST", "/api/transactions/export.csv", ""); rec.Code != 405 {
		t.Fatalf("POST: %d", rec.Code)
	}
}

func TestExportCSVMapsErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"bad dates", status.Error(codes.InvalidArgument, "from must be in YYYY-MM-DD format"), 400},
		{"internal", status.Error(codes.Internal, "boom"), 500},
		{"deadline", status.Error(codes.DeadlineExceeded, "slow"), 504},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, f := newRouter(t)
			f.failWith = tc.err
			requireJSON(t, doRequest(h, "GET", "/api/transactions/export.csv", ""), tc.want)
		})
	}
}

func TestImportCSVRawBody(t *testing.T) {
	h, f := newRouter(t)
	f.importRes = &ledgerv1.ImportTransactionsResponse{Accepted: 2, Rejected: 1, Errors: []*ledgerv1.ImportError{{Index: 4, Error: `invalid amount "x"`}}}
	body := "date,amount,category\n2026-11-01,-5,food\n"
	rec := csvRequest(h, "POST", "/api/transactions/import?workers=3", "text/csv", body)
	requireJSON(t, rec, 200)
	res := decodeBody[ImportResult](t, rec)
	if res.Accepted != 2 || res.Rejected != 1 || len(res.Errors) != 1 || res.Errors[0].Index != 4 {
		t.Fatalf("%+v", res)
	}
	if string(f.importCSVReq.GetCsv()) != body || f.importCSVReq.GetWorkers() != 3 {
		t.Fatalf("Ledger got %q workers=%d", f.importCSVReq.GetCsv(), f.importCSVReq.GetWorkers())
	}
	if f.lastUser != testUserID {
		t.Fatalf("user %d did not reach Ledger", f.lastUser)
	}
}

func TestImportCSVMultipart(t *testing.T) {
	h, f := newRouter(t)
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, _ := mw.CreateFormFile("file", "my.csv")
	_, _ = part.Write([]byte("date,amount,category\n2026-11-01,-5,food\n"))
	_ = mw.Close()
	rec := csvRequest(h, "POST", "/api/transactions/import", mw.FormDataContentType(), buf.String())
	requireJSON(t, rec, 200)
	if !strings.Contains(string(f.importCSVReq.GetCsv()), "2026-11-01,-5,food") {
		t.Fatalf("Ledger got %q", f.importCSVReq.GetCsv())
	}

	var wrong bytes.Buffer
	mw = multipart.NewWriter(&wrong)
	part, _ = mw.CreateFormField("other")
	_, _ = part.Write([]byte("x"))
	_ = mw.Close()
	requireJSON(t, csvRequest(h, "POST", "/api/transactions/import", mw.FormDataContentType(), wrong.String()), 400)
}

func TestImportCSVRejectsBadRequests(t *testing.T) {
	tests := []struct {
		name, method, path, body string
		failWith                 error
		want                     int
	}{
		{"workers out of range", "POST", "/api/transactions/import?workers=99", "a", nil, 400},
		{"workers not a number", "POST", "/api/transactions/import?workers=x", "a", nil, 400},
		{"too large", "POST", "/api/transactions/import", strings.Repeat("a", maxCSVBytes+10), nil, 413},
		{"wrong method", "GET", "/api/transactions/import", "", nil, 405},
		{"ledger says invalid", "POST", "/api/transactions/import", "x", status.Error(codes.InvalidArgument, "csv is empty"), 400},
		{"ledger fails", "POST", "/api/transactions/import", "x", status.Error(codes.Internal, "boom"), 500},
		{"ledger is slow", "POST", "/api/transactions/import", "x", status.Error(codes.DeadlineExceeded, "slow"), 504},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h, f := newRouter(t)
			f.failWith = tc.failWith
			rec := csvRequest(h, tc.method, tc.path, "text/csv", tc.body)
			requireJSON(t, rec, tc.want)
		})
	}
}

func TestImportUsesOwnTimeout(t *testing.T) {
	f := newFakeLedger()
	f.blockOnCtx = true
	h := newTestRouterWithTimeout(f, time.Hour, WithImportTimeout(20*time.Millisecond))
	requireJSON(t, csvRequest(h, "POST", "/api/transactions/import", "text/csv", "x"), 504)
}

func TestReportCarriesBudgetUsage(t *testing.T) {
	h, f := newRouter(t)
	f.reportCategories = []*ledgerv1.CategoryReport{
		{Category: "food", Total: -75.55, Expenses: 75.55, HasBudget: true, BudgetLimit: 200, BudgetUsedPercent: 37.78},
		{Category: "taxi", Total: -10, Expenses: 10},
	}
	rec := doRequest(h, "GET", "/api/reports/summary?from=2026-11-01&to=2026-11-30", "")
	requireJSON(t, rec, 200)
	rep := decodeBody[ReportSummaryResponse](t, rec)
	if len(rep.Categories) != 2 {
		t.Fatalf("%+v", rep)
	}
	food, taxi := rep.Categories[0], rep.Categories[1]
	if food.Category != "food" || food.Expenses != 75.55 || food.BudgetLimit == nil || *food.BudgetLimit != 200 || *food.BudgetUsedPercent != 37.78 {
		t.Fatalf("food: %+v", food)
	}
	if taxi.BudgetLimit != nil || taxi.BudgetUsedPercent != nil {
		t.Fatalf("taxi must have no budget fields: %+v", taxi)
	}
	if strings.Contains(rec.Body.String(), `"taxi","total":-10,"expenses":10,"budget`) {
		t.Fatal("taxi JSON contains budget fields")
	}
}
