package integration

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"chronos/internal/jobs"
	"chronos/internal/storage"
)

func TestUploadQuotaPreventsUnreferencedVaultWrite(t *testing.T) {
	db := testDatabase(t)
	ws := "quota-test"
	workspace(t, db, ws)
	dir := t.TempDir()
	path := filepath.Join(dir, "vault")
	vault, err := storage.Open(path)
	require(t, err)
	defer vault.Close()
	queue, err := jobs.New(db, vault, nil, nil, dir, false)
	require(t, err)
	queue.SetWorkspaceQuota(4)
	first, err := queue.Submit(t.Context(), ws, "operator", "four-bytes.json", strings.NewReader("1234"))
	require(t, err)
	if first.Size != 4 {
		t.Fatalf("expected upload size 4, got %d", first.Size)
	}
	_, err = queue.Submit(t.Context(), ws, "operator", "over-budget.json", strings.NewReader("x"))
	if !errors.Is(err, jobs.ErrCapacity) {
		t.Fatalf("expected capacity rejection, got %v", err)
	}
	files, err := os.ReadDir(path)
	require(t, err)
	if len(files) != 1 || files[0].Name() != first.Hash {
		t.Fatal("over-quota submission left an unreferenced object")
	}
}
