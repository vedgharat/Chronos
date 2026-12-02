package temporal

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
	"time"

	"chronos/internal/domain"
)

var (
	epoch  = time.Date(2026, 1, 15, 8, 0, 0, 0, time.UTC)
	bucket = domain.ResourceKey{Provider: "aws", Account: "111122223333", Region: "us-east-1", Type: "AWS::S3::Bucket", ID: "chronos-training"}
)

func observation(key domain.ResourceKey, minute int, revision int64, id, value string, kind domain.Kind) domain.Record {
	return domain.Record{
		Provider: key.Provider, Source: "aws-config", Account: key.Account, Region: key.Region,
		ID: id + "-" + value, SourceID: id, Kind: kind, ObservedAt: epoch.Add(time.Duration(minute) * time.Minute),
		Revision: revision, Resources: []domain.ResourceKey{key},
		Configuration: json.RawMessage(value), Relationships: []domain.Relation{},
		Evidence: domain.Ref{ArtifactID: id, Locator: value},
	}
}

func one(t *testing.T, records []domain.Record, minute int, revision int64) domain.ResourceState {
	t.Helper()
	items := Replay(records, epoch.Add(time.Duration(minute)*time.Minute), revision)
	if len(items) != 1 {
		t.Fatalf("expected one known identity, got %v", items)
	}
	return items[0]
}

func TestObservationTimeAndKnowledgeAreIndependent(t *testing.T) {
	history := []domain.Record{
		observation(bucket, 10, 1, "a", `{"enabled":true}`, domain.Configuration),
		observation(bucket, 30, 2, "c", `{"enabled":true}`, domain.Configuration),
		observation(bucket, 20, 3, "b", `{"enabled":false}`, domain.Configuration),
	}

	if got := Replay(history, epoch, 0); len(got) != 0 {
		t.Fatalf("unknown revision leaked resource: %v", got)
	}
	if got := one(t, history, 0, 3); got.Status != "unknown" || got.Provenance != "unknown" || len(got.Configuration) != 0 {
		t.Fatalf("pre-observation absence fabricated: %+v", got)
	}
	if got := one(t, history, 20, 2); got.Provenance != "last_known" || string(got.Configuration) != `{"enabled":true}` {
		t.Fatalf("later evidence leaked into pinned knowledge: %+v", got)
	}
	if got := one(t, history, 20, 3); got.Provenance != "observed" || string(got.Configuration) != `{"enabled":false}` {
		t.Fatalf("late capture missing: %+v", got)
	}
}

func TestDeletionRecreationAndRepeatedTombstones(t *testing.T) {
	history := []domain.Record{
		observation(bucket, 10, 1, "a", `{}`, domain.Configuration),
		observation(bucket, 20, 2, "b", "", domain.Deletion),
		observation(bucket, 30, 3, "c", "", domain.Deletion),
		observation(bucket, 40, 4, "d", `{}`, domain.Configuration),
	}
	before := one(t, history, 10, 4)
	deleted := one(t, history, 20, 4)
	between := one(t, history, 35, 4)
	after := one(t, history, 40, 4)
	if before.Status != "present" || deleted.Status != "deleted" || between.Provenance != "last_known" || after.Status != "present" || before.Lifecycle == "" || after.Lifecycle == "" || before.Lifecycle == after.Lifecycle || deleted.Lifecycle != before.Lifecycle || between.Lifecycle != before.Lifecycle {
		t.Fatalf("bad lifecycle before=%+v deleted=%+v between=%+v after=%+v", before, deleted, between, after)
	}
}

func TestCompetingObservationsAndSourceIDConflicts(t *testing.T) {
	history := []domain.Record{
		observation(bucket, 10, 1, "a", `{"a":0}`, domain.Configuration),
		observation(bucket, 10, 2, "b", `{"a":1}`, domain.Configuration),
		observation(bucket, 30, 3, "c", `{"a":1}`, domain.Configuration),
		observation(bucket, 40, 4, "c", `{"a":2}`, domain.Configuration),
	}
	for _, tc := range []struct {
		minute int
		rev    int64
		refs   int
	}{{10, 2, 2}, {31, 4, 2}} {
		got := one(t, history, tc.minute, tc.rev)
		if got.Provenance != "conflicting" || got.Status != "unknown" || len(got.Configuration) != 0 || len(got.Evidence) != tc.refs {
			t.Fatalf("%+v produced %+v", tc, got)
		}
	}
	if got := one(t, history, 31, 3); got.Provenance != "last_known" {
		t.Fatalf("revision mismatch: %+v", got)
	}
}

func TestOnlyConfigChangesState(t *testing.T) {
	event := observation(bucket, 20, 2, "audit", `{"a":2}`, domain.Audit)
	event.Outcome = "failed"
	unsupported := observation(bucket, 30, 3, "other", `{"a":3}`, domain.Unsupported)
	history := []domain.Record{observation(bucket, 10, 1, "before", `{"a":1}`, domain.Configuration), event, unsupported}
	if got := one(t, history, 40, 3); string(got.Configuration) != `{"a":1}` || got.Provenance != "last_known" {
		t.Fatalf("audit or unsupported record changed configuration: %+v", got)
	}
}

func TestSameConfigurationCombinesEvidenceAndPreservesKnownEmptyRelationships(t *testing.T) {
	left := observation(bucket, 10, 1, "a", `{"a":1.0,"b":[]}`, domain.Configuration)
	right := observation(bucket, 10, 2, "b", `{ "b": [], "a": 1 }`, domain.Configuration)
	got := one(t, []domain.Record{right, left}, 10, 2)
	if got.Provenance != "observed" || len(got.Evidence) != 2 || got.Relationships == nil {
		t.Fatalf("equivalent snapshots did not combine: %+v", got)
	}
}

func randomHistory(seed uint64, count, resources int) []domain.Record {
	rng := rand.New(rand.NewPCG(seed, seed+1))
	records := make([]domain.Record, 0, count)
	for i := range count {
		key := bucket
		key.ID = fmt.Sprintf("bucket-%04d", rng.IntN(resources))
		minute := rng.IntN(100)
		sourceID := fmt.Sprintf("%s-%d", key.ID, rng.IntN(count*2))
		kind := []domain.Kind{domain.Configuration, domain.Configuration, domain.Deletion, domain.Audit, domain.Unsupported}[rng.IntN(5)]
		value := `{"n":` + fmt.Sprint(rng.IntN(5)) + "}"
		if kind == domain.Deletion {
			value = ""
		}
		record := observation(key, minute, int64(i/5+1), sourceID, value, kind)
		record.Fingerprint = fmt.Sprintf("%s/%d/%s", kind, minute, value)
		records = append(records, record)
	}
	rng.Shuffle(len(records), func(i, j int) { records[i], records[j] = records[j], records[i] })
	return records
}

func TestMaterializationMatchesReferenceAcrossRevisions(t *testing.T) {
	for seed := uint64(0); seed < 20; seed++ {
		history := randomHistory(seed, 125, 7)
		for _, revision := range []int64{0, 1, 6, 10, 15, 25} {
			var eligible []domain.Record
			for _, record := range history {
				if record.Revision <= revision {
					eligible = append(eligible, record)
				}
			}
			versions := Project(eligible)
			for minute := -1; minute <= 101; minute++ {
				for _, delta := range []time.Duration{0, time.Microsecond} {
					at := epoch.Add(time.Duration(minute)*time.Minute + delta)
					want, have := Replay(history, at, revision), read(versions, at)
					if !reflect.DeepEqual(want, have) {
						t.Fatalf("seed=%d rev=%d at=%s\nwant %#v\nhave %#v", seed, revision, at, want, have)
					}
				}
			}
		}
	}
}

func read(versions []Version, at time.Time) []domain.ResourceState {
	states := make([]domain.ResourceState, 0)
	for _, version := range versions {
		if !at.Before(version.From) && (version.Until == nil || at.Before(*version.Until)) {
			states = append(states, At(version.State, at))
		}
	}
	return states
}

func TestProjectionIsIndependentOfInputOrder(t *testing.T) {
	history := randomHistory(13, 115, 5)
	first := Project(history)
	slices.Reverse(history)
	second := Project(history)
	if !reflect.DeepEqual(first, second) {
		t.Fatal("projection changed under reordering")
	}
}

func BenchmarkReferenceAndMaterialized(b *testing.B) {
	history := randomHistory(1234, 10000, 400)
	b.Run("reference", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			Replay(history, epoch.Add(time.Duration(i%100)*time.Minute), 2000)
		}
	})
	b.Run("materialized", func(b *testing.B) {
		versions := Project(history)
		b.ResetTimer()
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			read(versions, epoch.Add(time.Duration(i%100)*time.Minute))
		}
	})
	b.Run("project", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			Project(history)
		}
	})
}
