package auth

import (
	"bytes"
	"testing"
)

func TestPasswordHashAndVerification(t *testing.T) {
	password := "a longer synthetic passphrase"
	a, err := hashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	b, err := hashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(a, b) || !matches(a, password) || matches(a, "a different passphrase") || matches(a[:2], password) {
		t.Fatal("password hashing or verification invariant failed")
	}
}
