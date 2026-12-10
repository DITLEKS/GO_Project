package cache

import (
	"encoding/json"
	"net/http"
	"sync/atomic"
)

type counters struct {
	hits, misses, errors, writeErrors atomic.Uint64
}

// Metrics counts cache results since the start of the process. It serves them as JSON.
type Metrics struct {
	report, budget           counters
	budgetInvalidationErrors atomic.Uint64
}

// Totals is the JSON view of one cache.
type Totals struct {
	Hit         uint64 `json:"hit"`
	Miss        uint64 `json:"miss"`
	Error       uint64 `json:"error"`
	WriteErrors uint64 `json:"write_errors"`
}

// Snapshot is the body of GET /metrics.
type Snapshot struct {
	Report                   Totals `json:"report"`
	Budget                   Totals `json:"budget"`
	BudgetInvalidationErrors uint64 `json:"budget_invalidation_errors"`
}

func (c *counters) totals() Totals {
	return Totals{Hit: c.hits.Load(), Miss: c.misses.Load(), Error: c.errors.Load(), WriteErrors: c.writeErrors.Load()}
}

// Snapshot returns the current values.
func (m *Metrics) Snapshot() Snapshot {
	return Snapshot{Report: m.report.totals(), Budget: m.budget.totals(), BudgetInvalidationErrors: m.budgetInvalidationErrors.Load()}
}

func (m *Metrics) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(m.Snapshot())
}
