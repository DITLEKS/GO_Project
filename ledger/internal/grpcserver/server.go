// Package grpcserver exposes the Ledger service over gRPC.
// It only translates messages and errors; all rules live in internal/service.
package grpcserver

import (
	"context"
	"errors"
	"log"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/DITLEKS/GO_Project/ledger/internal/domain"
	"github.com/DITLEKS/GO_Project/ledger/internal/service"
	ledgerv1 "github.com/DITLEKS/GO_Project/ledger/ledger/v1"
)

// Server implements ledgerv1.LedgerServiceServer on top of service.Service.
type Server struct {
	ledgerv1.UnimplementedLedgerServiceServer
	svc service.Service
}

var _ ledgerv1.LedgerServiceServer = (*Server)(nil)

// New wires the gRPC handlers to the business logic.
func New(svc service.Service) *Server { return &Server{svc: svc} }

// ToStatus maps a domain error to a gRPC status:
//
//	validation error      -> InvalidArgument
//	budget exceeded       -> FailedPrecondition
//	deadline exceeded     -> DeadlineExceeded
//	context cancelled     -> Canceled
//	anything else         -> Internal (details are logged, not sent to the client)
func ToStatus(op string, err error) error {
	if err == nil {
		return nil
	}
	var invalid *domain.ValidationError
	switch {
	case errors.As(err, &invalid):
		return status.Error(codes.InvalidArgument, invalid.Error())
	case errors.Is(err, domain.ErrBudgetExceeded):
		return status.Error(codes.FailedPrecondition, "budget exceeded")
	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(codes.DeadlineExceeded, "deadline exceeded")
	case errors.Is(err, context.Canceled):
		return status.Error(codes.Canceled, "request cancelled")
	default:
		log.Printf("grpc %s: internal error: %v", op, err)
		return status.Error(codes.Internal, "internal error")
	}
}

func (s *Server) AddTransaction(ctx context.Context, req *ledgerv1.CreateTransactionRequest) (*ledgerv1.Transaction, error) {
	created, err := s.svc.AddTransaction(ctx, toDomainTransaction(req))
	if err != nil {
		return nil, ToStatus("AddTransaction", err)
	}
	return toProtoTransaction(created), nil
}

func (s *Server) ListTransactions(ctx context.Context, _ *emptypb.Empty) (*ledgerv1.ListTransactionsResponse, error) {
	list, err := s.svc.ListTransactions(ctx)
	if err != nil {
		return nil, ToStatus("ListTransactions", err)
	}
	resp := &ledgerv1.ListTransactionsResponse{Transactions: make([]*ledgerv1.Transaction, 0, len(list))}
	for _, t := range list {
		resp.Transactions = append(resp.Transactions, toProtoTransaction(t))
	}
	return resp, nil
}

func (s *Server) SetBudget(ctx context.Context, req *ledgerv1.CreateBudgetRequest) (*ledgerv1.Budget, error) {
	saved, err := s.svc.SetBudget(ctx, domain.Budget{Category: req.GetCategory(), Limit: req.GetLimit(), Period: req.GetPeriod()})
	if err != nil {
		return nil, ToStatus("SetBudget", err)
	}
	return toProtoBudget(saved), nil
}

func (s *Server) ListBudgets(ctx context.Context, _ *emptypb.Empty) (*ledgerv1.ListBudgetsResponse, error) {
	list, err := s.svc.ListBudgets(ctx)
	if err != nil {
		return nil, ToStatus("ListBudgets", err)
	}
	resp := &ledgerv1.ListBudgetsResponse{Budgets: make([]*ledgerv1.Budget, 0, len(list))}
	for _, b := range list {
		resp.Budgets = append(resp.Budgets, toProtoBudget(b))
	}
	return resp, nil
}

// GetReportSummary runs the concurrent report from homework 9.
func (s *Server) GetReportSummary(ctx context.Context, req *ledgerv1.ReportSummaryRequest) (*ledgerv1.ReportSummaryResponse, error) {
	from, errFrom := time.Parse(domain.DateLayout, req.GetFrom())
	to, errTo := time.Parse(domain.DateLayout, req.GetTo())
	if errFrom != nil || errTo != nil {
		return nil, status.Error(codes.InvalidArgument, "from/to must be YYYY-MM-DD and from <= to")
	}
	report, err := s.svc.ReportSummary(ctx, from, to)
	if err != nil {
		return nil, ToStatus("GetReportSummary", err)
	}
	totals := make(map[string]float64, len(report.Categories))
	for _, c := range report.Categories {
		totals[c.Category] = c.Total
	}
	resp := &ledgerv1.ReportSummaryResponse{
		Totals: totals, From: report.From, To: report.To,
		Income: report.Income, Expenses: report.Expenses, Balance: report.Balance,
	}
	for _, c := range report.Categories {
		item := &ledgerv1.CategoryReport{Category: c.Category, Total: c.Total, Expenses: c.Expenses}
		if c.BudgetLimit != nil && c.BudgetUsedPercent != nil {
			item.HasBudget, item.BudgetLimit, item.BudgetUsedPercent = true, *c.BudgetLimit, *c.BudgetUsedPercent
		}
		resp.Categories = append(resp.Categories, item)
	}
	return resp, nil
}

func (s *Server) ExportTransactionsCSV(ctx context.Context, req *ledgerv1.ExportTransactionsCSVRequest) (*ledgerv1.ExportTransactionsCSVResponse, error) {
	data, err := s.svc.ExportCSV(ctx, req.GetFrom(), req.GetTo())
	if err != nil {
		return nil, ToStatus("ExportTransactionsCSV", err)
	}
	return &ledgerv1.ExportTransactionsCSVResponse{Csv: data}, nil
}

func (s *Server) ImportTransactionsCSV(ctx context.Context, req *ledgerv1.ImportTransactionsCSVRequest) (*ledgerv1.ImportTransactionsResponse, error) {
	result, err := s.svc.ImportCSV(ctx, req.GetCsv(), int(req.GetWorkers()))
	if err != nil {
		log.Printf("grpc ImportTransactionsCSV: partial result accepted=%d rejected=%d", result.Accepted, result.Rejected)
		return nil, ToStatus("ImportTransactionsCSV", err)
	}
	return toProtoImportResult(result), nil
}

func toProtoImportResult(result domain.ImportResult) *ledgerv1.ImportTransactionsResponse {
	resp := &ledgerv1.ImportTransactionsResponse{Accepted: int32(result.Accepted), Rejected: int32(result.Rejected)}
	for _, e := range result.Errors {
		resp.Errors = append(resp.Errors, &ledgerv1.ImportError{Index: int32(e.Index), Error: e.Error})
	}
	return resp
}

func (s *Server) ImportTransactions(ctx context.Context, req *ledgerv1.ImportTransactionsRequest) (*ledgerv1.ImportTransactionsResponse, error) {
	txs := make([]domain.Transaction, 0, len(req.GetTransactions()))
	for _, item := range req.GetTransactions() {
		txs = append(txs, toDomainTransaction(item))
	}
	result, err := s.svc.ImportTransactions(ctx, txs, int(req.GetWorkers()))
	if err != nil {
		log.Printf("grpc ImportTransactions: partial result accepted=%d rejected=%d of %d", result.Accepted, result.Rejected, len(txs))
		return nil, ToStatus("ImportTransactions", err)
	}
	return toProtoImportResult(result), nil
}

func toDomainTransaction(r *ledgerv1.CreateTransactionRequest) domain.Transaction {
	return domain.Transaction{Amount: r.GetAmount(), Category: r.GetCategory(), Description: r.GetDescription(), Date: r.GetDate()}
}

func toProtoTransaction(t domain.Transaction) *ledgerv1.Transaction {
	return &ledgerv1.Transaction{Id: int64(t.ID), Amount: t.Amount, Category: t.Category, Description: t.Description, Date: t.Date}
}

func toProtoBudget(b domain.Budget) *ledgerv1.Budget {
	return &ledgerv1.Budget{Category: b.Category, Limit: b.Limit, Period: b.Period}
}
