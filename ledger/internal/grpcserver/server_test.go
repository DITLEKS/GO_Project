package grpcserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/DITLEKS/GO_Project/ledger/internal/domain"
	ledgerv1 "github.com/DITLEKS/GO_Project/ledger/ledger/v1"
)

func TestMain(m *testing.M) {
	log.SetOutput(io.Discard)
	os.Exit(m.Run())
}

// stubService implements service.Service without a database.
type stubService struct {
	err    error
	report domain.ReportSummary
	tx     domain.Transaction
	last   struct {
		from, to time.Time
		workers  int
		txs      []domain.Transaction
	}
	importRes domain.ImportResult
	csvOut    []byte
	csvIn     []byte
	csvFrom   string
	csvTo     string
	user      int64
}

func (s *stubService) ExportCSV(ctx context.Context, from, to string) ([]byte, error) {
	s.csvFrom, s.csvTo, s.user = from, to, domain.UserFromContext(ctx)
	return s.csvOut, s.err
}
func (s *stubService) ImportCSV(ctx context.Context, data []byte, workers int) (domain.ImportResult, error) {
	s.csvIn, s.last.workers, s.user = data, workers, domain.UserFromContext(ctx)
	return s.importRes, s.err
}

func (s *stubService) SetBudget(_ context.Context, b domain.Budget) (domain.Budget, error) {
	return b, s.err
}
func (s *stubService) ListBudgets(context.Context) ([]domain.Budget, error) {
	return []domain.Budget{{Category: "еда", Limit: 10, Period: "месяц"}}, s.err
}
func (s *stubService) AddTransaction(_ context.Context, t domain.Transaction) (domain.Transaction, error) {
	s.tx = t
	t.ID = 42
	return t, s.err
}
func (s *stubService) ListTransactions(context.Context) ([]domain.Transaction, error) {
	return []domain.Transaction{{ID: 1, Amount: -5, Category: "еда", Date: "2026-11-01"}}, s.err
}
func (s *stubService) ReportSummary(_ context.Context, from, to time.Time) (domain.ReportSummary, error) {
	s.last.from, s.last.to = from, to
	return s.report, s.err
}
func (s *stubService) ImportTransactions(_ context.Context, txs []domain.Transaction, workers int) (domain.ImportResult, error) {
	s.last.txs, s.last.workers = txs, workers
	return s.importRes, s.err
}

// start runs a real gRPC server over an in-memory connection and returns a client.
// Every call carries user id 7, as Gateway would add it after validating the JWT.
func start(t *testing.T, svc *stubService) ledgerv1.LedgerServiceClient {
	t.Helper()
	return dial(t, svc, "7")
}

// dial connects with the given x-user-id value; an empty value sends no metadata at all.
func dial(t *testing.T, svc *stubService, userID string) ledgerv1.LedgerServiceClient {
	t.Helper()
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer(grpc.UnaryInterceptor(UserInterceptor))
	ledgerv1.RegisterLedgerServiceServer(srv, New(svc))
	go func() { _ = srv.Serve(lis) }()
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithUnaryInterceptor(func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
			if userID != "" {
				ctx = metadata.AppendToOutgoingContext(ctx, UserMetadataKey, userID)
			}
			return invoker(ctx, method, req, reply, cc, opts...)
		}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(); srv.Stop() })
	return ledgerv1.NewLedgerServiceClient(conn)
}

func TestErrorsMapToGRPCCodes(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		code codes.Code
	}{
		{"validation", &domain.ValidationError{Err: errors.New("bad input")}, codes.InvalidArgument},
		{"wrapped_validation", fmt.Errorf("wrap: %w", &domain.ValidationError{Err: errors.New("bad")}), codes.InvalidArgument},
		{"budget", fmt.Errorf("%w: category %q", domain.ErrBudgetExceeded, "еда"), codes.FailedPrecondition},
		{"deadline", context.DeadlineExceeded, codes.DeadlineExceeded},
		{"canceled", context.Canceled, codes.Canceled},
		{"internal", errors.New("pq: connection refused"), codes.Internal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := start(t, &stubService{err: tc.err})
			ctx := context.Background()
			calls := map[string]func() error{
				"AddTransaction":   func() error { _, err := client.AddTransaction(ctx, &ledgerv1.CreateTransactionRequest{}); return err },
				"ListTransactions": func() error { _, err := client.ListTransactions(ctx, &emptypb.Empty{}); return err },
				"SetBudget":        func() error { _, err := client.SetBudget(ctx, &ledgerv1.CreateBudgetRequest{}); return err },
				"ListBudgets":      func() error { _, err := client.ListBudgets(ctx, &emptypb.Empty{}); return err },
				"GetReportSummary": func() error {
					_, err := client.GetReportSummary(ctx, &ledgerv1.ReportSummaryRequest{From: "2026-11-01", To: "2026-11-30"})
					return err
				},
				"ImportTransactions": func() error {
					_, err := client.ImportTransactions(ctx, &ledgerv1.ImportTransactionsRequest{})
					return err
				},
			}
			for name, call := range calls {
				if got := status.Code(call()); got != tc.code {
					t.Errorf("%s: code %s, want %s", name, got, tc.code)
				}
			}
		})
	}
}

func TestInternalErrorDetailsAreHidden(t *testing.T) {
	client := start(t, &stubService{err: errors.New("password=secret host=db")})
	_, err := client.ListBudgets(context.Background(), &emptypb.Empty{})
	if st, _ := status.FromError(err); st.Message() != "internal error" {
		t.Fatalf("internal details leaked: %q", st.Message())
	}
}

func TestValidationMessageIsKept(t *testing.T) {
	client := start(t, &stubService{err: &domain.ValidationError{Err: errors.New("категория транзакции не может быть пустой")}})
	_, err := client.AddTransaction(context.Background(), &ledgerv1.CreateTransactionRequest{Amount: 1})
	if st, _ := status.FromError(err); st.Message() != "категория транзакции не может быть пустой" {
		t.Fatalf("message %q", st.Message())
	}
}

func TestAddTransactionAndLists(t *testing.T) {
	svc := &stubService{}
	client := start(t, svc)
	ctx := context.Background()
	created, err := client.AddTransaction(ctx, &ledgerv1.CreateTransactionRequest{Amount: -3, Category: "еда", Description: "кофе", Date: "2026-11-01"})
	if err != nil || created.GetId() != 42 || created.GetAmount() != -3 || created.GetCategory() != "еда" {
		t.Fatalf("%v, %v", created, err)
	}
	if svc.tx != (domain.Transaction{Amount: -3, Category: "еда", Description: "кофе", Date: "2026-11-01"}) {
		t.Fatalf("service got %+v", svc.tx)
	}
	txs, err := client.ListTransactions(ctx, &emptypb.Empty{})
	if err != nil || len(txs.GetTransactions()) != 1 || txs.GetTransactions()[0].GetId() != 1 {
		t.Fatalf("%v, %v", txs, err)
	}
	budgets, err := client.ListBudgets(ctx, &emptypb.Empty{})
	if err != nil || len(budgets.GetBudgets()) != 1 || budgets.GetBudgets()[0].GetPeriod() != "месяц" {
		t.Fatalf("%v, %v", budgets, err)
	}
	b, err := client.SetBudget(ctx, &ledgerv1.CreateBudgetRequest{Category: "еда", Limit: 5})
	if err != nil || b.GetCategory() != "еда" || b.GetLimit() != 5 {
		t.Fatalf("%v, %v", b, err)
	}
}

func TestGetReportSummary(t *testing.T) {
	svc := &stubService{report: domain.ReportSummary{
		From: "2026-11-01", To: "2026-11-30", Income: 100, Expenses: 30, Balance: 70,
		Categories: []domain.CategorySummary{{Category: "еда", Total: -30}, {Category: "зарплата", Total: 100}},
	}}
	client := start(t, svc)
	resp, err := client.GetReportSummary(context.Background(), &ledgerv1.ReportSummaryRequest{From: "2026-11-01", To: "2026-11-30"})
	if err != nil {
		t.Fatal(err)
	}
	if resp.GetTotals()["еда"] != -30 || resp.GetTotals()["зарплата"] != 100 || len(resp.GetTotals()) != 2 ||
		resp.GetIncome() != 100 || resp.GetExpenses() != 30 || resp.GetBalance() != 70 || resp.GetFrom() != "2026-11-01" {
		t.Fatalf("unexpected response: %v", resp)
	}
	if svc.last.from.Format(domain.DateLayout) != "2026-11-01" || svc.last.to.Format(domain.DateLayout) != "2026-11-30" {
		t.Fatalf("service got %v..%v", svc.last.from, svc.last.to)
	}
	for _, bad := range []*ledgerv1.ReportSummaryRequest{{From: "x", To: "2026-11-30"}, {From: "2026-11-01"}, {}} {
		_, err := client.GetReportSummary(context.Background(), bad)
		if status.Code(err) != codes.InvalidArgument {
			t.Errorf("%v: code %s, want InvalidArgument", bad, status.Code(err))
		}
	}
}

func TestImportTransactions(t *testing.T) {
	svc := &stubService{importRes: domain.ImportResult{Accepted: 1, Rejected: 1, Errors: []domain.ImportError{{Index: 1, Error: "budget exceeded"}}}}
	client := start(t, svc)
	resp, err := client.ImportTransactions(context.Background(), &ledgerv1.ImportTransactionsRequest{
		Workers: 3,
		Transactions: []*ledgerv1.CreateTransactionRequest{
			{Amount: -1, Category: "еда"}, {Amount: -2, Category: "еда", Date: "2026-11-02"},
		},
	})
	if err != nil || resp.GetAccepted() != 1 || resp.GetRejected() != 1 || len(resp.GetErrors()) != 1 || resp.GetErrors()[0].GetIndex() != 1 || resp.GetErrors()[0].GetError() != "budget exceeded" {
		t.Fatalf("%v, %v", resp, err)
	}
	if svc.last.workers != 3 || len(svc.last.txs) != 2 || svc.last.txs[1].Date != "2026-11-02" {
		t.Fatalf("service got workers=%d txs=%+v", svc.last.workers, svc.last.txs)
	}
}

func TestUserInterceptorRejectsMissingOrInvalidUser(t *testing.T) {
	for _, tc := range []struct{ name, user string }{{"missing", ""}, {"not_a_number", "abc"}, {"zero", "0"}, {"negative", "-5"}} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &stubService{}
			client := dial(t, svc, tc.user)
			_, err := client.AddTransaction(context.Background(), &ledgerv1.CreateTransactionRequest{Amount: -1, Category: "еда"})
			if status.Code(err) != codes.Unauthenticated {
				t.Fatalf("code %s, want Unauthenticated", status.Code(err))
			}
			if svc.tx != (domain.Transaction{}) {
				t.Fatal("service must not be called without a user")
			}
		})
	}
}

func TestUserIDReachesService(t *testing.T) {
	svc := &stubService{csvOut: []byte("date,amount,category,description\n")}
	client := start(t, svc)
	if _, err := client.ExportTransactionsCSV(context.Background(), &ledgerv1.ExportTransactionsCSVRequest{From: "2026-01-01", To: "2026-01-31"}); err != nil {
		t.Fatal(err)
	}
	if svc.user != 7 || svc.csvFrom != "2026-01-01" || svc.csvTo != "2026-01-31" {
		t.Fatalf("service got user=%d from=%q to=%q", svc.user, svc.csvFrom, svc.csvTo)
	}
}

func TestCSVRPCs(t *testing.T) {
	svc := &stubService{
		csvOut:    []byte("date,amount,category,description\n2026-01-01,-5.00,еда,\n"),
		importRes: domain.ImportResult{Accepted: 1, Rejected: 1, Errors: []domain.ImportError{{Index: 3, Error: "invalid amount \"x\""}}},
	}
	client := start(t, svc)
	exp, err := client.ExportTransactionsCSV(context.Background(), &ledgerv1.ExportTransactionsCSVRequest{})
	if err != nil || string(exp.GetCsv()) != string(svc.csvOut) {
		t.Fatalf("export: %v, %v", exp, err)
	}
	imp, err := client.ImportTransactionsCSV(context.Background(), &ledgerv1.ImportTransactionsCSVRequest{Csv: []byte("a,b"), Workers: 2})
	if err != nil || imp.GetAccepted() != 1 || imp.GetRejected() != 1 || imp.GetErrors()[0].GetIndex() != 3 {
		t.Fatalf("import: %v, %v", imp, err)
	}
	if string(svc.csvIn) != "a,b" || svc.last.workers != 2 {
		t.Fatalf("service got %q workers=%d", svc.csvIn, svc.last.workers)
	}
	bad := start(t, &stubService{err: &domain.ValidationError{Err: errors.New("csv is empty")}})
	if _, err := bad.ImportTransactionsCSV(context.Background(), &ledgerv1.ImportTransactionsCSVRequest{}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("code %s, want InvalidArgument", status.Code(err))
	}
}

func TestReportSummaryCarriesBudgetUsage(t *testing.T) {
	limit, pct := 100.0, 25.0
	svc := &stubService{report: domain.ReportSummary{From: "2026-11-01", To: "2026-11-30", Expenses: 25, Balance: -25,
		Categories: []domain.CategorySummary{
			{Category: "еда", Total: -25, Expenses: 25, BudgetLimit: &limit, BudgetUsedPercent: &pct},
			{Category: "такси", Total: -5, Expenses: 5},
		}}}
	resp, err := start(t, svc).GetReportSummary(context.Background(), &ledgerv1.ReportSummaryRequest{From: "2026-11-01", To: "2026-11-30"})
	if err != nil || len(resp.GetCategories()) != 2 {
		t.Fatalf("%v, %v", resp, err)
	}
	food, taxi := resp.GetCategories()[0], resp.GetCategories()[1]
	if !food.GetHasBudget() || food.GetBudgetLimit() != 100 || food.GetBudgetUsedPercent() != 25 || food.GetExpenses() != 25 {
		t.Fatalf("food: %v", food)
	}
	if taxi.GetHasBudget() || taxi.GetBudgetUsedPercent() != 0 {
		t.Fatalf("taxi: %v", taxi)
	}
}
