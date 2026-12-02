package integration

import (
	"context"
	"testing"
	"time"

	"chronos/internal/analysis"
	"chronos/internal/domain"
	"chronos/internal/investigation"
	"chronos/internal/persistence"
)

func TestRecordedFindingAndActivityTimeline(t *testing.T) {
	store := testDatabase(t)
	ctx := context.Background()
	const ws = "activities"
	workspace(t, store, ws)
	workspace(t, store, "other")
	base := importFixture(t, store, ws, "01-base-config")
	importFixture(t, store, ws, "04-conflict-config")

	key := awsKey("AWS::EC2::SecurityGroup", "sg-054138c0958d2273d")
	filter := persistence.ActivityFilter{
		Events:   persistence.EventFilter{From: at(8, 0), To: at(12, 0), Resource: key.Key()},
		Category: "rule_evaluation",
	}
	before, truncated, err := store.TimelineActivities(ctx, ws, *base.Revision, filter, 50)
	require(t, err)
	if truncated || len(before) != 1 || before[0].Finding == nil || before[0].Finding.Evaluation != "recorded" ||
		before[0].Finding.Outcome != "pass" || before[0].Revision == nil || *before[0].Revision != 1 {
		t.Fatalf("first observation evaluation missing: %+v", before)
	}
	after, truncated, err := store.TimelineActivities(ctx, ws, 2, filter, 50)
	require(t, err)
	if truncated || len(after) != 2 || after[0].Finding.Outcome != "unknown" || after[1].Finding.Outcome != "pass" {
		t.Fatalf("append-only reevaluation history missing: %+v", after)
	}
	reevaluated := analysis.Findings(selected(t, store, ws, domain.Selection{At: at(9, 0)}, &key))
	if len(reevaluated) != 1 || reevaluated[0].Evaluation != "reevaluated" || reevaluated[0].Outcome != "unknown" {
		t.Fatalf("arbitrary-cutoff result not labeled reevaluated: %+v", reevaluated)
	}
	empty, _, err := store.TimelineActivities(ctx, "other", 2, filter, 50)
	require(t, err)
	if len(empty) != 0 {
		t.Fatalf("recorded findings escaped workspace: %+v", empty)
	}

	clockRange := persistence.ActivityFilter{
		Events:   persistence.EventFilter{From: base.SubmittedAt.Add(-time.Second), To: time.Now().Add(time.Minute)},
		Category: "evidence_ingestion",
	}
	submissions, truncated, err := store.TimelineActivities(ctx, ws, 2, clockRange, 1)
	require(t, err)
	if !truncated || len(submissions) != 1 || submissions[0].ArtifactID == "" ||
		!submissions[0].At.Equal(submissions[0].RecordedAt) {
		t.Fatalf("submission was not bounded and reported at ingestion time: %+v", submissions)
	}
	clockRange.RevisionPinned = true
	pinned, _, err := store.TimelineActivities(ctx, ws, 1, clockRange, 50)
	require(t, err)
	if len(pinned) != 1 || pinned[0].ArtifactID != base.ID {
		t.Fatalf("future upload leaked at pinned cutoff: %+v", pinned)
	}

	draft := investigation.Draft{Title: "Synthetic review", Status: "open", Data: investigation.Data{
		Selection: domain.Selection{At: at(11, 0)}, Notes: []investigation.Note{{At: at(10, 15), Text: "Review the baseline."}},
	}}
	c, err := store.SaveCase(ctx, ws, "case1", "analyst", 0, draft)
	require(t, err)
	noteFilter := persistence.ActivityFilter{
		Events: persistence.EventFilter{From: at(8, 0), To: at(12, 0), Actor: "analyst"}, Category: "investigator_annotation",
	}
	notes, _, err := store.TimelineActivities(ctx, ws, 2, noteFilter, 50)
	require(t, err)
	if len(notes) != 1 || notes[0].InvestigationID != c.ID || notes[0].Detail != "Review the baseline." ||
		!notes[0].At.Equal(at(10, 15)) || notes[0].Actor != "analyst" {
		t.Fatalf("case note not available on timeline: %+v", notes)
	}
	draft.Title = "Refiled review"
	_, err = store.SaveCase(ctx, ws, c.ID, "reviewer", c.Version, draft)
	require(t, err)
	updated, _, err := store.TimelineActivities(ctx, ws, 2, noteFilter, 50)
	require(t, err)
	if len(updated) != 1 || updated[0].ID != notes[0].ID || !updated[0].RecordedAt.Equal(notes[0].RecordedAt) {
		t.Fatalf("unrelated case edit rewrote annotation provenance: %+v", updated)
	}
}
