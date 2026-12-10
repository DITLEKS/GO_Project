package token

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const secret = "0123456789abcdef0123456789abcdef"

func TestNewIssuerRejectsWeakConfig(t *testing.T) {
	tests := []struct {
		name   string
		secret string
		ttl    time.Duration
	}{
		{"empty secret", "", time.Hour},
		{"short secret", strings.Repeat("a", MinSecretLen-1), time.Hour},
		{"zero ttl", secret, 0},
		{"negative ttl", secret, -time.Hour},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewIssuer(tc.secret, tc.ttl); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestIssueProducesVerifiableToken(t *testing.T) {
	iss, err := NewIssuer(secret, 2*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	fixed := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	iss.now = func() time.Time { return fixed }

	signed, exp, err := iss.Issue(42)
	if err != nil {
		t.Fatal(err)
	}
	if !exp.Equal(fixed.Add(2 * time.Hour)) {
		t.Fatalf("exp = %v", exp)
	}
	claims := &jwt.RegisteredClaims{}
	_, err = jwt.ParseWithClaims(signed, claims, func(*jwt.Token) (any, error) { return []byte(secret), nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithTimeFunc(func() time.Time { return fixed.Add(time.Minute) }))
	if err != nil {
		t.Fatal(err)
	}
	if claims.Subject != strconv.Itoa(42) || claims.Issuer != IssuerName || !claims.ExpiresAt.Time.Equal(exp) {
		t.Fatalf("unexpected claims: %+v", claims)
	}
	// Wrong secret and expired token must not verify.
	if _, err := jwt.Parse(signed, func(*jwt.Token) (any, error) { return []byte("another-secret-another-secret-123"), nil }); err == nil {
		t.Fatal("token verified with a different secret")
	}
	if _, err := jwt.Parse(signed, func(*jwt.Token) (any, error) { return []byte(secret), nil },
		jwt.WithTimeFunc(func() time.Time { return fixed.Add(3 * time.Hour) })); err == nil {
		t.Fatal("expired token verified")
	}
}
