package integration

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"path/filepath"
	"testing"
	"time"

	"chronos/internal/domain"
	"chronos/internal/jobs"
	"chronos/internal/storage"

	"github.com/riverqueue/river/rivertype"
)

func TestRiverImportSurvivesWorkerInterruption(t *testing.T) {
	store := testDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const ws = "jobs"
	workspace(t, store, ws)
	root := t.TempDir()
	vault, err := storage.Open(filepath.Join(root, "evidence"))
	require(t, err)
	t.Cleanup(func() { _ = vault.Close() })
	exports, err := storage.Open(filepath.Join(root, "exports"))
	require(t, err)
	t.Cleanup(func() { _ = exports.Close() })
	_, private, err := ed25519.GenerateKey(rand.Reader)
	require(t, err)
	producer, err := jobs.New(store, vault, exports, private, root, false)
	require(t, err)

	raw := fixture(t, "01-base-config")
	artifact, err := producer.Submit(ctx, ws, "integration", "synthetic-config.json", bytes.NewReader(raw))
	require(t, err)
	if artifact.Status != "queued" || artifact.JobID == nil {
		t.Fatalf("transactional queue association missing: %+v", artifact)
	}
	job, err := producer.Client.JobGet(ctx, *artifact.JobID)
	require(t, err)
	if job.Kind != "chronos_import" || job.State != rivertype.JobStateAvailable {
		t.Fatalf("import job not durable before a worker starts: %+v", job)
	}

	// Hold publication at its workspace lock so the first worker can be
	// interrupted while actively processing, before any new revision is visible.
	lock, err := store.Pool.Begin(ctx)
	require(t, err)
	defer func() { _ = lock.Rollback(context.Background()) }()
	_, err = store.Q.WithTx(lock).LockWorkspaceRevision(ctx, ws)
	require(t, err)
	worker, err := jobs.New(store, vault, exports, private, root, true)
	require(t, err)
	require(t, worker.Client.Start(ctx))
	require(t, waitUntil(ctx, func() (bool, error) { return waiter(ctx, store) }))
	require(t, worker.Client.StopAndCancel(ctx))
	require(t, lock.Rollback(ctx))
	if partial := selected(t, store, ws, domain.Selection{At: at(9, 0)}, nil); partial.Revision != 0 || len(partial.Resources) != 0 {
		t.Fatalf("interrupted worker exposed partial projection: %+v", partial)
	}
	staged, err := store.Artifact(ctx, ws, artifact.ID)
	require(t, err)
	if staged.Status != "queued" {
		t.Fatalf("interrupt consumed the retryable artifact: %+v", staged)
	}

	// Use River's documented JobRetry to skip waiting for its later
	// backoff deadline, then create an independent consumer.
	_, err = producer.Client.JobRetry(ctx, *artifact.JobID)
	require(t, err)
	replacement, err := jobs.New(store, vault, exports, private, root, true)
	require(t, err)
	require(t, replacement.Client.Start(ctx))
	defer func() { _ = replacement.Client.Stop(ctx) }()
	require(t, waitUntil(ctx, func() (bool, error) {
		job, err := replacement.Client.JobGet(ctx, *artifact.JobID)
		return err == nil && job.State == rivertype.JobStateCompleted, err
	}))
	completed, err := store.Artifact(ctx, ws, artifact.ID)
	require(t, err)
	if completed.Revision == nil || *completed.Revision != 1 || completed.Status != "completed" ||
		completed.Integrity != "verified" || completed.Summary == nil || completed.Summary.Projection != "current" {
		t.Fatalf("replacement worker did not publish exactly one coherent revision: %+v", completed)
	}
	file, err := vault.Open(completed.Hash)
	require(t, err)
	defer file.Close()
	preserved, err := io.ReadAll(file)
	require(t, err)
	if !bytes.Equal(preserved, raw) {
		t.Fatal("vault did not preserve source bytes through worker interruption")
	}
}
