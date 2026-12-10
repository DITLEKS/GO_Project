package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DITLEKS/GO_Project/auth/internal/domain"
)

type memUsers struct {
	mu     sync.Mutex
	byMail map[string]domain.User
}

func (m *memUsers) Create(_ context.Context, email, hash string) (domain.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.byMail[email]; ok {
		return domain.User{}, domain.ErrEmailTaken
	}
	u := domain.User{ID: int64(len(m.byMail) + 1), Email: email, PasswordHash: hash}
	m.byMail[email] = u
	return u, nil
}

func (m *memUsers) GetByEmail(_ context.Context, email string) (domain.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if u, ok := m.byMail[email]; ok {
		return u, nil
	}
	return domain.User{}, domain.ErrUserNotFound
}

// plainHasher keeps the tests fast; bcrypt itself is covered by TestBcryptRoundTrip.
type plainHasher struct{ compared int }

func (h *plainHasher) Hash(p string) (string, error) { return "hash:" + p, nil }
func (h *plainHasher) Compare(hash, p string) error {
	h.compared++
	if hash != "hash:"+p {
		return errors.New("mismatch")
	}
	return nil
}

type fixedTokens struct{ err error }

func (f fixedTokens) Issue(id int64) (string, time.Time, error) {
	return "token-for-" + string(rune('0'+id)), time.Unix(2000000000, 0), f.err
}

func newSvc(t *testing.T) (*Service, *plainHasher) {
	t.Helper()
	h := &plainHasher{}
	s, err := New(&memUsers{byMail: map[string]domain.User{}}, h, fixedTokens{})
	if err != nil {
		t.Fatal(err)
	}
	return s, h
}

func TestRegister(t *testing.T) {
	ctx := context.Background()
	s, _ := newSvc(t)
	tests := []struct {
		name, email, password string
		wantErr               error
		wantInvalid           bool
	}{
		{"ok", "Alice@Example.com", "password1", nil, false},
		{"same email in another case is taken", "alice@example.com", "password2", domain.ErrEmailTaken, false},
		{"bad email", "alice", "password1", nil, true},
		{"short password", "bob@example.com", "short", nil, true},
		{"second user", "bob@example.com", "password1", nil, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sess, err := s.Register(ctx, tc.email, tc.password)
			var ve *domain.ValidationError
			switch {
			case tc.wantInvalid:
				if !errors.As(err, &ve) {
					t.Fatalf("err = %v, want ValidationError", err)
				}
			case tc.wantErr != nil:
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
			default:
				if err != nil || sess.UserID == 0 || sess.AccessToken == "" || sess.Email != strings.ToLower(tc.email) {
					t.Fatalf("session %+v, err %v", sess, err)
				}
			}
		})
	}
}

func TestLogin(t *testing.T) {
	ctx := context.Background()
	s, h := newSvc(t)
	if _, err := s.Register(ctx, "alice@example.com", "password1"); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, email, password string
		wantErr               error
	}{
		{"ok", "alice@example.com", "password1", nil},
		{"email is case-insensitive", " ALICE@example.com", "password1", nil},
		{"wrong password", "alice@example.com", "password2", domain.ErrInvalidCredentials},
		{"unknown user looks the same", "nobody@example.com", "password1", domain.ErrInvalidCredentials},
		{"empty password", "alice@example.com", "", domain.ErrInvalidCredentials},
		{"password longer than bcrypt limit", "alice@example.com", strings.Repeat("a", 100), domain.ErrInvalidCredentials},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sess, err := s.Login(ctx, tc.email, tc.password)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr == nil && (sess.UserID != 1 || sess.AccessToken == "") {
				t.Fatalf("session %+v", sess)
			}
			if tc.wantErr != nil && sess.AccessToken != "" {
				t.Fatal("token must not be issued on failure")
			}
		})
	}
	// Unknown user still pays for a hash comparison (timing equalisation).
	before := h.compared
	_, _ = s.Login(ctx, "ghost@example.com", "password1")
	if h.compared != before+1 {
		t.Fatalf("hash comparisons: %d -> %d, want one more", before, h.compared)
	}
	if _, err := s.Login(ctx, "not-an-email", "password1"); err == nil {
		t.Fatal("invalid email must be rejected")
	}
}

func TestTokenFailureIsReported(t *testing.T) {
	boom := errors.New("signing failed")
	s, err := New(&memUsers{byMail: map[string]domain.User{}}, &plainHasher{}, fixedTokens{err: boom})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Register(context.Background(), "a@example.com", "password1"); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}
