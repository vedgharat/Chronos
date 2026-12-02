// Package jobs binds at-least-once River jobs to workspace-scoped operations.
package jobs

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"time"

	"chronos/internal/investigation"
	"chronos/internal/persistence"
	"chronos/internal/persistence/queries"
	"chronos/internal/storage"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"
)

const MaxUpload = 32 << 20

var (
	ErrCapacity    = errors.New("workspace job limit reached")
	ErrUnavailable = errors.New("original evidence is unavailable")
)

type importArgs struct{ Workspace, ID string }

func (importArgs) Kind() string { return "chronos_import" }

type exportArgs struct{ Workspace, ID string }

func (exportArgs) Kind() string { return "chronos_export" }

type verifyArgs struct{ Workspace, ID string }

func (verifyArgs) Kind() string { return "chronos_verify" }

type Queue struct {
	DB             *persistence.Store
	Vault          *storage.Vault
	Exports        *storage.Vault
	Client         *river.Client[pgx.Tx]
	key            ed25519.PrivateKey
	dir            string
	workspaceQuota int64
	uploadSlots    chan struct{}
}

func New(db *persistence.Store, vault, exports *storage.Vault, key ed25519.PrivateKey, tempDir string, work bool) (*Queue, error) {
	q := &Queue{DB: db, Vault: vault, Exports: exports, key: key, dir: tempDir, workspaceQuota: DefaultWorkspaceQuota, uploadSlots: make(chan struct{}, 4)}
	config := &river.Config{JobTimeout: 4 * time.Minute, RescueStuckJobsAfter: 5 * time.Minute}
	workers := river.NewWorkers()
	river.AddWorker(workers, &importWorker{q: q})
	river.AddWorker(workers, &exportWorker{q: q})
	river.AddWorker(workers, &verifyWorker{q: q})
	config.Workers = workers
	if work {
		config.Queues = map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 3}}
	}
	client, err := river.NewClient(riverpgxv5.New(db.Pool), config)
	if err != nil {
		return nil, err
	}
	q.Client = client
	return q, nil
}

func ID() string {
	var b [16]byte
	binary.BigEndian.PutUint64(b[:8], uint64(time.Now().UnixMilli()))
	rand.Read(b[6:])
	return hex.EncodeToString(b[:])
}

func (q *Queue) Submit(ctx context.Context, ws, actor, locator string, src io.Reader) (persistence.Artifact, error) {
	select {
	case <-ctx.Done():
		return persistence.Artifact{}, ctx.Err()
	case q.uploadSlots <- struct{}{}:
	default:
		return persistence.Artifact{}, ErrCapacity
	}
	defer func() { <-q.uploadSlots }()
	id := ID()
	allowance, err := q.reserveUpload(ctx, ws, id)
	if err != nil {
		return persistence.Artifact{}, err
	}
	defer q.releaseUpload(ctx, ws, id)
	blob, err := q.Vault.Put(ctx, src, allowance)
	if allowance < MaxUpload && errors.Is(err, storage.ErrTooLarge) {
		return persistence.Artifact{}, ErrCapacity
	}
	if err != nil {
		return persistence.Artifact{}, err
	}
	err = pgx.BeginFunc(ctx, q.DB.Pool, func(tx pgx.Tx) error {
		queriesTx := q.DB.Q.WithTx(tx)
		if _, err := queriesTx.LockWorkspaceRevision(ctx, ws); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM upload_reservations WHERE workspace=$1 AND id=$2 AND expires_at>clock_timestamp()`, ws, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrCapacity
		}
		if _, err := tx.Exec(ctx, `UPDATE workspaces SET evidence_bytes=evidence_bytes+$2 WHERE id=$1`, ws, blob.Size); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO artifacts(workspace,id,locator,sha256,size_bytes,encoding,submitter)
			VALUES($1,$2,$3,$4,$5,$6,$7)`, ws, id, locator, blob.Hash, blob.Size, blob.Encoding, actor); err != nil {
			return err
		}
		job, err := q.Client.InsertTx(ctx, tx, importArgs{ws, id}, &river.InsertOpts{MaxAttempts: 5})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE artifacts SET job_id=$3 WHERE workspace=$1 AND id=$2`, ws, id, job.Job.ID); err != nil {
			return err
		}
		return queriesTx.AppendAudit(ctx, queries.AppendAuditParams{Workspace: ws, Actor: actor, Action: "artifact.submitted", Target: id})
	})
	if err != nil {
		return persistence.Artifact{}, err
	}
	return q.DB.Artifact(ctx, ws, id)
}

func (q *Queue) Cancel(ctx context.Context, ws, id, actor string) error {
	return pgx.BeginFunc(ctx, q.DB.Pool, func(tx pgx.Tx) error {
		var job int64
		var status string
		err := tx.QueryRow(ctx, `SELECT job_id,status FROM artifacts WHERE workspace=$1 AND id=$2 FOR UPDATE`, ws, id).Scan(&job, &status)
		if errors.Is(err, pgx.ErrNoRows) {
			return persistence.ErrNotFound
		}
		if err != nil {
			return err
		}
		if status != "queued" {
			return persistence.ErrConflict
		}
		if _, err := q.Client.JobCancelTx(ctx, tx, job); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE artifacts SET status='cancelled',summary='{"encountered":0,"projection":"none"}'
			WHERE workspace=$1 AND id=$2`, ws, id); err != nil {
			return err
		}
		return q.DB.Q.WithTx(tx).AppendAudit(ctx, queries.AppendAuditParams{Workspace: ws, Actor: actor, Action: "artifact.cancelled", Target: id})
	})
}

func (q *Queue) SubmitExport(ctx context.Context, ws, actor string, report investigation.Report) (persistence.Export, error) {
	id := ID()
	err := pgx.BeginFunc(ctx, q.DB.Pool, func(tx pgx.Tx) error {
		queriesTx := q.DB.Q.WithTx(tx)
		if _, err := queriesTx.LockWorkspaceRevision(ctx, ws); err != nil {
			return err
		}
		var pending int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM exports WHERE workspace=$1 AND status='queued'`, ws).Scan(&pending); err != nil {
			return err
		}
		if pending >= 8 {
			return ErrCapacity
		}
		if _, err := tx.Exec(ctx, `INSERT INTO exports(workspace,id,investigation_id,case_version,report)
			VALUES($1,$2,$3,$4,$5)`, ws, id, report.Case.ID, report.Case.Version, report); err != nil {
			return err
		}
		job, err := q.Client.InsertTx(ctx, tx, exportArgs{ws, id}, &river.InsertOpts{MaxAttempts: 4})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE exports SET job_id=$3 WHERE workspace=$1 AND id=$2`, ws, id, job.Job.ID); err != nil {
			return err
		}
		return queriesTx.AppendAudit(ctx, queries.AppendAuditParams{Workspace: ws, Actor: actor, Action: "export.requested", Target: id})
	})
	if err != nil {
		return persistence.Export{}, err
	}
	return q.DB.Export(ctx, ws, id, false)
}

func (q *Queue) SubmitVerify(ctx context.Context, ws, id, actor string) (int64, error) {
	var jobID int64
	err := pgx.BeginFunc(ctx, q.DB.Pool, func(tx pgx.Tx) error {
		var current string
		err := tx.QueryRow(ctx, `SELECT id FROM artifacts WHERE workspace=$1 AND id=$2 FOR UPDATE`, ws, id).Scan(&current)
		if errors.Is(err, pgx.ErrNoRows) {
			return persistence.ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT job_id FROM integrity_checks WHERE workspace=$1 AND artifact_id=$2 AND status='queued'
			ORDER BY job_id DESC LIMIT 1`, ws, id).Scan(&jobID); err == nil {
			return nil
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		job, err := q.Client.InsertTx(ctx, tx, verifyArgs{ws, id}, &river.InsertOpts{MaxAttempts: 4})
		if err != nil {
			return err
		}
		jobID = job.Job.ID
		_, err = tx.Exec(ctx, `INSERT INTO integrity_checks(workspace,artifact_id,job_id) VALUES($1,$2,$3)`, ws, id, jobID)
		if err != nil {
			return err
		}
		return q.DB.Q.WithTx(tx).AppendAudit(ctx, queries.AppendAuditParams{Workspace: ws, Actor: actor, Action: "integrity.requested", Target: id})
	})
	return jobID, err
}

func (q *Queue) JobState(ctx context.Context, id *int64) string {
	if id == nil {
		return ""
	}
	job, err := q.Client.JobGet(ctx, *id)
	if err != nil {
		return ""
	}
	return string(job.State)
}

func logRetry(ctx context.Context, logger *slog.Logger, job *rivertype.JobRow, err error) error {
	logger.WarnContext(ctx, "job will be retried", "job_id", job.ID, "kind", job.Kind, "attempt", job.Attempt, "error_type", errorClass(err))
	return errors.New("temporary local processing failure")
}

func errorClass(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "deadline"
	}
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	return "storage_or_database"
}
