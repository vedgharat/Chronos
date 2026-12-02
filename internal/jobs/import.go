package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"time"

	"chronos/internal/ingestion"
	"chronos/internal/persistence"

	"github.com/riverqueue/river"
)

type importWorker struct {
	river.WorkerDefaults[importArgs]
	q *Queue
}

func (w *importWorker) Work(ctx context.Context, job *river.Job[importArgs]) error {
	start := time.Now()
	err := w.q.importEvidence(ctx, job.Args.Workspace, job.Args.ID)
	w.q.observe(job.Kind, start, err)
	if err == nil {
		return nil
	}
	if job.Attempt >= job.MaxAttempts && ctx.Err() == nil {
		if finalizeErr := w.q.DB.FailArtifact(ctx, job.Args.Workspace, job.Args.ID, "local processing failed after retries", persistence.Summary{}); finalizeErr == nil {
			return nil
		}
	}
	return logRetry(ctx, slog.Default(), job.JobRow, err)
}

func (q *Queue) importEvidence(ctx context.Context, ws, id string) error {
	artifact, err := q.DB.Artifact(ctx, ws, id)
	if err != nil {
		return err
	}
	if artifact.Status != "queued" {
		return q.DB.PublishTime(ctx, ws)
	}
	file, err := q.Vault.Open(artifact.Hash)
	if errors.Is(err, os.ErrNotExist) {
		return q.failUnreadable(ctx, artifact, "source artifact is unavailable", "unavailable")
	}
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.Size() != artifact.Size {
		return q.failUnreadable(ctx, artifact, "source artifact failed size verification", "failed")
	}
	staged, err := os.CreateTemp(q.dir, "intake-*")
	if err != nil {
		return err
	}
	defer os.Remove(staged.Name())
	defer staged.Close()

	var summary persistence.Summary
	var stageErr error
	enc := json.NewEncoder(staged)
	hash := sha256.New()
	stream := io.TeeReader(file, hash)
	err = ingestion.Parse(ctx, stream, artifact.Encoding, func(i ingestion.Item) error {
		summary.Encountered++
		if i.Disposition == "rejected" {
			summary.Rejected++
		}
		if i.Disposition == "unsupported" {
			summary.Unsupported++
		}
		stageErr = enc.Encode(persistence.IntakeRow{Record: i.Record, Locator: i.Locator, Disposition: i.Disposition, Reason: i.Reason})
		return stageErr
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if stageErr != nil {
		return stageErr
	}
	if _, drainErr := io.Copy(io.Discard, stream); drainErr != nil {
		return drainErr
	}
	if hex.EncodeToString(hash.Sum(nil)) != artifact.Hash {
		return q.failUnreadable(ctx, artifact, "source artifact failed digest verification", "failed")
	}
	if _, updateErr := q.DB.Pool.Exec(ctx, `UPDATE artifacts SET integrity='verified' WHERE workspace=$1 AND id=$2`, ws, id); updateErr != nil {
		return updateErr
	}
	if err != nil {
		summary.Rejected = summary.Encountered
		summary.Unsupported = 0
		return q.DB.FailArtifact(ctx, ws, id, "invalid, unsupported or oversized evidence document", summary)
	}
	if _, err := staged.Seek(0, io.SeekStart); err != nil {
		return err
	}
	dec := json.NewDecoder(staged)
	err = q.DB.CommitImport(ctx, ws, id, func() (persistence.IntakeRow, error) {
		var entry persistence.IntakeRow
		err := dec.Decode(&entry)
		return entry, err
	})
	if errors.Is(err, persistence.ErrLimit) {
		summary.Rejected = summary.Encountered
		summary.Unsupported = 0
		return q.DB.FailArtifact(ctx, ws, id, "affected history exceeded the projection limit", summary)
	}
	return err
}

func (q *Queue) failUnreadable(ctx context.Context, a persistence.Artifact, message, status string) error {
	if _, err := q.DB.Pool.Exec(ctx, `UPDATE artifacts SET integrity=$3 WHERE workspace=$1 AND id=$2`, a.Workspace, a.ID, status); err != nil {
		return err
	}
	return q.DB.FailArtifact(ctx, a.Workspace, a.ID, message, persistence.Summary{})
}
