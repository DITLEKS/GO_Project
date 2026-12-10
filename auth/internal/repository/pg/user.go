// Package pg stores users in PostgreSQL.
package pg

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/DITLEKS/GO_Project/auth/internal/domain"
)

type UserRepository struct{ db *sql.DB }

var _ domain.UserRepository = (*UserRepository)(nil)

func NewUserRepository(db *sql.DB) *UserRepository { return &UserRepository{db: db} }

const uniqueViolation = "23505"

func (r *UserRepository) Create(ctx context.Context, email, hash string) (domain.User, error) {
	u := domain.User{Email: email, PasswordHash: hash}
	err := r.db.QueryRowContext(ctx,
		"INSERT INTO users(email, password_hash) VALUES($1,$2) RETURNING id", email, hash).Scan(&u.ID)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
		return domain.User{}, domain.ErrEmailTaken
	}
	return u, err
}

func (r *UserRepository) GetByEmail(ctx context.Context, email string) (domain.User, error) {
	var u domain.User
	err := r.db.QueryRowContext(ctx,
		"SELECT id, email, password_hash FROM users WHERE email=$1", email).Scan(&u.ID, &u.Email, &u.PasswordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.User{}, domain.ErrUserNotFound
	}
	return u, err
}
