package grpcapi

import (
 "context"
 "errors"
 "net"
 "sync/atomic"
 "testing"
 "time"

 "github.com/DITLEKS/GO_Project/ledger"
 pb "github.com/DITLEKS/GO_Project/ledger/ledger/v1"
 "google.golang.org/grpc"
 "google.golang.org/grpc/codes"
 "google.golang.org/grpc/credentials/insecure"
 healthpb "google.golang.org/grpc/health/grpc_health_v1"
 "google.golang.org/grpc/status"
 "google.golang.org/grpc/test/bufconn"
)

type stub struct {
 ledger.Service
 deadline atomic.Bool
 dbFailed atomic.Bool
}
func (s *stub) AddTransaction(ctx context.Context, row ledger.Transaction) (ledger.Transaction, error) {
 _, ok := ctx.Deadline(); s.deadline.Store(ok); row.ID = 7; return row, nil
}
func (s *stub) ImportTransactions(_ context.Context, rows []ledger.Transaction, _ int) (ledger.ImportResult, error) {
 return ledger.ImportResult{Accepted: len(rows)}, nil
}
func (s *stub) ListBudgets(context.Context) ([]ledger.Budget, error) {
 if s.dbFailed.Load() { return nil, errors.New("database unavailable") }
 return []ledger.Budget{}, nil
}
func TestRPCAndReadiness(t *testing.T) {
 svc := &stub{}
 var draining atomic.Bool
 listener := bufconn.Listen(1 << 20)
 server := grpc.NewServer()
 Register(server, svc, func() bool { return !draining.Load() })
 go func() { _ = server.Serve(listener) }()
 t.Cleanup(func() { server.Stop(); _ = listener.Close() })
 conn, err := grpc.NewClient("passthrough:///buf", grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }), grpc.WithTransportCredentials(insecure.NewCredentials()))
 if err != nil { t.Fatal(err) }; t.Cleanup(func() { _ = conn.Close() })
 ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second); defer cancel()
 client := pb.NewLedgerServiceClient(conn)
 row, err := client.AddTransaction(ctx, &pb.CreateTransactionRequest{Amount: -5, Category: "food"})
 if err != nil || row.GetId() != 7 || !svc.deadline.Load() { t.Fatalf("RPC: row=%v err=%v", row, err) }
 bulk, err := client.ImportTransactions(ctx, &pb.ImportTransactionsRequest{Workers: 2, Transactions: []*pb.CreateTransactionRequest{{Amount: -1}, {Amount: -2}}})
 if err != nil || bulk.GetAccepted() != 2 { t.Fatalf("bulk=%v err=%v", bulk, err) }
 for _, req := range []*pb.ImportTransactionsRequest{{Workers: -1}, {Workers: 9}, {Transactions: make([]*pb.CreateTransactionRequest, 1001)}} {
  _, err := New(svc).ImportTransactions(ctx, req)
  if status.Code(err) != codes.InvalidArgument { t.Fatalf("invalid batch: %v", err) }
 }
 health := healthpb.NewHealthClient(conn)
 check := func(want healthpb.HealthCheckResponse_ServingStatus) {
  t.Helper(); out, err := health.Check(ctx, &healthpb.HealthCheckRequest{Service: ServiceName})
  if err != nil || out.GetStatus() != want { t.Fatalf("health=%v err=%v want=%v", out, err, want) }
 }
 check(healthpb.HealthCheckResponse_SERVING)
 svc.dbFailed.Store(true); check(healthpb.HealthCheckResponse_NOT_SERVING)
 svc.dbFailed.Store(false); draining.Store(true); check(healthpb.HealthCheckResponse_NOT_SERVING)
}
func TestErrorMapping(t *testing.T) {
 for _, tc := range []struct{ err error; code codes.Code }{
  {context.DeadlineExceeded, codes.DeadlineExceeded}, {context.Canceled, codes.Canceled},
  {ledger.ErrBudgetExceeded, codes.FailedPrecondition},
  {&ledger.ValidationError{Err: errors.New("invalid")}, codes.InvalidArgument},
  {errors.New("secret SQL details"), codes.Internal},
 } {
  got := rpcError(tc.err)
  if status.Code(got) != tc.code { t.Errorf("%v: %v", tc.err, got) }
  if tc.code == codes.Internal && status.Convert(got).Message() != "internal server error" { t.Fatal("internal error leaked") }
 }
}
