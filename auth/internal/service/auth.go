// Package service contains the Auth use cases: register and login.
package service

import (
	"context"
	"errors"
	"time"

	"github.com/DITLEKS/GO_Project/auth/internal/domain"
)

// PasswordHasher hashes passwords; Compare returns an error if the password does not match.
type PasswordHasher interface {
	Hash(password string) (string, error)
	Compare(hash, password string) error
}

// TokenIssuer creates a signed access token for a user.
type TokenIssuer interface {
	Issue(userID int64) (token string, expiresAt time.Time, err error)
}

// Session is what a client receives after a successful register or login.
type Session struct {
	UserID      int64
	Email       string
	AccessToken string
	ExpiresAt   time.Time
}

type Service struct {
	users  domain.UserRepository
	hasher PasswordHasher
	tokens TokenIssuer
	// dummyHash is compared when the email is unknown, so that a missing user and a wrong
	// password take about the same time (no user enumeration through timing).
	dummyHash string
}

func New(users domain.UserRepository, hasher PasswordHasher, tokens TokenIssuer) (*Service, error) {
	dummy, err := hasher.Hash("not-a-real-password")
	if err != nil {
		return nil, err
	}
	return &Service{users: users, hasher: hasher, tokens: tokens, dummyHash: dummy}, nil
}

func (s *Service) Register(ctx context.Context, email, password string) (Session, error) {
	email, err := domain.NormalizeEmail(email)
	if err != nil {
		return Session{}, err
	}
	if err := domain.ValidatePassword(password); err != nil {
		return Session{}, err
	}
	hash, err := s.hasher.Hash(password)
	if err != nil {
		return Session{}, err
	}
	user, err := s.users.Create(ctx, email, hash)
	if err != nil {
		return Session{}, err
	}
	return s.session(user)
}

func (s *Service) Login(ctx context.Context, email, password string) (Session, error) {
	email, err := domain.NormalizeEmail(email)
	if err != nil {
		return Session{}, err
	}
	if password == "" || len(password) > domain.MaxPasswordLen {
		return Session{}, domain.ErrInvalidCredentials
	}
	user, err := s.users.GetByEmail(ctx, email)
	switch {
	case errors.Is(err, domain.ErrUserNotFound):
		_ = s.hasher.Compare(s.dummyHash, password)
		return Session{}, domain.ErrInvalidCredentials
	case err != nil:
		return Session{}, err
	}
	if err := s.hasher.Compare(user.PasswordHash, password); err != nil {
		return Session{}, domain.ErrInvalidCredentials
	}
	return s.session(user)
}

func (s *Service) session(u domain.User) (Session, error) {
	token, exp, err := s.tokens.Issue(u.ID)
	if err != nil {
		return Session{}, err
	}
	return Session{UserID: u.ID, Email: u.Email, AccessToken: token, ExpiresAt: exp}, nil
}
