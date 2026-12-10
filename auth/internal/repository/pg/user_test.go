package pg

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/DITLEKS/GO_Project/auth/internal/domain"
)

// Integration test: needs TEST_DATABASE_URL with the Auth migrations applied.
func TestUserRepository(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL (Auth migrations applied) to run")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	email := fmt.Sprintf("repo-test-%d@example.com", time.Now().UnixNano())
	t.Cleanup(func() { _, _ = db.Exec("DELETE FROM users WHERE email=$1", email) })

	repo := NewUserRepository(db)
	created, err := repo.Create(ctx, email, "hash")
	if err != nil || created.ID == 0 {
		t.Fatalf("create: %+v, %v", created, err)
	}
	if _, err := repo.Create(ctx, email, "other"); !errors.Is(err, domain.ErrEmailTaken) {
		t.Fatalf("duplicate: %v, want ErrEmailTaken", err)
	}
	got, err := repo.GetByEmail(ctx, email)
	if err != nil || got.ID != created.ID || got.PasswordHash != "hash" {
		t.Fatalf("get: %+v, %v", got, err)
	}
	if _, err := repo.GetByEmail(ctx, "missing-"+email); !errors.Is(err, domain.ErrUserNotFound) {
		t.Fatalf("missing: %v, want ErrUserNotFound", err)
	}
}
