// Package app is the composition root of Auth: configuration from the environment,
// the database connection and the service wiring. Migrations are applied separately with goose.
package app

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/url"
	"os"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/DITLEKS/GO_Project/auth/internal/hasher"
	"github.com/DITLEKS/GO_Project/auth/internal/repository/pg"
	"github.com/DITLEKS/GO_Project/auth/internal/service"
	"github.com/DITLEKS/GO_Project/auth/internal/token"
)

const DefaultTokenTTL = 24 * time.Hour

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// DatabaseDSN prefers DATABASE_URL, then assembles an escaped URL from DB_* variables.
func DatabaseDSN() string {
	if v := os.Getenv("DATABASE_URL"); v != "" {
		return v
	}
	u := url.URL{
		Scheme:   "postgres",
		Host:     net.JoinHostPort(envOr("DB_HOST", "localhost"), envOr("DB_PORT", "5432")),
		User:     url.UserPassword(envOr("DB_USER", "postgres"), envOr("DB_PASS", "postgres")),
		Path:     "/" + envOr("DB_NAME", "cashapp"),
		RawQuery: "sslmode=disable",
	}
	return u.String()
}

// TokenTTL reads JWT_TTL (a Go duration such as 24h).
func TokenTTL() (time.Duration, error) {
	raw := os.Getenv("JWT_TTL")
	if raw == "" {
		return DefaultTokenTTL, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("JWT_TTL=%q is not a positive duration (example: 24h)", raw)
	}
	return d, nil
}

// Build returns the service, a database ping for the health check and a close function.
func Build(ctx context.Context) (*service.Service, func(context.Context) error, func() error, error) {
	ttl, err := TokenTTL()
	if err != nil {
		return nil, nil, nil, err
	}
	issuer, err := token.NewIssuer(os.Getenv("JWT_SECRET"), ttl)
	if err != nil {
		return nil, nil, nil, err
	}
	db, err := sql.Open("pgx", DatabaseDSN())
	if err != nil {
		return nil, nil, nil, fmt.Errorf("open PostgreSQL: %w", err)
	}
	pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := db.PingContext(pctx); err != nil {
		_ = db.Close()
		return nil, nil, nil, fmt.Errorf("connect PostgreSQL: %w", err)
	}
	svc, err := service.New(pg.NewUserRepository(db), hasher.NewBcrypt(), issuer)
	if err != nil {
		_ = db.Close()
		return nil, nil, nil, err
	}
	return svc, db.PingContext, db.Close, nil
}
