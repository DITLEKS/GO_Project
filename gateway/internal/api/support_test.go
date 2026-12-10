package api

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	authv1 "github.com/DITLEKS/GO_Project/gateway/auth/v1"
	ledgerv1 "github.com/DITLEKS/GO_Project/gateway/ledger/v1"
)

const (
	testSecret = "0123456789abcdef0123456789abcdef"
	testUserID = int64(7)
)

func testVerifier() *Verifier {
	v, err := NewVerifier(testSecret)
	if err != nil {
		panic(err)
	}
	return v
}

// tokenFor signs a valid token for the user with the test secret.
func tokenFor(userID int64) string {
	return signToken(testSecret, strconv.FormatInt(userID, 10), TokenIssuer, time.Now().Add(time.Hour), jwt.SigningMethodHS256)
}

func signToken(secret, subject, issuer string, exp time.Time, method jwt.SigningMethod) string {
	claims := jwt.RegisteredClaims{Subject: subject, Issuer: issuer, IssuedAt: jwt.NewNumericDate(time.Now()), ExpiresAt: jwt.NewNumericDate(exp)}
	var key any = []byte(secret)
	if method == jwt.SigningMethodNone {
		key = jwt.UnsafeAllowNoneSignatureType
	}
	signed, err := jwt.NewWithClaims(method, claims).SignedString(key)
	if err != nil {
		panic(err)
	}
	return signed
}

// fakeAuth is an in-memory AuthServiceClient with the status codes of the real Auth service.
type fakeAuth struct {
	mu    sync.Mutex
	users map[string]string // email -> password
	last  *authv1.Credentials
}

var _ authv1.AuthServiceClient = (*fakeAuth)(nil)

func newFakeAuth() *fakeAuth { return &fakeAuth{users: map[string]string{}} }

func (f *fakeAuth) resp(email string) *authv1.AuthResponse {
	return &authv1.AuthResponse{UserId: 7, Email: email, AccessToken: tokenFor(7), ExpiresAt: time.Now().Add(time.Hour).Unix()}
}

func (f *fakeAuth) Register(_ context.Context, in *authv1.Credentials, _ ...grpc.CallOption) (*authv1.AuthResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.last = in
	if in.GetEmail() == "" {
		return nil, status.Error(codes.InvalidArgument, "email is not valid")
	}
	if _, ok := f.users[in.GetEmail()]; ok {
		return nil, status.Error(codes.AlreadyExists, "email is already registered")
	}
	f.users[in.GetEmail()] = in.GetPassword()
	return f.resp(in.GetEmail()), nil
}

func (f *fakeAuth) Login(_ context.Context, in *authv1.Credentials, _ ...grpc.CallOption) (*authv1.AuthResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.last = in
	if pw, ok := f.users[in.GetEmail()]; !ok || pw != in.GetPassword() {
		return nil, status.Error(codes.Unauthenticated, "invalid email or password")
	}
	return f.resp(in.GetEmail()), nil
}

// newTestRouter is NewRouter with authentication wired to the fake Auth and the test secret.
// Options passed by the test are applied after it and may override it.
func newTestRouter(client ledgerv1.LedgerServiceClient, opts ...Option) http.Handler {
	return NewRouter(client, append([]Option{WithAuth(newFakeAuth(), testVerifier())}, opts...)...)
}

func newTestRouterWithTimeout(client ledgerv1.LedgerServiceClient, d time.Duration, opts ...Option) http.Handler {
	return NewRouterWithTimeout(client, d, append([]Option{WithAuth(newFakeAuth(), testVerifier())}, opts...)...)
}
