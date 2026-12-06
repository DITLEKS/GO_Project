package ledgerclient

import (
 "context"
 "errors"
 "net"
 "testing"
 "time"

 "github.com/DITLEKS/GO_Project/ledger"
 pb "github.com/DITLEKS/GO_Project/gateway/ledger/v1"
 "google.golang.org/grpc"
 "google.golang.org/grpc/codes"
 "google.golang.org/grpc/credentials/insecure"
 "google.golang.org/grpc/status"
 "google.golang.org/grpc/test/bufconn"
)

type rpcStub struct{ pb.UnimplementedLedgerServiceServer }
func (*rpcStub) AddTransaction(ctx context.Context, req *pb.CreateTransactionRequest) (*pb.Transaction, error) {
 switch req.GetCategory() {
 case "invalid": return nil, status.Error(codes.InvalidArgument, "invalid data")
 case "budget": return nil, status.Error(codes.FailedPrecondition, "budget exceeded")
 case "slow": <-ctx.Done(); return nil, status.FromContextError(ctx.Err()).Err()
 }
 return &pb.Transaction{Id: 9, Category: req.GetCategory(), Amount: req.GetAmount()}, nil
}
func (*rpcStub) GetReportSummary(_ context.Context, req *pb.ReportSummaryRequest) (*pb.ReportSummaryResponse, error) {
 return &pb.ReportSummaryResponse{From: req.GetFrom(), To: req.GetTo(), Income: 10, Expenses: 11, Balance: -1, Totals: map[string]float64{"b": -3, "a": 2}}, nil
}
func TestClientRPC(t *testing.T) {
 listener := bufconn.Listen(1 << 20); server := grpc.NewServer()
 pb.RegisterLedgerServiceServer(server, &rpcStub{})
 go func() { _ = server.Serve(listener) }()
 t.Cleanup(func() { server.Stop(); _ = listener.Close() })
 conn, err := grpc.NewClient("passthrough:///buf", grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }), grpc.WithTransportCredentials(insecure.NewCredentials()))
 if err != nil { t.Fatal(err) }; t.Cleanup(func() { _ = conn.Close() })
 client := New(conn)
 ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second); defer cancel()
 row, err := client.AddTransaction(ctx, ledger.Transaction{Amount: -5, Category: "food"})
 if err != nil || row.ID != 9 || row.Amount != -5 { t.Fatalf("row=%v err=%v", row, err) }
 _, err = client.AddTransaction(ctx, ledger.Transaction{Category: "invalid"})
 var invalid *ledger.ValidationError
 if !errors.As(err, &invalid) { t.Fatalf("validation: %v", err) }
 _, err = client.AddTransaction(ctx, ledger.Transaction{Category: "budget"})
 if !errors.Is(err, ledger.ErrBudgetExceeded) { t.Fatalf("budget: %v", err) }
 date, _ := time.Parse("2006-01-02", "2026-12-01")
 report, err := client.ReportSummary(ctx, date, date)
 if err != nil || len(report.Categories) != 2 { t.Fatalf("report=%v err=%v", report, err) }
 if report.Categories[0].Category != "a" || report.Income != 10 || report.Expenses != 11 || report.Balance != -1 { t.Fatalf("report contract: %v", report) }
 short, stop := context.WithTimeout(ctx, 10*time.Millisecond); defer stop()
 _, err = client.AddTransaction(short, ledger.Transaction{Category: "slow"})
 if !errors.Is(err, context.DeadlineExceeded) { t.Fatalf("deadline: %v", err) }
}
func TestErrorMapping(t *testing.T) {
 if !errors.Is(rpcError(status.Error(codes.Aborted, "budget")), ledger.ErrBudgetExceeded) { t.Fatal("Aborted mapping") }
 if !errors.Is(rpcError(status.Error(codes.Canceled, "canceled")), context.Canceled) { t.Fatal("Canceled mapping") }
 if status.Code(rpcError(status.Error(codes.Internal, "internal server error"))) != codes.Internal { t.Fatal("Internal mapping") }
}
