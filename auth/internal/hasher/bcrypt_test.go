package hasher

import (
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestBcryptRoundTrip(t *testing.T) {
	h := Bcrypt{Cost: bcrypt.MinCost}
	hash, err := h.Hash("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(hash, "correct horse") {
		t.Fatal("hash contains the password")
	}
	if err := h.Compare(hash, "correct horse"); err != nil {
		t.Fatal(err)
	}
	if err := h.Compare(hash, "wrong"); err == nil {
		t.Fatal("wrong password accepted")
	}
	again, _ := h.Hash("correct horse")
	if again == hash {
		t.Fatal("hashes must be salted")
	}
}
