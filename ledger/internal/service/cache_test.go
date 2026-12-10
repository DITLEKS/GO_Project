package service

import (
	"context"
	"testing"
	"time"

	"github.com/DITLEKS/GO_Project/ledger/internal/domain"
)

// fakeCache keeps everything in memory; down makes every read a miss, as a broken Redis does.
type fakeCache struct {
	reports     map[int64]domain.ReportSummary
	budgets     []domain.Budget
	invalidated int
	down        bool
}

func (f *fakeCache) GetReport(_ context.Context, version int64, _, _ string) (domain.ReportSummary, bool) {
	r, ok := f.reports[version]
	return r, ok && !f.down
}

func (f *fakeCache) SetReport(_ context.Context, version int64, r domain.ReportSummary) {
	f.reports[version] = r
}

func (f *fakeCache) GetBudgets(context.Context) ([]domain.Budget, string, bool) {
	return f.budgets, "0", f.budgets != nil && !f.down
}

func (f *fakeCache) SetBudgets(_ context.Context, _ string, list []domain.Budget) { f.budgets = list }

func (f *fakeCache) InvalidateBudgets(context.Context) { f.budgets = nil; f.invalidated++ }

type fakeVersions struct{ version int64 }

func (f *fakeVersions) ReportVersion(context.Context) (int64, error) { return f.version, nil }

func TestCacheUse(t *testing.T) {
	base, expenses := newTestLedger()
	versions := &fakeVersions{version: 1}
	cache := &fakeCache{reports: map[int64]domain.ReportSummary{}}
	s := New(base.budgets, expenses, base.locker, base.purger, versions, cache)
	ctx := context.Background()
	from := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 0, 30)
	report := func() float64 {
		t.Helper()
		r, err := s.ReportSummary(ctx, from, to)
		if err != nil {
			t.Fatal(err)
		}
		return r.Expenses
	}
	add := func(amount float64) {
		t.Helper()
		if _, err := s.AddTransaction(ctx, domain.Transaction{Amount: amount, Category: "food", Date: "2026-10-05"}); err != nil {
			t.Fatal(err)
		}
	}
	limit := func() float64 {
		t.Helper()
		list, err := s.ListBudgets(ctx)
		if err != nil || len(list) != 1 {
			t.Fatal(list, err)
		}
		return list[0].Limit
	}

	if _, err := s.SetBudget(ctx, domain.Budget{Category: "food", Limit: 100}); err != nil {
		t.Fatal(err)
	}
	add(-10)
	if got := report(); got != 10 {
		t.Fatal("miss", got)
	}
	add(-5)
	if got := report(); got != 10 {
		t.Fatal("same version must be served from the cache", got)
	}
	versions.version = 2
	if got := report(); got != 15 {
		t.Fatal("new version must be recomputed", got)
	}

	if got := limit(); got != 100 {
		t.Fatal(got)
	}
	before := cache.invalidated
	if _, err := s.SetBudget(ctx, domain.Budget{Category: "food", Limit: 200}); err != nil {
		t.Fatal(err)
	}
	if got := limit(); got != 200 || cache.invalidated != before+1 {
		t.Fatal("budget list is stale", got, cache.invalidated)
	}

	cache.down = true
	add(-1)
	if got := report(); got != 16 {
		t.Fatal("without the cache the repository is read", got)
	}
	if got := limit(); got != 200 {
		t.Fatal(got)
	}
}
