package api

import (
	"encoding/json"
	"testing"

	ledgerv1 "github.com/DITLEKS/GO_Project/gateway/ledger/v1"
)

func TestRequestsToProto(t *testing.T) {
	t.Parallel()
	tx := CreateTransactionRequest{Amount: -10.5, Category: "  еда  ", Description: "обед", Date: "2025-09-10"}.ToProto()
	if tx.GetAmount() != -10.5 || tx.GetCategory() != "еда" || tx.GetDescription() != "обед" || tx.GetDate() != "2025-09-10" {
		t.Fatalf("неверный запрос транзакции: %v", tx)
	}
	b := CreateBudgetRequest{Category: " еда ", Limit: 100, Period: "месяц"}.ToProto()
	if b.GetCategory() != "еда" || b.GetLimit() != 100 || b.GetPeriod() != "месяц" {
		t.Fatalf("неверный запрос бюджета: %v", b)
	}
}

func TestResponsesFromProto(t *testing.T) {
	t.Parallel()
	tx := NewTransactionResponse(&ledgerv1.Transaction{Id: 7, Amount: 5, Category: "а", Description: "б", Date: "2025-01-02"})
	if tx != (TransactionResponse{ID: 7, Amount: 5, Category: "а", Description: "б", Date: "2025-01-02"}) {
		t.Fatalf("неверный TransactionResponse: %+v", tx)
	}
	b := NewBudgetResponse(&ledgerv1.Budget{Category: "а", Limit: 9, Period: "месяц"})
	if b != (BudgetResponse{Category: "а", Limit: 9, Period: "месяц"}) {
		t.Fatalf("неверный BudgetResponse: %+v", b)
	}
}

func TestEmptyListsMarshalToArray(t *testing.T) {
	t.Parallel()
	cases := map[string]any{
		"transactions_nil":   NewTransactionResponses(nil),
		"transactions_empty": NewTransactionResponses([]*ledgerv1.Transaction{}),
		"budgets_nil":        NewBudgetResponses(nil),
		"budgets_empty":      NewBudgetResponses([]*ledgerv1.Budget{}),
	}
	for name, v := range cases {
		name, v := name, v
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			raw, err := json.Marshal(v)
			if err != nil || string(raw) != "[]" {
				t.Fatalf("получено %s, %v; ожидалось []", raw, err)
			}
		})
	}
}
