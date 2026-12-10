package api

import (
	"context"
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	ledgerv1 "github.com/DITLEKS/GO_Project/gateway/ledger/v1"
)

// fakeLedger is an in-memory LedgerServiceClient. It reproduces the status codes
// of the real Ledger server, so handler tests need neither a database nor a network.
type fakeLedger struct {
	mu      sync.Mutex
	nextID  int64
	txs     []*ledgerv1.Transaction
	budgets map[string]*ledgerv1.Budget

	// failWith, when set, is returned by every method (after waiting for blockOnCtx).
	failWith error
	// blockOnCtx makes every method wait until the request context is done and return its status.
	blockOnCtx bool

	// last request seen by ImportTransactions.
	importReq *ledgerv1.ImportTransactionsRequest
	importRes *ledgerv1.ImportTransactionsResponse

	// reportCategories, if set, is returned by GetReportSummary as the detailed categories.
	reportCategories []*ledgerv1.CategoryReport

	// lastUser is the user id found in the context of the last call.
	lastUser int64

	// last requests seen by the CSV methods.
	exportReq    *ledgerv1.ExportTransactionsCSVRequest
	importCSVReq *ledgerv1.ImportTransactionsCSVRequest
}

var _ ledgerv1.LedgerServiceClient = (*fakeLedger)(nil)

func newFakeLedger() *fakeLedger { return &fakeLedger{budgets: map[string]*ledgerv1.Budget{}} }

// intercept applies blockOnCtx / failWith.
func (f *fakeLedger) intercept(ctx context.Context) error {
	if id, ok := UserID(ctx); ok {
		f.mu.Lock()
		f.lastUser = id
		f.mu.Unlock()
	}
	if f.blockOnCtx {
		<-ctx.Done()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return status.Error(codes.DeadlineExceeded, ctx.Err().Error())
		}
		return status.Error(codes.Canceled, ctx.Err().Error())
	}
	return f.failWith
}

func (f *fakeLedger) AddTransaction(ctx context.Context, in *ledgerv1.CreateTransactionRequest, _ ...grpc.CallOption) (*ledgerv1.Transaction, error) {
	if err := f.intercept(ctx); err != nil {
		return nil, err
	}
	if in.GetAmount() == 0 || math.IsNaN(in.GetAmount()) {
		return nil, status.Error(codes.InvalidArgument, "сумма транзакции не может быть равна нулю или быть некорректным числом")
	}
	category := strings.TrimSpace(in.GetCategory())
	if category == "" {
		return nil, status.Error(codes.InvalidArgument, "категория транзакции не может быть пустой")
	}
	if in.GetDate() != "" {
		if _, err := time.Parse("2006-01-02", in.GetDate()); err != nil {
			return nil, status.Error(codes.InvalidArgument, "дата должна быть в формате ГГГГ-ММ-ДД")
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if b, ok := f.budgets[category]; ok && in.GetAmount() < 0 {
		spent := 0.0
		for _, t := range f.txs {
			if t.GetCategory() == category && t.GetAmount() < 0 {
				spent -= t.GetAmount()
			}
		}
		if spent-in.GetAmount() > b.GetLimit() {
			return nil, status.Error(codes.FailedPrecondition, "budget exceeded")
		}
	}
	f.nextID++
	tx := &ledgerv1.Transaction{Id: f.nextID, Amount: in.GetAmount(), Category: category, Description: in.GetDescription(), Date: in.GetDate()}
	f.txs = append(f.txs, tx)
	return tx, nil
}

func (f *fakeLedger) ListTransactions(ctx context.Context, _ *emptypb.Empty, _ ...grpc.CallOption) (*ledgerv1.ListTransactionsResponse, error) {
	if err := f.intercept(ctx); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return &ledgerv1.ListTransactionsResponse{Transactions: append([]*ledgerv1.Transaction(nil), f.txs...)}, nil
}

func (f *fakeLedger) SetBudget(ctx context.Context, in *ledgerv1.CreateBudgetRequest, _ ...grpc.CallOption) (*ledgerv1.Budget, error) {
	if err := f.intercept(ctx); err != nil {
		return nil, err
	}
	category := strings.TrimSpace(in.GetCategory())
	if category == "" || !(in.GetLimit() > 0) {
		return nil, status.Error(codes.InvalidArgument, "некорректный бюджет")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	b := &ledgerv1.Budget{Category: category, Limit: in.GetLimit(), Period: in.GetPeriod()}
	f.budgets[category] = b
	return b, nil
}

func (f *fakeLedger) ListBudgets(ctx context.Context, _ *emptypb.Empty, _ ...grpc.CallOption) (*ledgerv1.ListBudgetsResponse, error) {
	if err := f.intercept(ctx); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	resp := &ledgerv1.ListBudgetsResponse{}
	for _, b := range f.budgets {
		resp.Budgets = append(resp.Budgets, b)
	}
	sort.Slice(resp.Budgets, func(i, j int) bool { return resp.Budgets[i].Category < resp.Budgets[j].Category })
	return resp, nil
}

func (f *fakeLedger) GetReportSummary(ctx context.Context, in *ledgerv1.ReportSummaryRequest, _ ...grpc.CallOption) (*ledgerv1.ReportSummaryResponse, error) {
	if err := f.intercept(ctx); err != nil {
		return nil, err
	}
	if in.GetFrom() > in.GetTo() {
		return nil, status.Error(codes.InvalidArgument, "from must be before or equal to to")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	resp := &ledgerv1.ReportSummaryResponse{Totals: map[string]float64{}, From: in.GetFrom(), To: in.GetTo()}
	for _, t := range f.txs {
		if t.GetDate() < in.GetFrom() || t.GetDate() > in.GetTo() {
			continue
		}
		resp.Totals[t.GetCategory()] += t.GetAmount()
		if t.GetAmount() > 0 {
			resp.Income += t.GetAmount()
		} else {
			resp.Expenses -= t.GetAmount()
		}
	}
	resp.Balance = resp.Income - resp.Expenses
	resp.Categories = f.reportCategories
	return resp, nil
}

func (f *fakeLedger) ImportTransactions(ctx context.Context, in *ledgerv1.ImportTransactionsRequest, _ ...grpc.CallOption) (*ledgerv1.ImportTransactionsResponse, error) {
	if err := f.intercept(ctx); err != nil {
		return nil, err
	}
	f.importReq = in
	if f.importRes != nil {
		return f.importRes, nil
	}
	return &ledgerv1.ImportTransactionsResponse{}, nil
}

// CSV calls are recorded; the real parsing is covered by the Ledger tests.
func (f *fakeLedger) ExportTransactionsCSV(ctx context.Context, in *ledgerv1.ExportTransactionsCSVRequest, _ ...grpc.CallOption) (*ledgerv1.ExportTransactionsCSVResponse, error) {
	if err := f.intercept(ctx); err != nil {
		return nil, err
	}
	f.exportReq = in
	return &ledgerv1.ExportTransactionsCSVResponse{Csv: []byte("date,amount,category,description\n2026-11-01,-5.00,food,\n")}, nil
}

func (f *fakeLedger) ImportTransactionsCSV(ctx context.Context, in *ledgerv1.ImportTransactionsCSVRequest, _ ...grpc.CallOption) (*ledgerv1.ImportTransactionsResponse, error) {
	if err := f.intercept(ctx); err != nil {
		return nil, err
	}
	f.importCSVReq = in
	if f.importRes != nil {
		return f.importRes, nil
	}
	return &ledgerv1.ImportTransactionsResponse{Accepted: 1}, nil
}
