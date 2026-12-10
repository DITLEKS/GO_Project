package service

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/DITLEKS/GO_Project/ledger/internal/domain"
)

// MaxCSVRows limits one import so a single request cannot occupy the service for long.
const MaxCSVRows = 5000

var csvHeader = []string{"date", "amount", "category", "description"}

// ExportCSV writes the transactions (oldest first) with the header date,amount,category,description.
// Text cells that a spreadsheet could treat as a formula are prefixed with an apostrophe.
func (s *Ledger) ExportCSV(ctx context.Context, from, to string) ([]byte, error) {
	for name, v := range map[string]string{"from": from, "to": to} {
		if v == "" {
			continue
		}
		if _, err := time.Parse(domain.DateLayout, v); err != nil {
			return nil, &domain.ValidationError{Err: fmt.Errorf("%s must be in YYYY-MM-DD format", name)}
		}
	}
	if from != "" && to != "" && from > to {
		return nil, &domain.ValidationError{Err: errors.New("from must be before or equal to to")}
	}
	list, err := s.ListTransactions(ctx)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Date != list[j].Date {
			return list[i].Date < list[j].Date
		}
		return list[i].ID < list[j].ID
	})
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write(csvHeader)
	for _, t := range list {
		if (from != "" && t.Date < from) || (to != "" && t.Date > to) {
			continue
		}
		_ = w.Write([]string{t.Date, strconv.FormatFloat(t.Amount, 'f', 2, 64), csvSafe(t.Category), csvSafe(t.Description)})
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func csvSafe(v string) string {
	if v != "" && strings.ContainsRune("=+@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}

func csvUnsafe(v string) string {
	if len(v) > 1 && v[0] == '\'' && strings.ContainsRune("=+@\t\r", rune(v[1])) {
		return v[1:]
	}
	return v
}

// ImportCSV accepts a header row (date, amount, category, description; English or Russian names,
// any column order, "," or ";" delimiter). Rows that cannot be parsed are reported with their
// line number; valid rows go through ImportTransactions (worker pool, budget rule).
func (s *Ledger) ImportCSV(ctx context.Context, data []byte, workers int) (domain.ImportResult, error) {
	result := domain.ImportResult{Errors: []domain.ImportError{}}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if len(bytes.TrimSpace(data)) == 0 {
		return result, &domain.ValidationError{Err: errors.New("csv is empty")}
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma = detectDelimiter(data)
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	r.TrimLeadingSpace = true

	header, err := r.Read()
	if err != nil {
		return result, &domain.ValidationError{Err: fmt.Errorf("csv header: %v", err)}
	}
	cols := map[string]int{}
	for i, h := range header {
		if name := canonicalColumn(h); name != "" {
			cols[name] = i
		}
	}
	for _, need := range []string{"date", "amount", "category"} {
		if _, ok := cols[need]; !ok {
			return result, &domain.ValidationError{Err: fmt.Errorf("csv header must contain the column %q (also allowed: description)", need)}
		}
	}

	var txs []domain.Transaction
	var lines []int // line number in the file for each element of txs
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		line, _ := r.FieldPos(0)
		if err != nil {
			result.Rejected++
			result.Errors = append(result.Errors, domain.ImportError{Index: line, Error: "malformed csv row"})
			continue
		}
		if blankRecord(rec) {
			continue
		}
		if len(txs)+result.Rejected >= MaxCSVRows {
			return result, &domain.ValidationError{Err: fmt.Errorf("too many rows: at most %d per import", MaxCSVRows)}
		}
		tx, perr := parseCSVRow(rec, cols)
		if perr != nil {
			result.Rejected++
			result.Errors = append(result.Errors, domain.ImportError{Index: line, Error: perr.Error()})
			continue
		}
		txs = append(txs, tx)
		lines = append(lines, line)
	}
	if len(txs) == 0 && result.Rejected == 0 {
		return result, &domain.ValidationError{Err: errors.New("csv has no data rows")}
	}

	res, err := s.ImportTransactions(ctx, txs, workers)
	result.Accepted = res.Accepted
	result.Rejected += res.Rejected
	for _, e := range res.Errors {
		if e.Index >= 0 && e.Index < len(lines) {
			e.Index = lines[e.Index]
		}
		result.Errors = append(result.Errors, e)
	}
	sort.SliceStable(result.Errors, func(i, j int) bool { return result.Errors[i].Index < result.Errors[j].Index })
	return result, err
}

func detectDelimiter(data []byte) rune {
	first := data
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		first = data[:i]
	}
	if bytes.Count(first, []byte(";")) > bytes.Count(first, []byte(",")) {
		return ';'
	}
	return ','
}

func canonicalColumn(h string) string {
	switch strings.ToLower(strings.TrimSpace(h)) {
	case "date", "дата":
		return "date"
	case "amount", "сумма":
		return "amount"
	case "category", "категория":
		return "category"
	case "description", "описание":
		return "description"
	}
	return ""
}

func blankRecord(rec []string) bool {
	for _, v := range rec {
		if strings.TrimSpace(v) != "" {
			return false
		}
	}
	return true
}

func parseCSVRow(rec []string, cols map[string]int) (domain.Transaction, error) {
	get := func(name string) string {
		i, ok := cols[name]
		if !ok || i >= len(rec) {
			return ""
		}
		return strings.TrimSpace(rec[i])
	}
	var tx domain.Transaction

	rawAmount := strings.NewReplacer("\u00a0", "", " ", "", ",", ".").Replace(get("amount"))
	amount, err := strconv.ParseFloat(rawAmount, 64)
	if err != nil || math.IsNaN(amount) || math.IsInf(amount, 0) {
		return tx, fmt.Errorf("invalid amount %q", get("amount"))
	}
	tx.Amount = amount

	date := get("date")
	if date == "" {
		return tx, errors.New("date is required")
	}
	parsed, err := time.Parse(domain.DateLayout, date)
	if err != nil {
		if parsed, err = time.Parse("02.01.2006", date); err != nil {
			return tx, fmt.Errorf("invalid date %q (use YYYY-MM-DD)", date)
		}
	}
	tx.Date = parsed.Format(domain.DateLayout)
	tx.Category = csvUnsafe(get("category"))
	tx.Description = csvUnsafe(get("description"))
	return tx, nil
}
