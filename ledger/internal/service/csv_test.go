package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/DITLEKS/GO_Project/ledger/internal/domain"
)

func TestImportCSV(t *testing.T) {
	const header = "date,amount,category,description\n"
	tests := []struct {
		name         string
		csv          string
		wantAccepted int
		wantRejected int
		wantErrLines []int
		wantFirst    domain.Transaction
	}{
		{"valid rows", header + "2026-11-01,-10.50,еда,обед\n2026-11-02,100,зарплата,\n", 2, 0, nil,
			domain.Transaction{Amount: -10.5, Category: "еда", Description: "обед", Date: "2026-11-01"}},
		{"semicolon, russian header, decimal comma, dotted date", "Дата;Сумма;Категория;Описание\n03.11.2026;-1 250,75;такси;ночью\n", 1, 0, nil,
			domain.Transaction{Amount: -1250.75, Category: "такси", Description: "ночью", Date: "2026-11-03"}},
		{"columns in another order, BOM", "\ufeffcategory,amount,date\nеда,-5,2026-11-01\n", 1, 0, nil,
			domain.Transaction{Amount: -5, Category: "еда", Date: "2026-11-01"}},
		{"formula escape is removed", header + "2026-11-01,-5,еда,'=SUM(A1)\n", 1, 0, nil,
			domain.Transaction{Amount: -5, Category: "еда", Description: "=SUM(A1)", Date: "2026-11-01"}},
		{"blank lines are skipped", header + "\n2026-11-01,-5,еда,x\n\n", 1, 0, nil,
			domain.Transaction{Amount: -5, Category: "еда", Description: "x", Date: "2026-11-01"}},
		{"bad rows are reported with line numbers", header + "2026-11-01,abc,еда,x\n2026-11-02,-5,еда,ok\n2026-13-45,-5,еда,x\n2026-11-03,-5,,x\n", 1, 3, []int{2, 4, 5},
			domain.Transaction{Amount: -5, Category: "еда", Description: "ok", Date: "2026-11-02"}},
		{"zero amount is rejected by validation", header + "2026-11-01,0,еда,x\n", 0, 1, []int{2}, domain.Transaction{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc, expenses := newTestLedger()
			res, err := svc.ImportCSV(context.Background(), []byte(tc.csv), 1)
			if err != nil {
				t.Fatal(err)
			}
			if res.Accepted != tc.wantAccepted || res.Rejected != tc.wantRejected {
				t.Fatalf("accepted=%d rejected=%d, want %d/%d (%+v)", res.Accepted, res.Rejected, tc.wantAccepted, tc.wantRejected, res.Errors)
			}
			var lines []int
			for _, e := range res.Errors {
				lines = append(lines, e.Index)
			}
			if len(lines) != len(tc.wantErrLines) {
				t.Fatalf("error lines %v, want %v", lines, tc.wantErrLines)
			}
			for i := range lines {
				if lines[i] != tc.wantErrLines[i] {
					t.Fatalf("error lines %v, want %v", lines, tc.wantErrLines)
				}
			}
			if tc.wantAccepted > 0 {
				got := expenses.items[0]
				got.ID = 0
				if got != tc.wantFirst {
					t.Fatalf("saved %+v, want %+v", got, tc.wantFirst)
				}
			}
		})
	}
}

func TestImportCSVStructuralErrors(t *testing.T) {
	for name, data := range map[string]string{
		"empty":            "",
		"only spaces":      "  \n ",
		"header only":      "date,amount,category,description\n",
		"missing amount":   "date,category\n2026-11-01,еда\n",
		"missing category": "date,amount\n2026-11-01,-5\n",
		"no header at all": "2026-11-01,-5,еда\n",
		"too many rows":    "date,amount,category\n" + strings.Repeat("2026-11-01,-1,еда\n", MaxCSVRows+1),
	} {
		t.Run(name, func(t *testing.T) {
			svc, _ := newTestLedger()
			_, err := svc.ImportCSV(context.Background(), []byte(data), 1)
			var invalid *domain.ValidationError
			if !errors.As(err, &invalid) {
				t.Fatalf("got %v, want ValidationError", err)
			}
		})
	}
}

func TestImportCSVAppliesBudgetRule(t *testing.T) {
	svc, expenses := newTestLedger()
	if _, err := svc.SetBudget(context.Background(), domain.Budget{Category: "еда", Limit: 100, Period: "месяц"}); err != nil {
		t.Fatal(err)
	}
	csv := "date,amount,category\n2026-11-01,-60,еда\n2026-11-02,-60,еда\n2026-11-03,-10,еда\n"
	res, err := svc.ImportCSV(context.Background(), []byte(csv), 1)
	if err != nil {
		t.Fatal(err)
	}
	if res.Accepted != 2 || res.Rejected != 1 || len(res.Errors) != 1 || res.Errors[0].Index != 3 || res.Errors[0].Error != "budget exceeded" {
		t.Fatalf("%+v", res)
	}
	if len(expenses.items) != 2 {
		t.Fatalf("saved %d rows, want 2", len(expenses.items))
	}
}

func TestExportCSV(t *testing.T) {
	svc, expenses := newTestLedger()
	expenses.items = []domain.Transaction{
		{ID: 2, Amount: -5, Category: "еда", Description: "=HYPERLINK(\"x\")", Date: "2026-11-02"},
		{ID: 1, Amount: 1000, Category: "зарплата", Description: "а, б \"в\"", Date: "2026-11-01"},
		{ID: 3, Amount: -7.5, Category: "такси", Date: "2026-12-01"},
	}
	tests := []struct {
		name, from, to string
		want           string
		wantInvalid    bool
	}{
		{"all rows, oldest first, escaped", "", "",
			"date,amount,category,description\n" +
				"2026-11-01,1000.00,зарплата,\"а, б \"\"в\"\"\"\n" +
				"2026-11-02,-5.00,еда,\"'=HYPERLINK(\"\"x\"\")\"\n" +
				"2026-12-01,-7.50,такси,\n", false},
		{"period", "2026-11-02", "2026-11-30", "date,amount,category,description\n2026-11-02,-5.00,еда,\"'=HYPERLINK(\"\"x\"\")\"\n", false},
		{"empty period gives header only", "2027-01-01", "2027-01-31", "date,amount,category,description\n", false},
		{"bad from", "yesterday", "", "", true},
		{"from after to", "2026-12-01", "2026-11-01", "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data, err := svc.ExportCSV(context.Background(), tc.from, tc.to)
			var invalid *domain.ValidationError
			if tc.wantInvalid {
				if !errors.As(err, &invalid) {
					t.Fatalf("got %v, want ValidationError", err)
				}
				return
			}
			if err != nil || string(data) != tc.want {
				t.Fatalf("err=%v\n got: %q\nwant: %q", err, data, tc.want)
			}
		})
	}
}

func TestExportThenImportRoundTrip(t *testing.T) {
	src, expenses := newTestLedger()
	expenses.items = []domain.Transaction{
		{ID: 1, Amount: -5.25, Category: "еда", Description: "@кафе, центр", Date: "2026-11-02"},
		{ID: 2, Amount: 99, Category: "зарплата", Description: "", Date: "2026-11-03"},
	}
	data, err := src.ExportCSV(context.Background(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	dst, saved := newTestLedger()
	res, err := dst.ImportCSV(context.Background(), data, 1)
	if err != nil || res.Accepted != 2 || res.Rejected != 0 {
		t.Fatalf("%+v, %v", res, err)
	}
	for i := range saved.items {
		got, want := saved.items[i], expenses.items[i]
		got.ID, want.ID = 0, 0
		if got != want {
			t.Fatalf("row %d: %+v, want %+v", i, got, want)
		}
	}
}

func TestReportSummaryBudgetUsage(t *testing.T) {
	svc, expenses := newTestLedger()
	ctx := context.Background()
	if _, err := svc.SetBudget(ctx, domain.Budget{Category: "еда", Limit: 200, Period: "месяц"}); err != nil {
		t.Fatal(err)
	}
	expenses.items = []domain.Transaction{
		{Amount: -50, Category: "еда", Date: "2026-11-02"},
		{Amount: -25.55, Category: "еда", Date: "2026-11-03"},
		{Amount: -10, Category: "такси", Date: "2026-11-03"},
		{Amount: 500, Category: "зарплата", Date: "2026-11-04"},
		{Amount: -999, Category: "еда", Date: "2026-12-01"}, // outside the period
	}
	rep, err := svc.ReportSummary(ctx, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Expenses != 85.55 || rep.Income != 500 || rep.Balance != 414.45 || len(rep.Categories) != 3 {
		t.Fatalf("%+v", rep)
	}
	byName := map[string]domain.CategorySummary{}
	for _, c := range rep.Categories {
		byName[c.Category] = c
	}
	food := byName["еда"]
	if food.Expenses != 75.55 || food.Total != -75.55 || food.BudgetLimit == nil || *food.BudgetLimit != 200 ||
		food.BudgetUsedPercent == nil || *food.BudgetUsedPercent != 37.78 {
		t.Fatalf("food: %+v", food)
	}
	for _, name := range []string{"такси", "зарплата"} {
		if c := byName[name]; c.BudgetLimit != nil || c.BudgetUsedPercent != nil {
			t.Fatalf("%s must not have a budget: %+v", name, c)
		}
	}
}
