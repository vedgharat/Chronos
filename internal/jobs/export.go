package jobs

import (
	"chronos/internal/storage"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"time"

	"chronos/internal/integrity"
	"chronos/internal/investigation"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
)

const Version = "0.1.0"

type exportWorker struct {
	river.WorkerDefaults[exportArgs]
	q *Queue
}

func (w *exportWorker) Work(ctx context.Context, job *river.Job[exportArgs]) error {
	start := time.Now()
	err := w.q.export(ctx, job.Args.Workspace, job.Args.ID)
	w.q.observe(job.Kind, start, err)
	if err == nil {
		return nil
	}
	if errors.Is(err, integrity.ErrContent) || errors.Is(err, integrity.ErrLimits) || errors.Is(err, os.ErrNotExist) || errors.Is(err, storage.ErrTooLarge) || job.Attempt >= job.MaxAttempts {
		_, finalizeErr := w.q.DB.Pool.Exec(ctx, `UPDATE exports SET status='failed',error='bundle creation failed; check artifact availability and limits'
			WHERE workspace=$1 AND id=$2 AND status='queued'`, job.Args.Workspace, job.Args.ID)
		if finalizeErr == nil {
			return nil
		}
	}
	return logRetry(ctx, slog.Default(), job.JobRow, err)
}

func (q *Queue) export(ctx context.Context, ws, id string) error {
	e, err := q.DB.Export(ctx, ws, id, true)
	if err != nil {
		return err
	}
	if e.Status != "queued" {
		return nil
	}
	var report investigation.Report
	if err := json.Unmarshal(e.Report, &report); err != nil {
		return err
	}
	material := []integrity.Input{integrity.Bytes("report.json", e.Report), integrity.Bytes("report.md", report.Markdown())}
	for _, artifactID := range report.ArtifactIDs {
		artifact, err := q.DB.Artifact(ctx, ws, artifactID)
		if err != nil {
			return err
		}
		path := "artifacts/" + artifact.ID + ".json"
		if artifact.Encoding == "gzip" {
			path += ".gz"
		}
		material = append(material, integrity.Input{ArtifactID: artifact.ID, Path: path, Kind: integrity.KindArtifact,
			SHA256: artifact.Hash, Size: artifact.Size, Source: artifact.Source,
			OriginalLocator: artifact.Locator, ContentEncoding: artifact.Encoding,
			Open: func() (io.ReadCloser, error) { return q.Vault.Open(artifact.Hash) }})
	}
	file, err := os.CreateTemp(q.dir, "export-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	selection := report.Case.Selection
	selection.Revision = &report.Snapshot.Revision
	selection.KnownAt = nil
	meta := integrity.Metadata{InvestigationID: e.CaseID, ExportedAt: e.RequestedAt.UTC(), ToolVersion: Version,
		Selection: selection, ProjectionRevision: report.Snapshot.Revision}
	if _, err := integrity.WriteTar(ctx, file, meta, material, q.key); err != nil {
		return err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	blob, err := q.Exports.Put(ctx, file, e.ByteLimit)
	if err != nil {
		return err
	}
	_, err = q.DB.Pool.Exec(ctx, `UPDATE exports SET status='completed',sha256=$3,size_bytes=$4
		WHERE workspace=$1 AND id=$2 AND status='queued'`, ws, id, blob.Hash, blob.Size)
	return err
}

type verifyWorker struct {
	river.WorkerDefaults[verifyArgs]
	q *Queue
}

func (w *verifyWorker) Work(ctx context.Context, job *river.Job[verifyArgs]) error {
	ws, id := job.Args.Workspace, job.Args.ID
	a, err := w.q.DB.Artifact(ctx, ws, id)
	if err != nil {
		return logRetry(ctx, slog.Default(), job.JobRow, err)
	}
	status := "verified"
	if err := w.q.Vault.Verify(ctx, a.Hash); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, os.ErrNotExist) {
			status = "unavailable"
		} else {
			status = "failed"
		}
	}
	err = pgx.BeginFunc(ctx, w.q.DB.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE integrity_checks SET status=$4 WHERE workspace=$1 AND artifact_id=$2 AND job_id=$3 AND status='queued'`, ws, id, job.ID, status)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE artifacts SET integrity=$3 WHERE workspace=$1 AND id=$2`, ws, id, status)
		return err
	})
	if err != nil {
		return logRetry(ctx, slog.Default(), job.JobRow, err)
	}
	return nil
}
