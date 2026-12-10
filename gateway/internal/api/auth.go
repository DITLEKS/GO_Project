package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	authv1 "github.com/DITLEKS/GO_Project/gateway/auth/v1"
)

const (
	// TokenIssuer must match the issuer written by the Auth service.
	TokenIssuer = "cashapp-auth"
	// MinSecretLen is the shortest accepted JWT_SECRET.
	MinSecretLen = 32
	// userMetadataKey carries the authenticated user id to Ledger (see ledger/internal/grpcserver).
	userMetadataKey = "x-user-id"
)

type userKey struct{}

// UserID returns the authenticated user id placed in the context by Authenticate.
func UserID(ctx context.Context) (int64, bool) {
	id, ok := ctx.Value(userKey{}).(int64)
	return id, ok && id > 0
}

// Verifier validates access tokens locally with the shared HS256 secret.
type Verifier struct {
	secret []byte
	now    func() time.Time
}

// NewVerifier rejects short secrets so a weak JWT_SECRET cannot go unnoticed.
func NewVerifier(secret string) (*Verifier, error) {
	if len(secret) < MinSecretLen {
		return nil, fmt.Errorf("JWT_SECRET must be at least %d characters (try: openssl rand -hex 32)", MinSecretLen)
	}
	return &Verifier{secret: []byte(secret), now: time.Now}, nil
}

var errInvalidToken = errors.New("invalid token")

// Verify checks signature (HS256 only), issuer and expiry, and returns the user id from "sub".
func (v *Verifier) Verify(raw string) (int64, error) {
	claims := &jwt.RegisteredClaims{}
	_, err := jwt.ParseWithClaims(raw, claims,
		func(*jwt.Token) (any, error) { return v.secret, nil },
		jwt.WithValidMethods([]string{"HS256"}),
		jwt.WithIssuer(TokenIssuer),
		jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(v.now),
		jwt.WithLeeway(5*time.Second),
	)
	if err != nil {
		return 0, errInvalidToken
	}
	id, err := strconv.ParseInt(claims.Subject, 10, 64)
	if err != nil || id <= 0 {
		return 0, errInvalidToken
	}
	return id, nil
}

// Authenticate requires "Authorization: Bearer <jwt>". Without a configured verifier
// every request is rejected (fail closed). The user id is stored in the request context.
func Authenticate(v *Verifier) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if v == nil {
				unauthorized(w, "authentication is not configured")
				return
			}
			scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
			if !ok || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(token) == "" {
				unauthorized(w, "missing bearer token")
				return
			}
			id, err := v.Verify(strings.TrimSpace(token))
			if err != nil {
				unauthorized(w, "invalid or expired token")
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, id)))
		})
	}
}

func unauthorized(w http.ResponseWriter, msg string) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="cashapp"`)
	writeError(w, http.StatusUnauthorized, msg)
}

// UserMetadataInterceptor forwards the authenticated user id to Ledger as gRPC metadata.
// Ledger refuses calls without it, so a missing user can never read shared data.
func UserMetadataInterceptor(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
	if id, ok := UserID(ctx); ok {
		ctx = metadata.AppendToOutgoingContext(ctx, userMetadataKey, strconv.FormatInt(id, 10))
	}
	return invoker(ctx, method, req, reply, cc, opts...)
}

// Register: POST /api/auth/register  {"email","password"} -> 201 with a token.
func (h *Handler) Register(w http.ResponseWriter, r *http.Request) {
	h.authCall(w, r, http.StatusCreated, "Register", func(ctx context.Context, c *authv1.Credentials) (*authv1.AuthResponse, error) {
		return h.auth.Register(ctx, c)
	})
}

// Login: POST /api/auth/login  {"email","password"} -> 200 with a token.
func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	h.authCall(w, r, http.StatusOK, "Login", func(ctx context.Context, c *authv1.Credentials) (*authv1.AuthResponse, error) {
		return h.auth.Login(ctx, c)
	})
}

func (h *Handler) authCall(w http.ResponseWriter, r *http.Request, okStatus int, op string,
	call func(context.Context, *authv1.Credentials) (*authv1.AuthResponse, error)) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	if h.auth == nil {
		writeError(w, http.StatusServiceUnavailable, "authentication is not configured")
		return
	}
	var req CredentialsRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный JSON: "+err.Error())
		return
	}
	resp, err := call(r.Context(), &authv1.Credentials{Email: req.Email, Password: req.Password})
	if err != nil {
		writeAuthError(w, r, op, err)
		return
	}
	writeJSON(w, okStatus, NewTokenResponse(resp, time.Now()))
}

// writeAuthError maps Auth gRPC errors: InvalidArgument -> 400, AlreadyExists -> 409,
// Unauthenticated -> 401, timeouts -> 504, everything else -> 500 (no internals in the body).
func writeAuthError(w http.ResponseWriter, r *http.Request, op string, err error) {
	st, _ := status.FromError(err)
	switch {
	case st.Code() == codes.InvalidArgument:
		writeError(w, http.StatusBadRequest, st.Message())
	case st.Code() == codes.AlreadyExists:
		writeError(w, http.StatusConflict, st.Message())
	case st.Code() == codes.Unauthenticated:
		writeError(w, http.StatusUnauthorized, st.Message())
	default:
		writeServiceError(w, r, op, err)
	}
}
