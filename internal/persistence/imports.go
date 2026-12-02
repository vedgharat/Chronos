package persistence

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"time"

	"chronos/internal/domain"
	"chronos/internal/persistence/queries"
	"chronos/internal/temporal"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type Summary struct {
	Encountered int    `json:"encountered"`
	Accepted    int    `json:"accepted"`
	Duplicate   int    `json:"duplicate"`
	Conflicting int    `json:"conflicting"`
	Unsupported int    `json:"unsupported"`
	Rejected    int    `json:"rejected"`
	Projection  string `json:"projection"`
}

type Artifact struct {
	ID          string    `json:"id"`
	Workspace   string    `json:"workspace"`
	Locator     string    `json:"locator"`
	Hash        string    `json:"sha256"`
	Size        int64     `json:"size"`
	Encoding    string    `json:"encoding"`
	SubmittedAt time.Time `json:"submittedAt"`
	Source      string    `json:"source"`
	Integrity   string    `json:"integrity"`
	Status      string    `json:"status"`
	JobID       *int64    `json:"jobId,omitempty"`
	Revision    *int64    `json:"revision,omitempty"`
	Summary     *Summary  `json:"summary,omitempty"`
	Error       string    `json:"error,omitempty"`
}

const artifactFields = `id,workspace,locator,sha256,size_bytes,encoding,submitted_at,source,integrity,status,job_id,revision,summary,COALESCE(error,'')`

func scanArtifact(row pgx.Row) (Artifact, error) {
	var a Artifact
	err := row.Scan(&a.ID, &a.Workspace, &a.Locator, &a.Hash, &a.Size, &a.Encoding, &a.SubmittedAt,
		&a.Source, &a.Integrity, &a.Status, &a.JobID, &a.Revision, &a.Summary, &a.Error)
	return a, absent(err)
}

func (s *Store) Artifact(ctx context.Context, ws, id string) (Artifact, error) {
	return scanArtifact(s.Pool.QueryRow(ctx, `SELECT `+artifactFields+` FROM artifacts WHERE workspace=$1 AND id=$2`, ws, id))
}

func (s *Store) Artifacts(ctx context.Context, ws, before string, limit int) ([]Artifact, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+artifactFields+` FROM artifacts
		WHERE workspace=$1 AND ($2='' OR id < $2) ORDER BY id DESC LIMIT $3`, ws, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Artifact, error) { return scanArtifact(row) })
}

func (s *Store) FailArtifact(ctx context.Context, ws, id, reason string, summary Summary) error {
	summary.Projection = "none"
	_, err := s.Pool.Exec(ctx, `UPDATE artifacts SET status='failed', error=$3, summary=$4
		WHERE workspace=$1 AND id=$2 AND status='queued'`, ws, id, reason, summary)
	return err
}

type IntakeRow struct {
	Record      domain.Record `json:"record"`
	Locator     string        `json:"locator"`
	Disposition string        `json:"disposition"`
	Reason      string        `json:"reason"`
}

func recordID(r domain.Record) string {
	key, _ := json.Marshal([]string{r.Provider, r.Source, r.Account, r.Region, r.SourceID, r.Fingerprint})
	h := sha256.Sum256(key)
	return hex.EncodeToString(h[:])
}

const intakeTable = `CREATE TEMP TABLE chronos_intake (
 seq bigserial, id text NOT NULL, provider text NOT NULL, source text NOT NULL,
 source_id text NOT NULL, account text NOT NULL, region text NOT NULL, kind text NOT NULL,
 observed_at timestamptz, resource_key text NOT NULL, resource_keys text[] NOT NULL, fingerprint text NOT NULL,
 locator text NOT NULL, disposition text NOT NULL, reason text NOT NULL, body jsonb
) ON COMMIT DROP`

const insertRecords = `INSERT INTO evidence_records
(workspace,id,provider,source,source_id,account,region,kind,observed_at,revision,resource_key,resource_keys,fingerprint,artifact_id,body)
SELECT DISTINCT ON (id) $1,id,provider,source,source_id,account,region,kind,observed_at,$2,resource_key,resource_keys,fingerprint,$3,body
FROM chronos_intake WHERE id <> '' ORDER BY id,seq ON CONFLICT DO NOTHING`

// Only identities introduced in this revision can create new conflicts.
const insertConflicts = `WITH incoming AS MATERIALIZED (
 SELECT DISTINCT provider,source,account,region,source_id FROM evidence_records
 WHERE workspace=$1 AND revision=$2 AND kind<>'unsupported'
)
INSERT INTO evidence_conflicts(workspace,provider,source,account,region,source_id,first_revision)
SELECT $1,r.provider,r.source,r.account,r.region,r.source_id,$2
FROM evidence_records r JOIN incoming i USING(provider,source,account,region,source_id)
WHERE r.workspace=$1 AND r.kind<>'unsupported'
GROUP BY r.provider,r.source,r.account,r.region,r.source_id HAVING count(*) > 1
ON CONFLICT DO NOTHING`

// Group large batches in one workspace scan. Planner statistics for rows
// inserted in the current transaction may otherwise favor repeated lookups.
const insertBulkConflicts = `INSERT INTO evidence_conflicts(workspace,provider,source,account,region,source_id,first_revision)
SELECT $1,provider,source,account,region,source_id,$2
FROM evidence_records WHERE workspace=$1 AND kind<>'unsupported'
GROUP BY provider,source,account,region,source_id
HAVING count(*) > 1 AND max(revision)=$2
ON CONFLICT DO NOTHING`

const insertOccurrences = `INSERT INTO record_occurrences(workspace,artifact_id,locator,record_id,disposition,reason)
SELECT $1,$3,i.locator,r.id,CASE
  WHEN i.disposition IN ('unsupported','rejected') THEN i.disposition
  WHEN r.revision <> $2 OR i.copy_number > 1 THEN 'duplicate'
  WHEN c.first_revision IS NOT NULL THEN 'conflicting'
  ELSE 'accepted' END,i.reason
FROM (SELECT *,row_number() OVER (PARTITION BY id ORDER BY seq) copy_number FROM chronos_intake) i
LEFT JOIN evidence_records r ON r.workspace=$1 AND r.id=i.id
LEFT JOIN evidence_conflicts c ON c.workspace=$1 AND
 (c.provider,c.source,c.account,c.region,c.source_id)=(i.provider,i.source,i.account,i.region,i.source_id)`

const impactedResources = `WITH affected AS (
 SELECT resource_key FROM evidence_records WHERE workspace=$1 AND revision=$2 AND resource_key <> ''
 UNION
 SELECT r.resource_key FROM evidence_records r JOIN evidence_conflicts c
 ON c.workspace=r.workspace AND (c.provider,c.source,c.account,c.region,c.source_id) =
 (r.provider,r.source,r.account,r.region,r.source_id)
 WHERE c.workspace=$1 AND c.first_revision=$2 AND r.resource_key <> ''
)
SELECT r.body, c.first_revision IS NOT NULL
FROM affected a JOIN evidence_records r ON r.workspace=$1 AND r.resource_key=a.resource_key
LEFT JOIN evidence_conflicts c ON c.workspace=r.workspace AND
 (c.provider,c.source,c.account,c.region,c.source_id)=(r.provider,r.source,r.account,r.region,r.source_id)
WHERE r.resource_key <> ''
ORDER BY r.resource_key,r.observed_at,r.id
LIMIT 200001`

// CommitImport publishes immutable records, provenance and all affected range
// projections together. The workspace row lock serializes revision publication.
func (s *Store) CommitImport(ctx context.Context, ws, id string, next func() (IntakeRow, error)) error {
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := s.Q.WithTx(tx)
		current, err := q.LockWorkspaceRevision(ctx, ws)
		if err != nil {
			return err
		}
		var status string
		if err := tx.QueryRow(ctx, `SELECT status FROM artifacts WHERE workspace=$1 AND id=$2 FOR UPDATE`, ws, id).Scan(&status); err != nil {
			return err
		}
		if status != "queued" {
			return nil
		}
		revision := current + 1
		var received time.Time
		if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&received); err != nil {
			return err
		}
		received = received.UTC()
		if err := q.InsertRevision(ctx, queries.InsertRevisionParams{
			Workspace: ws, Revision: revision, IngestedAt: pgtype.Timestamptz{Time: received, Valid: true},
		}); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, intakeTable); err != nil {
			return err
		}
		if err := copyIntake(ctx, tx, id, revision, received, next); err != nil {
			return err
		}
		// Temporary intake tables do not receive automatic planner statistics.
		if _, err := tx.Exec(ctx, "ANALYZE chronos_intake"); err != nil {
			return err
		}
		inserted, err := tx.Exec(ctx, insertRecords, ws, revision, id)
		if err != nil {
			return err
		}
		if inserted.RowsAffected() > 0 {
			statement := insertConflicts
			if inserted.RowsAffected() >= 10000 {
				statement = insertBulkConflicts
			}
			if _, err := tx.Exec(ctx, statement, ws, revision); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, insertOccurrences, ws, revision, id); err != nil {
			return err
		}
		count, err := rebuild(ctx, tx, ws, revision)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO projection_revisions VALUES($1,$2,$3)`, ws, revision, count)
		if err != nil {
			return err
		}
		summary, source, err := summarize(ctx, tx, ws, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE artifacts SET status='completed',source=$3,revision=$4,summary=$5
			WHERE workspace=$1 AND id=$2`, ws, id, source, revision, summary); err != nil {
			return err
		}
		return q.UpdateRevision(ctx, queries.UpdateRevisionParams{ID: ws, Revision: revision})
	})
	if err != nil {
		return err
	}
	return s.PublishTime(ctx, ws)
}

func copyIntake(ctx context.Context, tx pgx.Tx, artifactID string, revision int64, received time.Time, next func() (IntakeRow, error)) error {
	columns := []string{"id", "provider", "source", "source_id", "account", "region", "kind", "observed_at", "resource_key", "resource_keys", "fingerprint", "locator", "disposition", "reason", "body"}
	_, err := tx.CopyFrom(ctx, pgx.Identifier{"chronos_intake"}, columns, pgx.CopyFromFunc(func() ([]any, error) {
		entry, err := next()
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		r := entry.Record
		r.Revision, r.IngestedAt = revision, received
		r.Evidence = domain.Ref{ArtifactID: artifactID, Locator: entry.Locator}
		if entry.Disposition == "unsupported" {
			r.Kind = domain.Unsupported
			if r.SourceID == "" {
				r.SourceID = r.Fingerprint
			}
		}
		if entry.Disposition != "rejected" && r.Fingerprint != "" {
			r.ID = recordID(r)
		}
		var observedAt *time.Time
		if !r.ObservedAt.IsZero() {
			r.ObservedAt = r.ObservedAt.UTC().Truncate(time.Microsecond)
			observedAt = &r.ObservedAt
		}
		keys := make([]string, 0, len(r.Resources))
		for _, resource := range r.Resources {
			keys = append(keys, resource.Key())
		}
		var key string
		if temporal.IdentifiesResource(r) {
			key = r.Resources[0].Key()
		}
		var body json.RawMessage
		if r.ID != "" {
			b, err := json.Marshal(r)
			if err != nil {
				return nil, err
			}
			body = b
		}
		return []any{r.ID, r.Provider, r.Source, r.SourceID, r.Account, r.Region, string(r.Kind), observedAt, key, keys,
			r.Fingerprint, entry.Locator, entry.Disposition, entry.Reason, body}, nil
	}))
	return err
}

func summarize(ctx context.Context, tx pgx.Tx, ws, id string) (Summary, string, error) {
	s := Summary{Projection: "current"}
	err := tx.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE disposition='accepted'),
		count(*) FILTER (WHERE disposition='duplicate'),count(*) FILTER (WHERE disposition='conflicting'),
		count(*) FILTER (WHERE disposition='unsupported'),count(*) FILTER (WHERE disposition='rejected')
		FROM record_occurrences WHERE workspace=$1 AND artifact_id=$2`, ws, id).
		Scan(&s.Encountered, &s.Accepted, &s.Duplicate, &s.Conflicting, &s.Unsupported, &s.Rejected)
	if err != nil {
		return s, "", err
	}
	var source string
	err = tx.QueryRow(ctx, `SELECT COALESCE(string_agg(DISTINCT source,', ' ORDER BY source),'unidentified')
		FROM chronos_intake WHERE source <> ''`).Scan(&source)
	return s, source, err
}

func rebuild(ctx context.Context, tx pgx.Tx, ws string, revision int64) (int, error) {
	rows, err := tx.Query(ctx, impactedResources, ws, revision)
	if err != nil {
		return 0, err
	}
	history := make(map[domain.ResourceKey][]domain.Record)
	index, bytes := 0, 0
	for rows.Next() {
		index++
		if index > 200000 {
			rows.Close()
			return 0, ErrLimit
		}
		var raw []byte
		var conflict bool
		if err := rows.Scan(&raw, &conflict); err != nil {
			rows.Close()
			return 0, err
		}
		bytes += len(raw)
		if bytes > 96<<20 {
			rows.Close()
			return 0, ErrLimit
		}
		var r domain.Record
		if err := json.Unmarshal(raw, &r); err != nil {
			rows.Close()
			return 0, err
		}
		r.IdentityConflict = conflict
		if len(r.Resources) == 1 {
			history[r.Resources[0]] = append(history[r.Resources[0]], r)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	batch := &pgx.Batch{}
	flush := func() error {
		if batch.Len() == 0 {
			return nil
		}
		err := tx.SendBatch(ctx, batch).Close()
		batch = &pgx.Batch{}
		return err
	}
	for key, records := range history {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		resourceKey := key.Key()
		for _, table := range []string{"resource_versions", "relationship_versions"} {
			batch.Queue(`UPDATE `+table+` SET known_during=int8range(lower(known_during),$3,'[)')
				WHERE workspace=$1 AND resource_key=$2 AND upper_inf(known_during)`, ws, resourceKey, revision)
		}
		batch.Queue(`INSERT INTO resource_identities VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, ws, resourceKey, key.Account, key.Region, key.Type)
		for _, version := range temporal.Project(records) {
			batch.Queue(`INSERT INTO resource_versions VALUES($1,$2,tstzrange($3,$4,'[)'),int8range($5,NULL,'[)'),$6)`, ws, resourceKey, version.From, version.Until, revision, version.State)
			queueFindingEvaluations(batch, ws, resourceKey, revision, version.State)
			for _, relation := range version.State.Relationships {
				batch.Queue(`INSERT INTO relationship_versions VALUES($1,$2,$3,$4,tstzrange($5,$6,'[)'),int8range($7,NULL,'[)'),$8)`,
					ws, resourceKey, relation.Target.Key(), relation.Type, version.From, version.Until, revision, relation)
			}
			if batch.Len() >= 256 {
				if err := flush(); err != nil {
					return 0, err
				}
			}
		}
	}
	return len(history), flush()
}

type Occurrence struct {
	Locator     string  `json:"locator"`
	RecordID    *string `json:"recordId,omitempty"`
	Disposition string  `json:"disposition"`
	Reason      string  `json:"reason,omitempty"`
}

func (s *Store) Occurrences(ctx context.Context, ws, id, before string, limit int) ([]Occurrence, error) {
	rows, err := s.Pool.Query(ctx, `SELECT locator,record_id,disposition,reason FROM record_occurrences
		WHERE workspace=$1 AND artifact_id=$2 AND ($3='' OR locator>$3) ORDER BY locator LIMIT $4`, ws, id, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Occurrence])
}
