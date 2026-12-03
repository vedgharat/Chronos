package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestEnrollmentTokenUsesStandardOutput(t *testing.T) {
	const probe = "CHRONOS_TEST_ENROLLMENT_COMMAND"
	const token = "synthetic-enrollment-token"
	if os.Getenv(probe) == "1" {
		command := enrollmentTokenCommand()
		command.SetArgs([]string{})
		if err := command.Execute(); err != nil {
			t.Fatal(err)
		}
		os.Exit(0)
	}

	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "enrollment.token"), []byte(token+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestEnrollmentTokenUsesStandardOutput$")
	command.Env = append(os.Environ(), probe+"=1", "CHRONOS_DATA="+directory)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	stdout, err := command.Output()
	if err != nil {
		t.Fatal(err)
	}
	if string(stdout) != token+"\n" || stderr.Len() != 0 {
		t.Fatalf("expected token only on stdout, got %d stdout bytes and %d stderr bytes", len(stdout), stderr.Len())
	}
}
