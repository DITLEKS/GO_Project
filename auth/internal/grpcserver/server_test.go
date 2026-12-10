package grpcserver

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	authv1 "github.com/DITLEKS/GO_Project/auth/auth/v1"
	"github.com/DITLEKS/GO_Project/auth/internal/domain"
	"github.com/DITLEKS/GO_Project/auth/internal/service"
)

type stub struct {
	err  error
	got  [2]string
	sess service.Session
}

func (s *stub) Register(_ context.Context, e, p string) (service.Session, error) {
	s.got = [2]string{e, p}
	return s.sess, s.err
}
func (s *stub) Login(ctx context.Context, e, p string) (service.Session, error) {
	return s.Register(ctx, e, p)
}

func start(t *testing.T, svc Authenticator) authv1.AuthServiceClient {
	t.Helper()
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer()
	authv1.RegisterAuthServiceServer(srv, New(svc))
	go func() { _ = srv.Serve(lis) }()
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(); srv.Stop() })
	return authv1.NewAuthServiceClient(conn)
}

func TestErrorsMapToGRPCCodes(t *testing.T) {
	tests := []struct {
		name string
		err  error
		code codes.Code
	}{
		{"validation", &domain.ValidationError{Msg: "email is not valid"}, codes.InvalidArgument},
		{"taken", fmt.Errorf("wrap: %w", domain.ErrEmailTaken), codes.AlreadyExists},
		{"credentials", domain.ErrInvalidCredentials, codes.Unauthenticated},
		{"deadline", context.DeadlineExceeded, codes.DeadlineExceeded},
		{"internal", errors.New("pq: password=secret host=db"), codes.Internal},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := start(t, &stub{err: tc.err})
			for name, call := range map[string]func() error{
				"Register": func() error { _, err := c.Register(context.Background(), &authv1.Credentials{}); return err },
				"Login":    func() error { _, err := c.Login(context.Background(), &authv1.Credentials{}); return err },
			} {
				err := call()
				if status.Code(err) != tc.code {
					t.Errorf("%s: code %s, want %s", name, status.Code(err), tc.code)
				}
				if tc.code == codes.Internal && status.Convert(err).Message() != "internal error" {
					t.Errorf("%s leaks details: %q", name, status.Convert(err).Message())
				}
			}
		})
	}
}

func TestRegisterReturnsSession(t *testing.T) {
	exp := time.Unix(2000000000, 0)
	s := &stub{sess: service.Session{UserID: 5, Email: "a@example.com", AccessToken: "tok", ExpiresAt: exp}}
	resp, err := start(t, s).Register(context.Background(), &authv1.Credentials{Email: "a@example.com", Password: "password1"})
	if err != nil {
		t.Fatal(err)
	}
	if resp.GetUserId() != 5 || resp.GetAccessToken() != "tok" || resp.GetExpiresAt() != exp.Unix() || resp.GetEmail() != "a@example.com" {
		t.Fatalf("unexpected response: %v", resp)
	}
	if s.got != [2]string{"a@example.com", "password1"} {
		t.Fatalf("service got %v", s.got)
	}
}
