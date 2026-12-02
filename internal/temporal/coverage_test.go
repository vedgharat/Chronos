package temporal

import (
	"testing"
	"time"

	"chronos/internal/domain"
)

func coverage(minute int, revision int64, status string, resource *domain.ResourceKey) domain.Record {
	r := domain.Record{
		ID: status, SourceID: status, Kind: domain.Coverage, Account: bucket.Account, Region: bucket.Region,
		Source: "aws-config", ObservedAt: epoch.Add(time.Duration(minute) * time.Minute),
		Revision: revision, Status: status, Evidence: domain.Ref{ArtifactID: status, Locator: "0"},
	}
	if resource != nil {
		r.Resources = []domain.ResourceKey{*resource}
	}
	return r
}

func TestGapSurvivesRecordingResumptionUntilNextCapture(t *testing.T) {
	history := []domain.Record{
		observation(bucket, 0, 1, "before", `{"value":1}`, domain.Configuration),
		coverage(15, 2, "stopped", nil),
		coverage(30, 3, "recording", nil),
		observation(bucket, 45, 4, "after", `{"value":2}`, domain.Configuration),
		coverage(60, 4, "recording", nil),
	}
	tcs := []struct {
		min  int
		rev  int64
		want string
	}{
		{10, 4, "last_known"},
		{20, 4, "unknown"},
		{40, 4, "unknown"},
		{50, 4, "last_known"},
		{70, 4, "last_known"},
		{20, 1, "last_known"},
	}
	for _, tc := range tcs {
		state := one(t, history, tc.min, tc.rev)
		at := epoch.Add(time.Duration(tc.min) * time.Minute)
		got := WithCoverage(state, CoverageAt(history, at, tc.rev))
		if got.Provenance != tc.want || tc.want == "unknown" && (len(got.Configuration) != 0 || len(got.Evidence) < 2) {
			t.Errorf("scenario %+v produced %+v", tc, got)
		}
	}
}

func TestResourceRecordingGapDoesNotAffectOtherResources(t *testing.T) {
	rds := bucket
	rds.Type, rds.ID = "AWS::RDS::DBInstance", "database"
	history := []domain.Record{
		observation(bucket, 0, 1, "bucket", `{}`, domain.Configuration),
		observation(rds, 0, 1, "rds", `{}`, domain.Configuration),
		coverage(15, 2, "resource_not_recorded", &rds),
	}
	at := epoch.Add(20 * time.Minute)
	items := CoverageAt(history, at, 2)
	for _, state := range Replay(history, at, 2) {
		got := WithCoverage(state, items)
		if (got.Provenance == "unknown") != (state.Key == rds) {
			t.Fatalf("resource-local coverage escaped scope: %+v", got)
		}
	}
}
