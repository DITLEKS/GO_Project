package ledgerclient

import (
 "context"
 "errors"
 "sort"
 "time"

 "github.com/DITLEKS/GO_Project/ledger"
 pb "github.com/DITLEKS/GO_Project/gateway/ledger/v1"
 "google.golang.org/grpc"
 "google.golang.org/grpc/codes"
 healthpb "google.golang.org/grpc/health/grpc_health_v1"
 "google.golang.org/grpc/status"
 "google.golang.org/protobuf/types/known/emptypb"
)

// Client implements the existing HTTP port exclusively through RPC.
// Ledger imports below provide compatibility types; no factory or business logic is called.
type Client struct {
 rpc pb.LedgerServiceClient
 health healthpb.HealthClient
}
var _ ledger.Service = (*Client)(nil)

func New(conn grpc.ClientConnInterface) *Client {
 return &Client{rpc: pb.NewLedgerServiceClient(conn), health: healthpb.NewHealthClient(conn)}
}
func rpcError(err error) error {
 if err == nil { return nil }
 switch status.Code(err) {
 case codes.InvalidArgument:
  return &ledger.ValidationError{Err: errors.New(status.Convert(err).Message())}
 case codes.FailedPrecondition, codes.Aborted:
  return ledger.ErrBudgetExceeded
 case codes.DeadlineExceeded:
  return context.DeadlineExceeded
 case codes.Canceled:
  return context.Canceled
 default:
  return err
 }
}
func input(t ledger.Transaction) *pb.CreateTransactionRequest {
 return &pb.CreateTransactionRequest{Amount: t.Amount, Category: t.Category, Description: t.Description, Date: t.Date}
}
func transaction(t *pb.Transaction) ledger.Transaction {
 return ledger.Transaction{ID: int(t.GetId()), Amount: t.GetAmount(), Category: t.GetCategory(), Description: t.GetDescription(), Date: t.GetDate()}
}
func budget(b *pb.Budget) ledger.Budget {
 return ledger.Budget{Category: b.GetCategory(), Limit: b.GetLimit(), Period: b.GetPeriod()}
}
func (c *Client) AddTransaction(ctx context.Context, t ledger.Transaction) (ledger.Transaction, error) {
 out, err := c.rpc.AddTransaction(ctx, input(t))
 if err != nil { return ledger.Transaction{}, rpcError(err) }
 return transaction(out), nil
}
func (c *Client) ListTransactions(ctx context.Context) ([]ledger.Transaction, error) {
 out, err := c.rpc.ListTransactions(ctx, &emptypb.Empty{})
 if err != nil { return nil, rpcError(err) }
 rows := make([]ledger.Transaction, 0, len(out.GetTransactions()))
 for _, row := range out.GetTransactions() { rows = append(rows, transaction(row)) }
 return rows, nil
}
func (c *Client) SetBudget(ctx context.Context, b ledger.Budget) (ledger.Budget, error) {
 out, err := c.rpc.SetBudget(ctx, &pb.CreateBudgetRequest{Category: b.Category, Limit: b.Limit, Period: b.Period})
 if err != nil { return ledger.Budget{}, rpcError(err) }
 return budget(out), nil
}
func (c *Client) ListBudgets(ctx context.Context) ([]ledger.Budget, error) {
 out, err := c.rpc.ListBudgets(ctx, &emptypb.Empty{})
 if err != nil { return nil, rpcError(err) }
 rows := make([]ledger.Budget, 0, len(out.GetBudgets()))
 for _, row := range out.GetBudgets() { rows = append(rows, budget(row)) }
 return rows, nil
}
func (c *Client) ReportSummary(ctx context.Context, from, to time.Time) (ledger.ReportSummary, error) {
 out, err := c.rpc.GetReportSummary(ctx, &pb.ReportSummaryRequest{From: from.Format("2006-01-02"), To: to.Format("2006-01-02")})
 if err != nil { return ledger.ReportSummary{}, rpcError(err) }
 report := ledger.ReportSummary{From: out.GetFrom(), To: out.GetTo(), Income: out.GetIncome(), Expenses: out.GetExpenses(), Balance: out.GetBalance(), Categories: make([]ledger.CategorySummary, 0, len(out.GetTotals()))}
 keys := make([]string, 0, len(out.GetTotals()))
 for key := range out.GetTotals() { keys = append(keys, key) }
 sort.Strings(keys)
 for _, key := range keys { report.Categories = append(report.Categories, ledger.CategorySummary{Category: key, Total: out.GetTotals()[key]}) }
 return report, nil
}
func (c *Client) ImportTransactions(ctx context.Context, rows []ledger.Transaction, workers int) (ledger.ImportResult, error) {
 if workers < 0 || workers > ledger.MaxImportWorkers || len(rows) > 1000 {
  return ledger.ImportResult{}, &ledger.ValidationError{Err: errors.New("invalid workers or batch size")}
 }
 req := &pb.ImportTransactionsRequest{Workers: int32(workers)}
 for _, row := range rows { req.Transactions = append(req.Transactions, input(row)) }
 out, err := c.rpc.ImportTransactions(ctx, req)
 if err != nil { return ledger.ImportResult{}, rpcError(err) }
 result := ledger.ImportResult{Accepted: int(out.GetAccepted()), Rejected: int(out.GetRejected()), Errors: make([]ledger.ImportError, 0, len(out.GetErrors()))}
 for _, item := range out.GetErrors() { result.Errors = append(result.Errors, ledger.ImportError{Index: int(item.GetIndex()), Error: item.GetError()}) }
 return result, nil
}
func (c *Client) Ready(ctx context.Context) error {
 out, err := c.health.Check(ctx, &healthpb.HealthCheckRequest{Service: "ledger.v1.LedgerService"}, grpc.WaitForReady(true))
 if err != nil { return err }
 if out.GetStatus() != healthpb.HealthCheckResponse_SERVING { return errors.New("Ledger is not ready") }
 return nil
}
