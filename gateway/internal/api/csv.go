package api

import (
	"errors"
	"io"
	"mime"
	"net/http"

	ledgerv1 "github.com/DITLEKS/GO_Project/gateway/ledger/v1"
)

// maxCSVBytes limits the body of one CSV import.
const maxCSVBytes = 1 << 20

const contentTypeCSV = "text/csv; charset=utf-8"

// ExportCSV: GET /api/transactions/export.csv[?from=YYYY-MM-DD&to=YYYY-MM-DD].
// The answer is a file: date,amount,category,description (oldest first).
func (h *Handler) ExportCSV(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	q := r.URL.Query()
	resp, err := h.ledger.ExportTransactionsCSV(r.Context(), &ledgerv1.ExportTransactionsCSVRequest{From: q.Get("from"), To: q.Get("to")})
	if err != nil {
		writeServiceError(w, r, "ExportTransactionsCSV", err)
		return
	}
	w.Header().Set("Content-Type", contentTypeCSV)
	w.Header().Set("Content-Disposition", `attachment; filename="transactions.csv"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(resp.GetCsv())
}

// ImportCSV: POST /api/transactions/import[?workers=N].
// The body is the CSV itself (Content-Type: text/csv) or multipart/form-data with a "file" field.
// The answer is 200 with {accepted, rejected, errors:[{index: line number, error}]}.
func (h *Handler) ImportCSV(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	workers, err := parseWorkers(r.URL.Query().Get("workers"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	data, err := readCSVBody(w, r)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "csv is too large (limit 1 MiB)")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	resp, err := h.ledger.ImportTransactionsCSV(r.Context(), &ledgerv1.ImportTransactionsCSVRequest{Csv: data, Workers: int32(workers)})
	if err != nil {
		writeServiceError(w, r, "ImportTransactionsCSV", err)
		return
	}
	writeJSON(w, http.StatusOK, NewImportResult(resp))
}

func readCSVBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxCSVBytes)
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType == "multipart/form-data" {
		if err := r.ParseMultipartForm(maxCSVBytes); err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				return nil, err
			}
			return nil, errors.New("invalid multipart body")
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			return nil, errors.New(`multipart field "file" is required`)
		}
		defer file.Close()
		return io.ReadAll(io.LimitReader(file, maxCSVBytes+1))
	}
	return io.ReadAll(r.Body)
}
