package domain

import (
	"errors"
	"strings"
	"testing"
)

func TestNormalizeEmail(t *testing.T) {
	tests := []struct {
		name, in, want string
		wantErr        bool
	}{
		{"plain", "user@example.com", "user@example.com", false},
		{"trimmed and lower-cased", "  User@Example.COM ", "user@example.com", false},
		{"plus tag", "a+b@example.org", "a+b@example.org", false},
		{"empty", "", "", true},
		{"spaces only", "   ", "", true},
		{"no at sign", "user.example.com", "", true},
		{"no domain", "user@", "", true},
		{"no dot in domain", "user@localhost", "", true},
		{"display name", "Bob <bob@example.com>", "", true},
		{"two addresses", "a@example.com, b@example.com", "", true},
		{"too long", strings.Repeat("a", 250) + "@example.com", "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeEmail(tc.in)
			var ve *ValidationError
			if tc.wantErr {
				if !errors.As(err, &ve) {
					t.Fatalf("got %q, %v; want ValidationError", got, err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestValidatePassword(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantErr bool
	}{
		{"min length", strings.Repeat("a", MinPasswordLen), false},
		{"max length", strings.Repeat("a", MaxPasswordLen), false},
		{"too short", strings.Repeat("a", MinPasswordLen-1), true},
		{"too long for bcrypt", strings.Repeat("a", MaxPasswordLen+1), true},
		{"empty", "", true},
		{"unicode counts bytes", strings.Repeat("я", MaxPasswordLen/2+1), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidatePassword(tc.in); (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}
