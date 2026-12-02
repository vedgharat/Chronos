package persistence

import (
	"context"
	"encoding/json"
	"time"

	"chronos/internal/domain"
	"chronos/internal/persistence/queries"
	"chronos/internal/temporal"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type Revision struct {
	Revision   int64      `json:"revision"`
	IngestedAt time.Time  `json:"ingestedAt"`
	KnownBy    *time.Time `json:"knownBy,omitempty"`
}

func (s *Store) Revisions(ctx context.Context, ws string, before int64, limit int) ([]Revision, error) {
	rows, err := s.Pool.Query(ctx, `SELECT revision,ingested_at,known_by FROM knowledge_revisions
		WHERE workspace=$1 AND ($2=0 OR revision<$2) ORDER BY revision DESC LIMIT $3`, ws, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Revision])
}

func (s *Store) Resolve(ctx context.Context, ws string, sel domain.Selection) (int64, error) {
	if sel.Revision != nil && sel.KnownAt != nil {
		return 0, ErrRevision
	}
	if sel.KnownAt != nil {
		return s.Q.KnowledgeAt(ctx, queries.KnowledgeAtParams{Workspace: ws, KnownBy: pgtype.Timestamptz{Time: sel.KnownAt.UTC().Truncate(time.Microsecond), Valid: true}})
	}
	latest, err := s.Q.WorkspaceRevision(ctx, ws)
	if err != nil {
		return 0, absent(err)
	}
	if sel.Revision == nil {
		return latest, nil
	}
	if *sel.Revision < 0 || *sel.Revision > latest {
		return 0, ErrRevision
	}
	return *sel.Revision, nil
}

const selectionQuery = `SELECT v.state FROM resource_versions v JOIN resource_identities r
 ON (r.workspace,r.id)=(v.workspace,v.resource_key)
 WHERE v.workspace=$1 AND v.observed_during @> $2::timestamptz AND v.known_during @> $3::bigint
 AND r.id>$4 AND ($5='' OR r.id=$5) AND ($6='' OR r.account=$6)
 AND ($7='' OR r.region=$7) AND ($8='' OR r.resource_type=$8)
 ORDER BY r.id LIMIT $9`

func (s *Store) Snapshot(ctx context.Context, ws string, sel domain.Selection, after, resource string, limit int) (domain.Snapshot, error) {
	revision, err := s.Resolve(ctx, ws, sel)
	if err != nil {
		return domain.Snapshot{}, err
	}
	snapshot := domain.Snapshot{At: sel.At.UTC().Truncate(time.Microsecond), Revision: revision,
		Resources: make([]domain.ResourceState, 0), Coverage: make([]domain.CoverageState, 0)}
	coverage, err := s.RecorderEvidence(ctx, ws, snapshot.At, revision, sel.Scope)
	if err != nil {
		return domain.Snapshot{}, err
	}
	if scoped := temporal.CoverageAt(coverage, snapshot.At, revision); scoped != nil {
		snapshot.Coverage = scoped
	}
	rows, err := s.Pool.Query(ctx, selectionQuery, ws, snapshot.At, revision, after, resource,
		sel.Scope.Account, sel.Scope.Region, sel.Scope.Type, limit)
	if err != nil {
		return domain.Snapshot{}, err
	}
	defer rows.Close()
	var bytes int
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return domain.Snapshot{}, err
		}
		bytes += len(raw)
		if bytes > 32<<20 {
			return domain.Snapshot{}, ErrLimit
		}
		var state domain.ResourceState
		if err := json.Unmarshal(raw, &state); err != nil {
			return domain.Snapshot{}, err
		}
		state.ID = state.Key.Key()
		state = temporal.At(state, snapshot.At)
		snapshot.Resources = append(snapshot.Resources, temporal.WithCoverage(state, snapshot.Coverage))
	}
	return snapshot, rows.Err()
}

func (s *Store) RecorderEvidence(ctx context.Context, ws string, at time.Time, revision int64, scope domain.Scope) ([]domain.Record, error) {
	rows, err := s.Pool.Query(ctx, eventSelect+`
		WHERE r.workspace=$1 AND r.kind='coverage' AND r.revision<=$2 AND r.observed_at<=$3
		AND ($4='' OR r.account=$4) AND ($5='' OR r.region=$5)
		ORDER BY r.observed_at DESC,r.id DESC LIMIT 20001`, ws, revision, at, scope.Account, scope.Region)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records, err := pgx.CollectRows(rows, readRecord)
	if len(records) > 20000 {
		return nil, ErrLimit
	}
	return records, err
}

type EventFilter struct {
	From       time.Time
	To         time.Time
	Scope      domain.Scope
	Kind       string
	Actor      string
	Search     string
	Resource   string
	BeforeTime *time.Time
	BeforeID   string
}

const eventSelect = `SELECT r.body, (c.first_revision IS NOT NULL AND c.first_revision<=$2)
FROM evidence_records r LEFT JOIN evidence_conflicts c ON c.workspace=r.workspace AND
 (c.provider,c.source,c.account,c.region,c.source_id)=(r.provider,r.source,r.account,r.region,r.source_id)`

func readRecord(row pgx.CollectableRow) (domain.Record, error) {
	var r domain.Record
	err := row.Scan(&r, &r.IdentityConflict)
	return r, err
}

func (s *Store) Events(ctx context.Context, ws string, rev int64, f EventFilter, limit int) ([]domain.Record, error) {
	rows, err := s.Pool.Query(ctx, eventSelect+`
 WHERE r.workspace=$1 AND r.revision<=$2 AND r.observed_at BETWEEN $3 AND $4
 AND ($5='' OR r.account=$5) AND ($6='' OR r.region=$6) AND ($7='' OR r.kind=$7)
 AND ($8='' OR strpos(lower(COALESCE(r.body->>'actor','')),lower($8))>0)
 AND ($9='' OR strpos(lower(concat_ws(' ',r.source_id,r.body->>'operation',r.body->>'actor',r.body->>'name',r.body->>'resources')),lower($9))>0)
 AND ($10='' OR r.resource_key=$10 OR r.resource_keys @> ARRAY[$10]::text[])
 AND ($11::timestamptz IS NULL OR (r.observed_at,r.id)<($11,$12))
 AND ($14='' OR EXISTS (SELECT 1 FROM jsonb_array_elements(COALESCE(r.body->'resources','[]')) AS resource WHERE resource->>'type'=$14))
 ORDER BY r.observed_at DESC,r.id DESC LIMIT $13`,
		ws, rev, f.From, f.To, f.Scope.Account, f.Scope.Region, f.Kind, f.Actor, f.Search, f.Resource, f.BeforeTime, f.BeforeID, limit, f.Scope.Type)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := make([]domain.Record, 0, limit)
	total := 0
	for rows.Next() {
		var raw []byte
		var conflict bool
		if err := rows.Scan(&raw, &conflict); err != nil {
			return nil, err
		}
		total += len(raw)
		if total > 32<<20 {
			return nil, ErrLimit
		}
		var record domain.Record
		if err := json.Unmarshal(raw, &record); err != nil {
			return nil, err
		}
		record.IdentityConflict = conflict
		records = append(records, record)
	}
	return records, rows.Err()
}

func (s *Store) Record(ctx context.Context, ws, id string, revision int64) (domain.Record, error) {
	var r domain.Record
	err := s.Pool.QueryRow(ctx, eventSelect+` WHERE r.workspace=$1 AND r.revision<=$2 AND r.id=$3`, ws, revision, id).
		Scan(&r, &r.IdentityConflict)
	return r, absent(err)
}

type Account struct {
	Account string `json:"account"`
	Region  string `json:"region"`
}

func (s *Store) Accounts(ctx context.Context, ws string) ([]Account, error) {
	rows, err := s.Pool.Query(ctx, `SELECT DISTINCT account,region FROM evidence_records WHERE workspace=$1 AND account <> ''
		ORDER BY account,region LIMIT 500`, ws)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Account])
}

type AuditEntry struct {
	ID     int64     `json:"id"`
	At     time.Time `json:"at"`
	Actor  string    `json:"actor"`
	Action string    `json:"action"`
	Target string    `json:"target"`
}

func (s *Store) AuditEntries(ctx context.Context, ws string, before int64, limit int) ([]AuditEntry, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id,occurred_at,actor,action,target FROM audit_log
		WHERE workspace=$1 AND ($2=0 OR id<$2) ORDER BY id DESC LIMIT $3`, ws, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return pgx.CollectRows(rows, pgx.RowToStructByPos[AuditEntry])
}

func (s *Store) AuditBySourceID(ctx context.Context, ws string, revision int64, ids []string) ([]domain.Record, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) > 100 {
		return nil, ErrLimit
	}
	rows, err := s.Pool.Query(ctx, eventSelect+`
		WHERE r.workspace=$1 AND r.revision<=$2 AND r.kind='audit' AND r.source_id=ANY($3)
		ORDER BY r.observed_at DESC,r.id DESC LIMIT 501`, ws, revision, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records, err := pgx.CollectRows(rows, readRecord)
	if len(records) > 500 {
		return nil, ErrLimit
	}
	return records, err
}
