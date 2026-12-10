// Package domain holds the Auth entities and rules. It imports nothing outside the standard library.
package domain

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
)

const (
	MinPasswordLen = 8
	// MaxPasswordLen is a bcrypt limit: longer input is silently truncated by the algorithm.
	MaxPasswordLen = 72
	maxEmailLen    = 254
)

var (
	ErrEmailTaken         = errors.New("email is already registered")
	ErrInvalidCredentials = errors.New("invalid email or password")
	ErrUserNotFound       = errors.New("user not found")
)

// ValidationError marks input that the client must fix.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

// User is a registered account.
type User struct {
	ID           int64
	Email        string
	PasswordHash string
}

// UserRepository is implemented by the storage layer.
type UserRepository interface {
	// Create stores the user and returns it with the new ID; ErrEmailTaken if the email exists.
	Create(ctx context.Context, email, passwordHash string) (User, error)
	// GetByEmail returns ErrUserNotFound if there is no such user.
	GetByEmail(ctx context.Context, email string) (User, error)
}

// NormalizeEmail trims, lower-cases and validates an address like "user@example.com".
func NormalizeEmail(raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))
	if email == "" || len(email) > maxEmailLen {
		return "", &ValidationError{"email is required and must be at most 254 characters"}
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email || addr.Name != "" || !strings.Contains(email[strings.LastIndex(email, "@"):], ".") {
		return "", &ValidationError{"email is not valid"}
	}
	return email, nil
}

// ValidatePassword checks the length in bytes (bcrypt works on bytes).
func ValidatePassword(password string) error {
	if len(password) < MinPasswordLen || len(password) > MaxPasswordLen {
		return &ValidationError{fmt.Sprintf("password must be %d-%d bytes long", MinPasswordLen, MaxPasswordLen)}
	}
	return nil
}
