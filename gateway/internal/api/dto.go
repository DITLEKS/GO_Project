package api

import (
	"sort"
	"strings"

	ledgerv1 "github.com/DITLEKS/GO_Project/gateway/ledger/v1"
)

// CreateTransactionRequest — JSON-тело запроса на создание транзакции.
type CreateTransactionRequest struct {
	Amount      float64 `json:"amount"`
	Category    string  `json:"category"`
	Description string  `json:"description"`
	Date        string  `json:"date"`
}

// TransactionResponse — публичное представление транзакции.
type TransactionResponse struct {
	ID          int     `json:"id"`
	Amount      float64 `json:"amount"`
	Category    string  `json:"category"`
	Description string  `json:"description"`
	Date        string  `json:"date"`
}

// CreateBudgetRequest — JSON-тело запроса на создание/обновление бюджета.
// Поле period необязательное: без него период бюджета очищается.
type CreateBudgetRequest struct {
	Category string  `json:"category"`
	Limit    float64 `json:"limit"`
	Period   string  `json:"period,omitempty"`
}

// BudgetResponse — публичное представление бюджета.
type BudgetResponse struct {
	Category string  `json:"category"`
	Limit    float64 `json:"limit"`
	Period   string  `json:"period,omitempty"`
}

// CategorySummary — итог по одной категории (со знаком).
type CategorySummary struct {
	Category string  `json:"category"`
	Total    float64 `json:"total"`
}

// ReportSummaryResponse — ответ GET /api/reports/summary; формат не менялся.
type ReportSummaryResponse struct {
	From       string            `json:"from"`
	To         string            `json:"to"`
	Income     float64           `json:"income"`
	Expenses   float64           `json:"expenses"`
	Balance    float64           `json:"balance"`
	Categories []CategorySummary `json:"categories"`
}

// ImportError — одна отклонённая запись пакетного импорта.
type ImportError struct {
	Index int    `json:"index"`
	Error string `json:"error"`
}

// ImportResult — ответ POST /api/transactions/bulk.
type ImportResult struct {
	Accepted int           `json:"accepted"`
	Rejected int           `json:"rejected"`
	Errors   []ImportError `json:"errors"`
}

// ErrorResponse — единый формат ошибок: {"error":"..."}.
type ErrorResponse struct {
	Error string `json:"error"`
}

// ToProto преобразует запрос в gRPC-сообщение (ID назначает Ledger).
func (r CreateTransactionRequest) ToProto() *ledgerv1.CreateTransactionRequest {
	return &ledgerv1.CreateTransactionRequest{
		Amount:      r.Amount,
		Category:    strings.TrimSpace(r.Category),
		Description: r.Description,
		Date:        r.Date,
	}
}

// ToProto преобразует запрос в gRPC-сообщение.
func (r CreateBudgetRequest) ToProto() *ledgerv1.CreateBudgetRequest {
	return &ledgerv1.CreateBudgetRequest{
		Category: strings.TrimSpace(r.Category),
		Limit:    r.Limit,
		Period:   r.Period,
	}
}

// NewTransactionResponse строит HTTP-ответ по gRPC-сообщению.
func NewTransactionResponse(tx *ledgerv1.Transaction) TransactionResponse {
	return TransactionResponse{
		ID:          int(tx.GetId()),
		Amount:      tx.GetAmount(),
		Category:    tx.GetCategory(),
		Description: tx.GetDescription(),
		Date:        tx.GetDate(),
	}
}

// NewBudgetResponse строит HTTP-ответ по gRPC-сообщению.
func NewBudgetResponse(b *ledgerv1.Budget) BudgetResponse {
	return BudgetResponse{Category: b.GetCategory(), Limit: b.GetLimit(), Period: b.GetPeriod()}
}

// NewTransactionResponses преобразует список; всегда возвращает не-nil срез (в JSON будет []).
func NewTransactionResponses(list []*ledgerv1.Transaction) []TransactionResponse {
	result := make([]TransactionResponse, 0, len(list))
	for _, tx := range list {
		result = append(result, NewTransactionResponse(tx))
	}
	return result
}

// NewBudgetResponses преобразует список бюджетов; всегда возвращает не-nil срез.
func NewBudgetResponses(list []*ledgerv1.Budget) []BudgetResponse {
	result := make([]BudgetResponse, 0, len(list))
	for _, b := range list {
		result = append(result, NewBudgetResponse(b))
	}
	return result
}

// NewReportSummaryResponse строит отчёт; map totals не упорядочена, поэтому
// категории сортируются по имени (как отдавал Ledger раньше).
func NewReportSummaryResponse(r *ledgerv1.ReportSummaryResponse) ReportSummaryResponse {
	categories := make([]CategorySummary, 0, len(r.GetTotals()))
	for category, total := range r.GetTotals() {
		categories = append(categories, CategorySummary{Category: category, Total: total})
	}
	sort.Slice(categories, func(i, j int) bool { return categories[i].Category < categories[j].Category })
	return ReportSummaryResponse{
		From: r.GetFrom(), To: r.GetTo(),
		Income: r.GetIncome(), Expenses: r.GetExpenses(), Balance: r.GetBalance(),
		Categories: categories,
	}
}

// NewImportResult строит ответ пакетного импорта; errors всегда массив.
func NewImportResult(r *ledgerv1.ImportTransactionsResponse) ImportResult {
	result := ImportResult{Accepted: int(r.GetAccepted()), Rejected: int(r.GetRejected()), Errors: make([]ImportError, 0, len(r.GetErrors()))}
	for _, e := range r.GetErrors() {
		result.Errors = append(result.Errors, ImportError{Index: int(e.GetIndex()), Error: e.GetError()})
	}
	return result
}
