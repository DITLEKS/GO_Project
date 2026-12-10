package api

import (
	"fmt"
	"net/http"
	"strconv"

	ledgerv1 "github.com/DITLEKS/GO_Project/gateway/ledger/v1"
)

// maxImportWorkers mirrors the upper bound of the Ledger worker pool.
const maxImportWorkers = 8

// maxBulkItems limits the number of transactions in one bulk request.
const maxBulkItems = 1000

// parseWorkers reads the optional ?workers=N parameter.
// An empty value means the default of Ledger (0 is passed to the service).
func parseWorkers(raw string) (int, error) {
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > maxImportWorkers {
		return 0, fmt.Errorf("workers must be an integer from 1 to %d", maxImportWorkers)
	}
	return n, nil
}

// TransactionsBulk: POST /api/transactions/bulk?workers=N.
// The body is a JSON array of the same objects as in POST /api/transactions.
// The answer is 200 with the summary even when some elements are rejected;
// cancellation or timeout gives 504, as for the other endpoints.
func (h *Handler) TransactionsBulk(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	workers, err := parseWorkers(r.URL.Query().Get("workers"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var items []CreateTransactionRequest
	if err := decodeJSON(w, r, &items); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный JSON: "+err.Error())
		return
	}
	if items == nil {
		writeError(w, http.StatusBadRequest, "некорректный JSON: ожидался массив транзакций")
		return
	}
	if len(items) > maxBulkItems {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("too many transactions: %d, maximum is %d", len(items), maxBulkItems))
		return
	}
	req := &ledgerv1.ImportTransactionsRequest{
		Transactions: make([]*ledgerv1.CreateTransactionRequest, 0, len(items)),
		Workers:      int32(workers),
	}
	for _, item := range items {
		req.Transactions = append(req.Transactions, item.ToProto())
	}
	result, err := h.ledger.ImportTransactions(r.Context(), req)
	if err != nil {
		writeServiceError(w, r, "ImportTransactions", err)
		return
	}
	writeJSON(w, http.StatusOK, NewImportResult(result))
}
