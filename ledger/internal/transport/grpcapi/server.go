package grpcapi

import (
 "context"
 "errors"
 "log"
 "time"

 "github.com/DITLEKS/GO_Project/ledger"
 pb "github.com/DITLEKS/GO_Project/ledger/ledger/v1"
 "google.golang.org/grpc"
 "google.golang.org/grpc/codes"
 healthpb "google.golang.org/grpc/health/grpc_health_v1"
 "google.golang.org/grpc/status"
 "google.golang.org/protobuf/types/known/emptypb"
)

const ServiceName = "ledger.v1.LedgerService"

type Server struct {
 pb.UnimplementedLedgerServiceServer
 svc ledger.Service
}

func New(svc ledger.Service) *Server { return &Server{svc: svc} }

// Register installs RPC and dependency-aware readiness. accepting must be concurrency-safe.
func Register(server *grpc.Server, svc ledger.Service, accepting func() bool) {
 pb.RegisterLedgerServiceServer(server, New(svc))
 healthpb.RegisterHealthServer(server, &healthServer{svc: svc, accepting: accepting})
}

func rpcError(err error) error {
 if err == nil { return nil }
 var invalid *ledger.ValidationError
 switch {
 case errors.Is(err, context.DeadlineExceeded):
  return status.Error(codes.DeadlineExceeded, "request timeout")
 case errors.Is(err, context.Canceled):
  return status.Error(codes.Canceled, "request canceled")
 case errors.As(err, &invalid):
  return status.Error(codes.InvalidArgument, invalid.Error())
 case errors.Is(err, ledger.ErrBudgetExceeded):
  return status.Error(codes.FailedPrecondition, "budget exceeded")
 default:
  log.Printf("Ledger RPC internal error: %v", err)
  return status.Error(codes.Internal, "internal server error")
 }
}

func transaction(t ledger.Transaction) *pb.Transaction {
 return &pb.Transaction{Id: int64(t.ID), Amount: t.Amount, Category: t.Category, Description: t.Description, Date: t.Date}
}
func input(t *pb.CreateTransactionRequest) ledger.Transaction {
 return ledger.Transaction{Amount: t.GetAmount(), Category: t.GetCategory(), Description: t.GetDescription(), Date: t.GetDate()}
}
func budget(b ledger.Budget) *pb.Budget {
 return &pb.Budget{Category: b.Category, Limit: b.Limit, Period: b.Period}
}
func (s *Server) AddTransaction(ctx context.Context, req *pb.CreateTransactionRequest) (*pb.Transaction, error) {
 t, err := s.svc.AddTransaction(ctx, input(req))
 if err != nil { return nil, rpcError(err) }
 return transaction(t), nil
}
func (s *Server) ListTransactions(ctx context.Context, _ *emptypb.Empty) (*pb.ListTransactionsResponse, error) {
 rows, err := s.svc.ListTransactions(ctx)
 if err != nil { return nil, rpcError(err) }
 out := &pb.ListTransactionsResponse{}
 for _, row := range rows { out.Transactions = append(out.Transactions, transaction(row)) }
 return out, nil
}
func (s *Server) SetBudget(ctx context.Context, req *pb.CreateBudgetRequest) (*pb.Budget, error) {
 b, err := s.svc.SetBudget(ctx, ledger.Budget{Category: req.GetCategory(), Limit: req.GetLimit(), Period: req.GetPeriod()})
 if err != nil { return nil, rpcError(err) }
 return budget(b), nil
}
func (s *Server) ListBudgets(ctx context.Context, _ *emptypb.Empty) (*pb.ListBudgetsResponse, error) {
 rows, err := s.svc.ListBudgets(ctx)
 if err != nil { return nil, rpcError(err) }
 out := &pb.ListBudgetsResponse{}
 for _, row := range rows { out.Budgets = append(out.Budgets, budget(row)) }
 return out, nil
}
func (s *Server) GetReportSummary(ctx context.Context, req *pb.ReportSummaryRequest) (*pb.ReportSummaryResponse, error) {
 from, e1 := time.Parse("2006-01-02", req.GetFrom())
 to, e2 := time.Parse("2006-01-02", req.GetTo())
 if e1 != nil || e2 != nil || from.After(to) { return nil, status.Error(codes.InvalidArgument, "from/to must be YYYY-MM-DD and from <= to") }
 report, err := s.svc.ReportSummary(ctx, from, to)
 if err != nil { return nil, rpcError(err) }
 out := &pb.ReportSummaryResponse{From: report.From, To: report.To, Income: report.Income, Expenses: report.Expenses, Balance: report.Balance, Totals: make(map[string]float64)}
 for _, row := range report.Categories { out.Totals[row.Category] = row.Total }
 return out, nil
}
func (s *Server) ImportTransactions(ctx context.Context, req *pb.ImportTransactionsRequest) (*pb.ImportTransactionsResponse, error) {
 if req.GetWorkers() < 0 || req.GetWorkers() > int32(ledger.MaxImportWorkers) || len(req.GetTransactions()) > 1000 {
  return nil, status.Error(codes.InvalidArgument, "invalid workers or batch size")
 }
 rows := make([]ledger.Transaction, 0, len(req.GetTransactions()))
 for _, row := range req.GetTransactions() { rows = append(rows, input(row)) }
 result, err := s.svc.ImportTransactions(ctx, rows, int(req.GetWorkers()))
 if err != nil { return nil, rpcError(err) }
 out := &pb.ImportTransactionsResponse{Accepted: int32(result.Accepted), Rejected: int32(result.Rejected)}
 for _, item := range result.Errors { out.Errors = append(out.Errors, &pb.ImportError{Index: int32(item.Index), Error: item.Error}) }
 return out, nil
}

type healthServer struct {
 healthpb.UnimplementedHealthServer
 svc ledger.Service
 accepting func() bool
}
func (h *healthServer) Check(ctx context.Context, req *healthpb.HealthCheckRequest) (*healthpb.HealthCheckResponse, error) {
 if req.GetService() != "" && req.GetService() != ServiceName { return nil, status.Error(codes.NotFound, "unknown service") }
 out := &healthpb.HealthCheckResponse{Status: healthpb.HealthCheckResponse_NOT_SERVING}
 if h.accepting != nil && !h.accepting() { return out, nil }
 // An actual repository read checks PostgreSQL, not just the listening socket.
 if _, err := h.svc.ListBudgets(ctx); err != nil { return out, nil }
 if h.accepting == nil || h.accepting() { out.Status = healthpb.HealthCheckResponse_SERVING }
 return out, nil
}
