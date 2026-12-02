package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSavedSessionBoundToOrigin(t *testing.T) {
	t.Setenv("CHRONOS_TOKEN", "")
	const origin = "http://127.0.0.1:8080"
	config := configuration{api: origin, sessionFile: filepath.Join(t.TempDir(), "session")}
	r, err := config.remote(false)
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("a", 64)
	if err := r.saveSession(config.sessionFile, token); err != nil {
		t.Fatal(err)
	}
	loggedIn, err := config.remote(true)
	if err != nil || loggedIn.token != token {
		t.Fatalf("logged in at saved origin: %v", err)
	}
	config.api = "https://different.invalid"
	if _, err := config.remote(true); err == nil {
		t.Fatal("accepted a saved session at a different origin")
	}
}
