package domain

import (
	"context"
	"math"
	"strings"
	"testing"
)

func TestTransactionValidate(t *testing.T) {
	tests := []struct {
		name    string
		tx      Transaction
		wantErr bool
	}{
		{"expense", Transaction{Amount: -10, Category: "еда", Date: "2026-11-01"}, false},
		{"income", Transaction{Amount: 1000, Category: "зарплата"}, false},
		{"empty date means today", Transaction{Amount: -1, Category: "еда"}, false},
		{"smallest amount", Transaction{Amount: -0.01, Category: "еда"}, false},
		{"zero amount", Transaction{Amount: 0, Category: "еда"}, true},
		{"below one kopeck", Transaction{Amount: 0.004, Category: "еда"}, true},
		{"NaN", Transaction{Amount: math.NaN(), Category: "еда"}, true},
		{"+Inf", Transaction{Amount: math.Inf(1), Category: "еда"}, true},
		{"too large for NUMERIC(14,2)", Transaction{Amount: 1e12, Category: "еда"}, true},
		{"empty category", Transaction{Amount: -1, Category: ""}, true},
		{"blank category", Transaction{Amount: -1, Category: "   "}, true},
		{"wrong date format", Transaction{Amount: -1, Category: "еда", Date: "01.11.2026"}, true},
		{"impossible date", Transaction{Amount: -1, Category: "еда", Date: "2026-02-30"}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.tx.Validate(); (err != nil) != tc.wantErr {
				t.Fatalf("Validate() = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestBudgetValidate(t *testing.T) {
	tests := []struct {
		name    string
		b       Budget
		wantErr bool
	}{
		{"ok", Budget{Category: "еда", Limit: 100, Period: "месяц"}, false},
		{"zero limit", Budget{Category: "еда", Limit: 0, Period: "месяц"}, true},
		{"negative limit", Budget{Category: "еда", Limit: -1, Period: "месяц"}, true},
		{"NaN limit", Budget{Category: "еда", Limit: math.NaN(), Period: "месяц"}, true},
		{"empty category", Budget{Category: " ", Limit: 10, Period: "месяц"}, true},
		{"huge limit", Budget{Category: "еда", Limit: 1e15, Period: "месяц"}, true},
		{"long category", Budget{Category: strings.Repeat("я", 1000), Limit: 10, Period: "месяц"}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.b.Validate()
			if (err != nil) != tc.wantErr {
				t.Fatalf("Validate() = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestUserContext(t *testing.T) {
	if got := UserFromContext(context.Background()); got != 0 {
		t.Fatalf("empty context gives user %d, want 0", got)
	}
	if got := UserFromContext(WithUser(context.Background(), 42)); got != 42 {
		t.Fatalf("got %d, want 42", got)
	}
}
