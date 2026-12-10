package cache

import (
	"context"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/DITLEKS/GO_Project/ledger/internal/domain"
)

// openForTest uses a user id unique for this run, so old keys cannot affect the result.
func openForTest(t *testing.T) (*Client, context.Context) {
	t.Helper()
	if os.Getenv("TEST_DATABASE_URL") == "" {
		t.Skip("Redis integration: enable with TEST_DATABASE_URL and use a dedicated REDIS_DB")
	}
	c, err := Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c, domain.WithUser(context.Background(), time.Now().UnixNano())
}

func checkTTL(t *testing.T, c *Client, key string) {
	t.Helper()
	ttl, err := c.redis.TTL(context.Background(), key).Result()
	if err != nil || ttl <= 0 || ttl > TTL {
		t.Fatalf("TTL of %s: %v %v", key, ttl, err)
	}
}

func TestReportCache(t *testing.T) {
	c, ctx := openForTest(t)
	want := domain.ReportSummary{From: "2026-10-01", To: "2026-10-31", Expenses: 60, Categories: []domain.CategorySummary{{Category: "food", Expenses: 60}}}
	if _, ok := c.GetReport(ctx, 1, want.From, want.To); ok {
		t.Fatal("hit before set")
	}
	c.SetReport(ctx, 1, want)
	checkTTL(t, c, reportKey(ctx, 1, want.From, want.To))
	got, ok := c.GetReport(ctx, 1, want.From, want.To)
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v %v", got, ok)
	}
	if _, ok := c.GetReport(ctx, 2, want.From, want.To); ok {
		t.Fatal("a new data version must miss")
	}
	other := domain.WithUser(context.Background(), domain.UserFromContext(ctx)+1)
	if _, ok := c.GetReport(other, 1, want.From, want.To); ok {
		t.Fatal("report of another user")
	}
	if err := c.redis.Set(ctx, reportKey(ctx, 1, want.From, want.To), "broken", TTL).Err(); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.GetReport(ctx, 1, want.From, want.To); ok {
		t.Fatal("broken value used")
	}
	if s := c.Metrics().Snapshot().Report; s != (Totals{Hit: 1, Miss: 3, Error: 1}) {
		t.Fatalf("metrics: %+v", s)
	}
}

func TestBudgetCache(t *testing.T) {
	c, ctx := openForTest(t)
	want := []domain.Budget{{Category: "food", Limit: 100}}
	_, generation, ok := c.GetBudgets(ctx)
	if ok || generation != "0" {
		t.Fatal(generation, ok)
	}
	c.SetBudgets(ctx, generation, want)
	checkTTL(t, c, budgetKey(ctx, generation))
	got, _, ok := c.GetBudgets(ctx)
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v %v", got, ok)
	}

	// A list read before a write and stored after it must not be returned.
	c.InvalidateBudgets(ctx)
	c.SetBudgets(ctx, generation, want)
	_, next, ok := c.GetBudgets(ctx)
	if ok || next == generation {
		t.Fatal("stale list used", next)
	}
}

func TestUnavailableRedisIsNotFatal(t *testing.T) {
	t.Setenv("REDIS_ADDR", "127.0.0.1:1")
	t.Setenv("REDIS_DB", "")
	c, err := Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	if _, ok := c.GetReport(ctx, 1, "2026-10-01", "2026-10-31"); ok {
		t.Fatal("hit without Redis")
	}
	c.SetReport(ctx, 1, domain.ReportSummary{})
	_, generation, ok := c.GetBudgets(ctx)
	if ok || generation != "" {
		t.Fatal(generation, ok)
	}
	c.SetBudgets(ctx, generation, nil)
	c.InvalidateBudgets(ctx)

	want := Snapshot{Report: Totals{Error: 1, WriteErrors: 1}, Budget: Totals{Error: 1}, BudgetInvalidationErrors: 1}
	if got := c.Metrics().Snapshot(); got != want {
		t.Fatalf("metrics: %+v", got)
	}
	w := httptest.NewRecorder()
	c.Metrics().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(w.Body.String(), `"budget_invalidation_errors":1`) {
		t.Fatal(w.Body.String())
	}
}

func TestInvalidRedisDB(t *testing.T) {
	for _, value := range []string{"not-a-number", "-1"} {
		t.Setenv("REDIS_DB", value)
		if _, err := Open(context.Background()); err == nil {
			t.Fatal("accepted REDIS_DB", value)
		}
	}
}
