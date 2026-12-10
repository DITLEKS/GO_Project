package domain

// CategorySummary is a signed total for one category.
// Expenses is the money spent in the period (positive number). BudgetLimit and
// BudgetUsedPercent (Expenses / limit * 100) are set only if the category has a budget.
type CategorySummary struct {
	Category          string   `json:"category"`
	Total             float64  `json:"total"`
	Expenses          float64  `json:"expenses"`
	BudgetLimit       *float64 `json:"budget_limit,omitempty"`
	BudgetUsedPercent *float64 `json:"budget_used_percent,omitempty"`
}

// ReportSummary is the report for an inclusive date interval.
type ReportSummary struct {
	From       string            `json:"from"`
	To         string            `json:"to"`
	Income     float64           `json:"income"`
	Expenses   float64           `json:"expenses"`
	Balance    float64           `json:"balance"`
	Categories []CategorySummary `json:"categories"`
}

// CategoryTotals is one aggregated row used to build ReportSummary.
type CategoryTotals struct {
	Category string
	Total    float64
	Income   float64
	Expenses float64
}
