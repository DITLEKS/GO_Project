package ledger

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DITLEKS/GO_Project/ledger/internal/domain"
)

// Two users use the same category name: budgets, expenses, limits and reports must not mix.
func TestDataIsIsolatedBetweenUsers(t *testing.T) {
	resetChecked(t)
	t.Cleanup(func() { resetChecked(t) })
	alice := domain.WithUser(context.Background(), 1)
	bob := domain.WithUser(context.Background(), 2)

	if _, err := testSvc.SetBudget(alice, Budget{Category: "еда", Limit: 100, Period: "месяц"}); err != nil {
		t.Fatal(err)
	}
	if _, err := testSvc.SetBudget(bob, Budget{Category: "еда", Limit: 1000, Period: "месяц"}); err != nil {
		t.Fatal(err)
	}
	// Upsert is per user: a second call updates Alice's row only.
	if _, err := testSvc.SetBudget(alice, Budget{Category: "еда", Limit: 50, Period: "месяц"}); err != nil {
		t.Fatal(err)
	}

	if _, err := testSvc.AddTransaction(alice, Transaction{Amount: -40, Category: "еда", Date: "2026-11-01"}); err != nil {
		t.Fatal(err)
	}
	if _, err := testSvc.AddTransaction(alice, Transaction{Amount: -20, Category: "еда", Date: "2026-11-02"}); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("Alice must hit her own limit of 50, got %v", err)
	}
	// Bob's limit is larger and Alice's spending does not count against it.
	if _, err := testSvc.AddTransaction(bob, Transaction{Amount: -500, Category: "еда", Date: "2026-11-02"}); err != nil {
		t.Fatalf("Bob: %v", err)
	}

	for name, want := range map[string]struct {
		ctx    context.Context
		limit  float64
		spent  float64
		nitems int
	}{"alice": {alice, 50, 40, 1}, "bob": {bob, 1000, 500, 1}} {
		budgets, err := testSvc.ListBudgets(want.ctx)
		if err != nil || len(budgets) != 1 || budgets[0].Limit != want.limit {
			t.Fatalf("%s budgets: %+v, %v", name, budgets, err)
		}
		list, err := testSvc.ListTransactions(want.ctx)
		if err != nil || len(list) != want.nitems || list[0].Amount != -want.spent {
			t.Fatalf("%s transactions: %+v, %v", name, list, err)
		}
		rep, err := testSvc.ReportSummary(want.ctx, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC))
		if err != nil || rep.Expenses != want.spent || len(rep.Categories) != 1 || rep.Categories[0].BudgetLimit == nil || *rep.Categories[0].BudgetLimit != want.limit {
			t.Fatalf("%s report: %+v, %v", name, rep, err)
		}
	}

	// A user with no data sees nothing, and the shared "no user" partition is separate too.
	nobody := domain.WithUser(context.Background(), 3)
	if list, _ := testSvc.ListTransactions(nobody); len(list) != 0 {
		t.Fatalf("user 3 sees %d foreign transactions", len(list))
	}
	if list, _ := testSvc.ListTransactions(context.Background()); len(list) != 0 {
		t.Fatalf("no-user partition sees %d foreign transactions", len(list))
	}
}
