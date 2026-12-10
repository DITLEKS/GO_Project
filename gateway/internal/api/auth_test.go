package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

func request(h http.Handler, method, path, body, authHeader string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestProtectedEndpointsRequireValidToken(t *testing.T) {
	h, _ := newRouter(t)
	valid := tokenFor(testUserID)
	hour := time.Now().Add(time.Hour)
	tests := []struct {
		name   string
		header string
		want   int
	}{
		{"valid token", "Bearer " + valid, http.StatusOK},
		{"scheme is case-insensitive", "bearer " + valid, http.StatusOK},
		{"no header", "", http.StatusUnauthorized},
		{"wrong scheme", "Basic " + valid, http.StatusUnauthorized},
		{"token without scheme", valid, http.StatusUnauthorized},
		{"empty bearer", "Bearer ", http.StatusUnauthorized},
		{"garbage", "Bearer not.a.jwt", http.StatusUnauthorized},
		{"signed with another secret", "Bearer " + signToken("another-secret-another-secret-1234", "7", TokenIssuer, hour, jwt.SigningMethodHS256), http.StatusUnauthorized},
		{"expired", "Bearer " + signToken(testSecret, "7", TokenIssuer, time.Now().Add(-time.Hour), jwt.SigningMethodHS256), http.StatusUnauthorized},
		{"alg none", "Bearer " + signToken(testSecret, "7", TokenIssuer, hour, jwt.SigningMethodNone), http.StatusUnauthorized},
		{"HS512 is not accepted", "Bearer " + signToken(testSecret, "7", TokenIssuer, hour, jwt.SigningMethodHS512), http.StatusUnauthorized},
		{"wrong issuer", "Bearer " + signToken(testSecret, "7", "someone-else", hour, jwt.SigningMethodHS256), http.StatusUnauthorized},
		{"subject is not a number", "Bearer " + signToken(testSecret, "admin", TokenIssuer, hour, jwt.SigningMethodHS256), http.StatusUnauthorized},
		{"subject is zero", "Bearer " + signToken(testSecret, "0", TokenIssuer, hour, jwt.SigningMethodHS256), http.StatusUnauthorized},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := request(h, "GET", "/api/budgets", "", tc.header)
			if rec.Code != tc.want {
				t.Fatalf("status %d, want %d; body %s", rec.Code, tc.want, rec.Body)
			}
			if tc.want == http.StatusUnauthorized {
				requireJSON(t, rec, 401)
				if rec.Header().Get("WWW-Authenticate") == "" {
					t.Fatal("WWW-Authenticate header is missing")
				}
				if !strings.Contains(rec.Body.String(), `"error"`) {
					t.Fatalf("body %s is not the common error format", rec.Body)
				}
			}
		})
	}
}

func TestEveryApplicationEndpointIsProtected(t *testing.T) {
	h, _ := newRouter(t)
	for _, ep := range []struct{ method, path string }{
		{"GET", "/api/budgets"}, {"POST", "/api/budgets"},
		{"GET", "/api/transactions"}, {"POST", "/api/transactions"},
		{"POST", "/api/transactions/bulk"}, {"POST", "/api/transactions/import"},
		{"GET", "/api/transactions/export.csv"}, {"GET", "/api/reports/summary?from=2026-01-01&to=2026-01-31"},
		{"GET", "/api/unknown"},
	} {
		if rec := request(h, ep.method, ep.path, "{}", ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without token: status %d, want 401", ep.method, ep.path, rec.Code)
		}
	}
}

func TestPublicEndpointsNeedNoToken(t *testing.T) {
	h, _ := newRouter(t)
	for _, path := range []string{"/ping", "/ready", "/docs", "/openapi.yaml"} {
		if rec := request(h, "GET", path, "", ""); rec.Code != http.StatusOK {
			t.Errorf("GET %s: status %d, want 200", path, rec.Code)
		}
	}
	if rec := request(h, "POST", "/api/auth/login", `{"email":"x@example.com","password":"password1"}`, ""); rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") != "" {
		// 401 here comes from wrong credentials, not from the JWT middleware.
		t.Errorf("login: status %d, header %q", rec.Code, rec.Header().Get("WWW-Authenticate"))
	}
}

func TestWithoutVerifierEverythingProtectedIsRejected(t *testing.T) {
	h := NewRouter(newFakeLedger()) // no WithAuth: fail closed
	rec := request(h, "GET", "/api/budgets", "", "Bearer "+tokenFor(testUserID))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", rec.Code)
	}
	if rec := request(h, "POST", "/api/auth/login", `{"email":"a@example.com","password":"password1"}`, ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("login without Auth: status %d, want 503", rec.Code)
	}
}

func TestUserIDFromTokenReachesLedger(t *testing.T) {
	f := newFakeLedger()
	h := newTestRouter(f)
	if rec := request(h, "GET", "/api/transactions", "", "Bearer "+tokenFor(42)); rec.Code != 200 {
		t.Fatalf("status %d", rec.Code)
	}
	if f.lastUser != 42 {
		t.Fatalf("Ledger got user %d, want 42", f.lastUser)
	}
}

func TestUserMetadataInterceptor(t *testing.T) {
	var got metadata.MD
	invoker := func(ctx context.Context, _ string, _, _ any, _ *grpc.ClientConn, _ ...grpc.CallOption) error {
		got, _ = metadata.FromOutgoingContext(ctx)
		return nil
	}
	ctx := context.WithValue(context.Background(), userKey{}, int64(42))
	if err := UserMetadataInterceptor(ctx, "/m", nil, nil, nil, invoker); err != nil {
		t.Fatal(err)
	}
	if v := got.Get(userMetadataKey); len(v) != 1 || v[0] != "42" {
		t.Fatalf("metadata %v", got)
	}
	// A caller cannot smuggle its own id: without a verified user nothing is sent.
	got = nil
	_ = UserMetadataInterceptor(context.Background(), "/m", nil, nil, nil, invoker)
	if len(got.Get(userMetadataKey)) != 0 {
		t.Fatalf("metadata %v without user", got)
	}
}

func TestNewVerifierRejectsShortSecret(t *testing.T) {
	for _, secret := range []string{"", "short", strings.Repeat("a", MinSecretLen-1)} {
		if _, err := NewVerifier(secret); err == nil {
			t.Errorf("secret of length %d accepted", len(secret))
		}
	}
	if _, err := NewVerifier(strings.Repeat("a", MinSecretLen)); err != nil {
		t.Fatal(err)
	}
}

func TestRegisterAndLogin(t *testing.T) {
	h, _ := newRouter(t)
	body := `{"email":"alice@example.com","password":"password1"}`
	tests := []struct {
		name, method, path, body string
		want                     int
	}{
		{"register", "POST", "/api/auth/register", body, 201},
		{"register again", "POST", "/api/auth/register", body, 409},
		{"register without email", "POST", "/api/auth/register", `{"email":"","password":"password1"}`, 400},
		{"register with broken json", "POST", "/api/auth/register", `{`, 400},
		{"register with unknown field", "POST", "/api/auth/register", `{"email":"a@b.cc","password":"password1","admin":true}`, 400},
		{"login", "POST", "/api/auth/login", body, 200},
		{"login with wrong password", "POST", "/api/auth/login", `{"email":"alice@example.com","password":"nope-nope"}`, 401},
		{"login with GET", "GET", "/api/auth/login", "", 405},
		{"unknown auth path", "POST", "/api/auth/logout", "{}", 404},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := request(h, tc.method, tc.path, tc.body, "")
			requireJSON(t, rec, tc.want)
			if tc.want == 200 || tc.want == 201 {
				tok := decodeBody[TokenResponse](t, rec)
				if tok.AccessToken == "" || tok.TokenType != "Bearer" || tok.UserID != 7 || tok.ExpiresIn <= 0 || tok.Email != "alice@example.com" {
					t.Fatalf("unexpected token response: %+v", tok)
				}
			}
		})
	}
}

func TestTokenFromLoginOpensProtectedAPI(t *testing.T) {
	h, _ := newRouter(t)
	request(h, "POST", "/api/auth/register", `{"email":"bob@example.com","password":"password1"}`, "")
	rec := request(h, "POST", "/api/auth/login", `{"email":"bob@example.com","password":"password1"}`, "")
	tok := decodeBody[TokenResponse](t, rec)
	if rec := request(h, "GET", "/api/budgets", "", "Bearer "+tok.AccessToken); rec.Code != 200 {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestOpenAPIAndDocs(t *testing.T) {
	h, _ := newRouter(t)
	spec := request(h, "GET", "/openapi.yaml", "", "")
	if spec.Code != 200 || !strings.HasPrefix(spec.Body.String(), "openapi: 3.") || !strings.Contains(spec.Body.String(), "/api/reports/summary") {
		t.Fatalf("spec: %d %.60s", spec.Code, spec.Body)
	}
	docs := request(h, "GET", "/docs", "", "")
	if docs.Code != 200 || !strings.Contains(docs.Header().Get("Content-Type"), "text/html") || !strings.Contains(docs.Body.String(), "/openapi.yaml") {
		t.Fatalf("docs: %d %s", docs.Code, docs.Header().Get("Content-Type"))
	}
	if rec := request(h, "POST", "/docs", "", ""); rec.Code != 405 {
		t.Fatalf("POST /docs: %d", rec.Code)
	}
}
