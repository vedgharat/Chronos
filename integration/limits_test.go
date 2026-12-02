package integration

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"chronos/internal/domain"
	"chronos/internal/jobs"
	"chronos/internal/persistence"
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

func TestBulkPublicationPreservesEarlierCollisionKnowledge(t *testing.T) {
	db := testDatabase(t)
	ws := "bulk-collision"
	workspace(t, db, ws)
	first := newSynthetic(2, 1)[1]
	queuedArtifact(t, db, ws, "first", []byte("first capture"))
	require(t, db.CommitImport(t.Context(), ws, "first", iterator([]persistence.IntakeRow{first})))
	earlierRevision := int64(1)

	divergent := first
	divergent.Record.Fingerprint = "distinct-second-source-version"
	divergent.Record.Configuration = []byte(`{"state":"available","value":42}`)
	divergent.Locator = "/configurationItems/conflict"
	rows := []persistence.IntakeRow{divergent}
	for i := range 10000 {
		record := first.Record
		record.Source = "cloudtrail"
		record.SourceID = fmt.Sprintf("synthetic-audit-%d", i)
		record.Kind = domain.Audit
		record.Configuration = nil
		rows = append(rows, persistence.IntakeRow{Record: record, Disposition: "accepted", Locator: fmt.Sprintf("/Records/%d", i)})
	}

	queuedArtifact(t, db, ws, "bulk", []byte("synthetic normalized batch"))
	require(t, db.CommitImport(t.Context(), ws, "bulk", iterator(rows)))
	a, err := db.Artifact(t.Context(), ws, "bulk")
	require(t, err)
	if a.Summary == nil || a.Summary.Conflicting != 1 || a.Summary.Accepted != 10000 {
		t.Fatalf("unexpected bulk conflict summary %+v", a.Summary)
	}
	at := first.Record.ObservedAt
	earlier := selected(t, db, ws, domain.Selection{At: at, Revision: &earlierRevision}, nil)
	later := selected(t, db, ws, domain.Selection{At: at}, nil)
	if len(earlier.Resources) != 1 || earlier.Resources[0].Provenance != "observed" ||
		len(later.Resources) != 1 || later.Resources[0].Provenance != "conflicting" {
		t.Fatal("bulk source collision did not preserve the earlier view")
	}
}
