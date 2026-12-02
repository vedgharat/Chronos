package jobs

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

const DefaultWorkspaceQuota int64 = 8 << 30

func (q *Queue) SetWorkspaceQuota(bytes int64) {
	q.workspaceQuota = bytes
}

func (q *Queue) reserveUpload(ctx context.Context, ws, id string) (int64, error) {
	var allowance int64
	err := pgx.BeginFunc(ctx, q.DB.Pool, func(tx pgx.Tx) error {
		var reserved, durable int64
		var pending int
		if err := tx.QueryRow(ctx, `SELECT evidence_bytes FROM workspaces WHERE id=$1 FOR UPDATE`, ws).Scan(&durable); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM upload_reservations WHERE workspace=$1 AND expires_at<=clock_timestamp()`, ws); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM artifacts WHERE workspace=$1 AND status='queued')+count(*),COALESCE(sum(bytes),0)
			FROM upload_reservations WHERE workspace=$1`, ws).Scan(&pending, &reserved); err != nil {
			return err
		}
		allowance = min(MaxUpload, q.workspaceQuota-durable-reserved)
		if allowance <= 0 || pending >= 48 {
			return ErrCapacity
		}
		_, err := tx.Exec(ctx, `INSERT INTO upload_reservations VALUES($1,$2,$3,clock_timestamp()+interval '3 minutes')`, ws, id, allowance)
		return err
	})
	return allowance, err
}

func (q *Queue) releaseUpload(ctx context.Context, ws, id string) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	// A failed cleanup expires automatically. Successful publication already
	// deleted the lease in the transaction that queued the import.
	_, _ = q.DB.Pool.Exec(cleanup, `DELETE FROM upload_reservations WHERE workspace=$1 AND id=$2`, ws, id)
}
