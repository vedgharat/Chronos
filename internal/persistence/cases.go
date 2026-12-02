package persistence

import (
	"context"
	"encoding/json"
	"time"

	"chronos/internal/investigation"
	"chronos/internal/persistence/queries"

	"github.com/jackc/pgx/v5"
)

const caseFields = `id,version,created_at,updated_at,title,status,body`

func scanCase(row pgx.Row) (investigation.Case, error) {
	var c investigation.Case
	err := row.Scan(&c.ID, &c.Version, &c.CreatedAt, &c.UpdatedAt, &c.Title, &c.Status, &c.Data)
	return c, absent(err)
}

func (s *Store) Case(ctx context.Context, ws, id string) (investigation.Case, error) {
	return scanCase(s.Pool.QueryRow(ctx, `SELECT `+caseFields+` FROM investigations WHERE workspace=$1 AND id=$2`, ws, id))
}

func (s *Store) Cases(ctx context.Context, ws, before string, limit int) ([]investigation.Case, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+caseFields+` FROM investigations WHERE workspace=$1
		AND ($2='' OR id<$2) ORDER BY id DESC LIMIT $3`, ws, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (investigation.Case, error) { return scanCase(row) })
}

func (s *Store) SaveCase(ctx context.Context, ws, id, actor string, version int64, draft investigation.Draft) (investigation.Case, error) {
	var c investigation.Case
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		action := "investigation.created"
		if version == 0 {
			var err error
			c, err = scanCase(tx.QueryRow(ctx, `INSERT INTO investigations(workspace,id,title,status,body)
				VALUES($1,$2,$3,$4,$5) RETURNING `+caseFields, ws, id, draft.Title, draft.Status, draft.Data))
			if err != nil {
				return err
			}
		} else {
			var err error
			action = "investigation.updated"
			c, err = scanCase(tx.QueryRow(ctx, `UPDATE investigations SET title=$4,status=$5,body=$6,
				version=version+1,updated_at=clock_timestamp()
				WHERE workspace=$1 AND id=$2 AND version=$3 RETURNING `+caseFields, ws, id, version, draft.Title, draft.Status, draft.Data))
			if err == ErrNotFound {
				var exists bool
				if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM investigations WHERE workspace=$1 AND id=$2)`, ws, id).Scan(&exists); err != nil {
					return err
				}
				if exists {
					return ErrConflict
				}
			}
			if err != nil {
				return err
			}
		}
		if err := syncCaseAnnotations(ctx, tx, ws, actor, c); err != nil {
			return err
		}
		return s.Q.WithTx(tx).AppendAudit(ctx, queries.AppendAuditParams{Workspace: ws, Actor: actor, Action: action, Target: id})
	})
	return c, err
}

type Export struct {
	ID          string          `json:"id"`
	CaseID      string          `json:"caseId"`
	CaseVersion int64           `json:"caseVersion"`
	Status      string          `json:"status"`
	RequestedAt time.Time       `json:"requestedAt"`
	JobID       *int64          `json:"jobId,omitempty"`
	Hash        string          `json:"sha256,omitempty"`
	Size        *int64          `json:"size,omitempty"`
	Error       string          `json:"error,omitempty"`
	ByteLimit   int64           `json:"-"`
	Report      json.RawMessage `json:"-"`
}

const exportFields = `id,investigation_id,case_version,status,requested_at,job_id,COALESCE(sha256,''),size_bytes,COALESCE(error,'')`

func exportDest(e *Export) []any {
	return []any{&e.ID, &e.CaseID, &e.CaseVersion, &e.Status, &e.RequestedAt, &e.JobID, &e.Hash, &e.Size, &e.Error}
}

func (s *Store) Export(ctx context.Context, ws, id string, includeReport bool) (Export, error) {
	var e Export
	dest := exportDest(&e)
	fields := exportFields
	if includeReport {
		fields += ",report,byte_limit"
		dest = append(dest, &e.Report, &e.ByteLimit)
	}
	err := s.Pool.QueryRow(ctx, `SELECT `+fields+` FROM exports WHERE workspace=$1 AND id=$2`, ws, id).Scan(dest...)
	return e, absent(err)
}

func (s *Store) CaseExports(ctx context.Context, ws, id, before string, limit int) ([]Export, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+exportFields+` FROM exports WHERE workspace=$1 AND investigation_id=$2
		AND ($3='' OR id<$3) ORDER BY id DESC LIMIT $4`, ws, id, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Export, error) {
		var e Export
		err := row.Scan(exportDest(&e)...)
		return e, err
	})
}
