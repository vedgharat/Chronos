package persistence

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"time"

	"chronos/internal/analysis"
	"chronos/internal/domain"
	"chronos/internal/investigation"

	"github.com/jackc/pgx/v5"
)

const queueEvaluation = `INSERT INTO finding_evaluations(workspace,resource_key,observed_at,rule_id,rule_version,knowledge_revision,result)
SELECT $1,$2,$3,$4,$5,$6,$7::jsonb
WHERE $7::jsonb IS DISTINCT FROM (
  SELECT result FROM finding_evaluations
  WHERE workspace=$1 AND resource_key=$2 AND observed_at=$3 AND rule_id=$4 AND rule_version=$5
  ORDER BY knowledge_revision DESC LIMIT 1
)`

func queueFindingEvaluations(batch *pgx.Batch, ws, key string, revision int64, state domain.ResourceState) {
	if state.ObservedAt.IsZero() {
		return
	}
	// Rule results at capture boundaries are persisted separately from
	// arbitrary-cutoff queries, never substituted for a different revision.
	for _, finding := range analysis.Findings(domain.Snapshot{Resources: []domain.ResourceState{state}}) {
		finding.Evaluation = "recorded"
		batch.Queue(queueEvaluation, ws, key, state.ObservedAt, finding.RuleID, finding.Version, revision, finding)
	}
}

func syncCaseAnnotations(ctx context.Context, tx pgx.Tx, ws, actor string, c investigation.Case) error {
	keys := make([]string, 0, len(c.Notes))
	batch := new(pgx.Batch)
	for _, note := range c.Notes {
		at := note.At.UTC().Truncate(time.Microsecond)
		sum := sha256.Sum256([]byte(at.Format("2006-01-02T15:04:05.000000Z") + "\x1f" + note.Text))
		key := hex.EncodeToString(sum[:])
		keys = append(keys, key)
		batch.Queue(`INSERT INTO investigation_annotations(workspace,case_id,id,noted_at,actor,body)
			VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, ws, c.ID, key, at, actor, note.Text)
	}
	batch.Queue(`DELETE FROM investigation_annotations WHERE workspace=$1 AND case_id=$2 AND id<>ALL($3::text[])`, ws, c.ID, keys)
	return tx.SendBatch(ctx, batch).Close()
}

type ActivityFilter struct {
	Events         EventFilter
	Category       string
	KnownAt        *time.Time
	RevisionPinned bool
}

type TimelineActivity struct {
	ID              string            `json:"id"`
	Category        string            `json:"category"`
	At              time.Time         `json:"at"`
	RecordedAt      time.Time         `json:"recordedAt"`
	Label           string            `json:"label"`
	Detail          string            `json:"detail,omitempty"`
	Actor           string            `json:"actor,omitempty"`
	ArtifactID      string            `json:"artifactId,omitempty"`
	ResourceID      string            `json:"resourceId,omitempty"`
	InvestigationID string            `json:"investigationId,omitempty"`
	Revision        *int64            `json:"revision,omitempty"`
	Finding         *analysis.Finding `json:"finding,omitempty"`
}

// TimelineActivities adds independently bounded metadata to the source feed.
// Revision bounds apply to recorded security evaluations and imported evidence.
// Current annotations carry their authoring time as separate investigator data.
func (s *Store) TimelineActivities(ctx context.Context, ws string, revision int64, filter ActivityFilter, limit int) ([]TimelineActivity, bool, error) {
	limit = min(max(limit, 1), 300)
	activities := make([]TimelineActivity, 0)
	f := filter.Events
	include := func(kind string) bool { return filter.Category == "all" || filter.Category == kind }
	if f.Actor == "" && include("rule_evaluation") {
		rows, err := s.findingActivities(ctx, ws, revision, filter, limit+1)
		if err != nil {
			return nil, false, err
		}
		activities = append(activities, rows...)
	}
	if f.Scope == (domain.Scope{}) && f.Resource == "" && include("evidence_ingestion") {
		rows, err := s.artifactActivities(ctx, ws, revision, filter, limit+1)
		if err != nil {
			return nil, false, err
		}
		activities = append(activities, rows...)
	}
	if include("investigator_annotation") {
		rows, err := s.annotationActivities(ctx, ws, filter, limit+1)
		if err != nil {
			return nil, false, err
		}
		activities = append(activities, rows...)
	}
	slices.SortFunc(activities, func(a, b TimelineActivity) int {
		return cmp.Or(b.At.Compare(a.At), b.RecordedAt.Compare(a.RecordedAt), cmp.Compare(a.ID, b.ID))
	})
	if len(activities) > limit {
		return activities[:limit], true, nil
	}
	return activities, false, nil
}

func (s *Store) findingActivities(ctx context.Context, ws string, revision int64, filter ActivityFilter, limit int) ([]TimelineActivity, error) {
	f := filter.Events
	rows, err := s.Pool.Query(ctx, `SELECT e.observed_at,e.recorded_at,e.knowledge_revision,e.result
		FROM finding_evaluations e JOIN resource_identities r ON (r.workspace,r.id)=(e.workspace,e.resource_key)
		WHERE e.workspace=$1 AND e.knowledge_revision<=$2 AND e.observed_at BETWEEN $3 AND $4
		AND ($5='' OR r.account=$5) AND ($6='' OR r.region=$6) AND ($7='' OR r.resource_type=$7)
		AND ($8='' OR r.id=$8) AND ($9='' OR strpos(lower(concat_ws(' ', e.result->>'name',e.result->>'outcome',e.result->>'detail')),lower($9))>0)
		AND ($10::timestamptz IS NULL OR e.recorded_at<=$10)
		ORDER BY e.observed_at DESC,e.recorded_at DESC,e.resource_key,e.rule_id,e.knowledge_revision DESC LIMIT $11`,
		ws, revision, f.From, f.To, f.Scope.Account, f.Scope.Region, f.Scope.Type, f.Resource, f.Search, filter.KnownAt, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (TimelineActivity, error) {
		var e TimelineActivity
		var finding analysis.Finding
		var revision int64
		if err := row.Scan(&e.At, &e.RecordedAt, &revision, &finding); err != nil {
			return e, err
		}
		e.ID = "rule:" + finding.ID + ":" + strconv.Itoa(finding.Version) + ":" + strconv.FormatInt(revision, 10) + ":" + e.At.UTC().Format(time.RFC3339Nano)
		e.Category, e.Label, e.Detail = "rule_evaluation", finding.Name, finding.Detail
		e.ResourceID, e.Finding, e.Revision = finding.ResourceID, &finding, &revision
		return e, nil
	})
}

func (s *Store) artifactActivities(ctx context.Context, ws string, revision int64, filter ActivityFilter, limit int) ([]TimelineActivity, error) {
	f := filter.Events
	rows, err := s.Pool.Query(ctx, `SELECT id,submitted_at,locator,submitter FROM artifacts
		WHERE workspace=$1 AND submitted_at BETWEEN $2 AND $3
		AND ($4::timestamptz IS NULL OR submitted_at<=$4)
		AND (NOT $5::boolean OR revision<=$6)
		AND ($7='' OR strpos(lower(locator),lower($7))>0)
		AND ($8='' OR strpos(lower(submitter),lower($8))>0)
		ORDER BY submitted_at DESC,id DESC LIMIT $9`, ws, f.From, f.To, filter.KnownAt, filter.RevisionPinned, revision, f.Search, f.Actor, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (TimelineActivity, error) {
		var e TimelineActivity
		err := row.Scan(&e.ArtifactID, &e.At, &e.Detail, &e.Actor)
		e.ID = "artifact:" + e.ArtifactID
		e.RecordedAt = e.At
		e.Category, e.Label = "evidence_ingestion", "Evidence submitted"
		return e, err
	})
}

func (s *Store) annotationActivities(ctx context.Context, ws string, filter ActivityFilter, limit int) ([]TimelineActivity, error) {
	f := filter.Events
	rows, err := s.Pool.Query(ctx, `SELECT n.case_id,n.id,n.noted_at,n.recorded_at,n.actor,n.body
		FROM investigation_annotations n JOIN investigations c ON (c.workspace,c.id)=(n.workspace,n.case_id)
		WHERE n.workspace=$1 AND n.noted_at BETWEEN $2 AND $3
		AND ($4::timestamptz IS NULL OR n.recorded_at<=$4)
		AND ($5='' OR c.body->'selection'->'scope'->>'account'=$5)
		AND ($6='' OR c.body->'selection'->'scope'->>'region'=$6)
		AND ($7='' OR c.body->'selection'->'scope'->>'type'=$7)
		AND ($8='' OR c.body->'resourceIds' ? $8)
		AND ($9='' OR strpos(lower(n.body),lower($9))>0)
		AND ($10='' OR strpos(lower(n.actor),lower($10))>0)
		ORDER BY n.noted_at DESC,n.recorded_at DESC,n.case_id,n.id LIMIT $11`,
		ws, f.From, f.To, filter.KnownAt, f.Scope.Account, f.Scope.Region, f.Scope.Type, f.Resource, f.Search, f.Actor, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (TimelineActivity, error) {
		var e TimelineActivity
		var key string
		err := row.Scan(&e.InvestigationID, &key, &e.At, &e.RecordedAt, &e.Actor, &e.Detail)
		e.ID = "note:" + e.InvestigationID + ":" + key
		e.Category, e.Label = "investigator_annotation", "Investigator annotation"
		return e, err
	})
}
