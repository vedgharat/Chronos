package integration

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"chronos/db"
	"chronos/internal/analysis"
	"chronos/internal/domain"
	"chronos/internal/ingestion"
	"chronos/internal/persistence"
	"chronos/internal/persistence/queries"
	"chronos/internal/temporal"
	"chronos/internal/topology"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

const testImage = "postgres:18.7-bookworm@sha256:e742a2668255221388004f3a42b6150a2103f5054ab3a4a93ae9e4f01e551c35"

func testDatabase(t testing.TB) *persistence.Store {
	t.Helper()
	store := isolatedDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	require(t, store.Migrate(ctx))
	return store
}

func isolatedDatabase(t testing.TB) *persistence.Store {
	t.Helper()
	dsn := os.Getenv("CHRONOS_TEST_DATABASE_URL")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if dsn == "" {
		if os.Getenv("CHRONOS_TESTCONTAINERS") != "1" {
			t.Skip("set CHRONOS_TEST_DATABASE_URL for PostgreSQL or CHRONOS_TESTCONTAINERS=1 for a local container")
		}
		container, err := postgres.Run(ctx, testImage, postgres.WithDatabase("chronos"),
			postgres.WithUsername("chronos"), postgres.WithPassword("local-integration-test"),
			postgres.BasicWaitStrategies())
		testcontainers.CleanupContainer(t, container)
		require(t, err)
		dsn, err = container.ConnectionString(ctx, "sslmode=disable")
		require(t, err)
	}
	admin, err := persistence.Open(ctx, dsn)
	require(t, err)
	t.Cleanup(admin.Pool.Close)

	var entropy [8]byte
	rand.Read(entropy[:])
	db := "chronos_test_" + hex.EncodeToString(entropy[:])
	identifier := pgx.Identifier{db}.Sanitize()
	_, err = admin.Pool.Exec(ctx, "CREATE DATABASE "+identifier)
	require(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := admin.Pool.Exec(ctx, "DROP DATABASE "+identifier); err != nil {
			t.Errorf("drop isolated database: %v", err)
		}
	})

	config := admin.Pool.Config()
	config.ConnConfig.Database = db
	pool, err := pgxpool.NewWithConfig(ctx, config)
	require(t, err)
	t.Cleanup(pool.Close)
	return &persistence.Store{Pool: pool, Q: queries.New(pool)}
}

func require(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func workspace(t testing.TB, store *persistence.Store, ws string) {
	t.Helper()
	require(t, store.EnsureWorkspace(context.Background(), ws, ws, false))
}

func queuedArtifact(t testing.TB, store *persistence.Store, ws, id string, raw []byte) {
	t.Helper()
	digest := sha256.Sum256(raw)
	_, err := store.Pool.Exec(context.Background(), `INSERT INTO artifacts
		(workspace,id,locator,sha256,size_bytes,encoding,submitter) VALUES($1,$2,$3,$4,$5,'identity','integration')`,
		ws, id, id+".json", hex.EncodeToString(digest[:]), len(raw))
	require(t, err)
}

func iterator(rows []persistence.IntakeRow) func() (persistence.IntakeRow, error) {
	offset := 0
	return func() (persistence.IntakeRow, error) {
		if offset == len(rows) {
			return persistence.IntakeRow{}, io.EOF
		}
		item := rows[offset]
		offset++
		return item, nil
	}
}

func normalize(t testing.TB, raw []byte) []persistence.IntakeRow {
	t.Helper()
	items := make([]persistence.IntakeRow, 0)
	require(t, ingestion.Parse(context.Background(), bytes.NewReader(raw), "identity", func(item ingestion.Item) error {
		items = append(items, persistence.IntakeRow{
			Record: item.Record, Locator: item.Locator, Disposition: item.Disposition, Reason: item.Reason,
		})
		return nil
	}))
	return items
}

func fixture(t testing.TB, id string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "fixtures", id+".json"))
	require(t, err)
	return raw
}

func importFixture(t *testing.T, store *persistence.Store, ws, id string) persistence.Artifact {
	t.Helper()
	raw := fixture(t, id)
	queuedArtifact(t, store, ws, id, raw)
	require(t, store.CommitImport(context.Background(), ws, id, iterator(normalize(t, raw))))
	artifact, err := store.Artifact(context.Background(), ws, id)
	require(t, err)
	return artifact
}

func selected(t testing.TB, store *persistence.Store, ws string, sel domain.Selection, key *domain.ResourceKey) domain.Snapshot {
	t.Helper()
	resource := ""
	if key != nil {
		resource = key.Key()
	}
	result, err := store.Snapshot(context.Background(), ws, sel, "", resource, 1000)
	require(t, err)
	return result
}

func single(t *testing.T, result domain.Snapshot) domain.ResourceState {
	t.Helper()
	if len(result.Resources) != 1 {
		t.Fatalf("expected a single resource, got %d", len(result.Resources))
	}
	return result.Resources[0]
}

var date = time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)

func at(hour, minute int) time.Time {
	return date.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute)
}

func awsKey(typ, id string) domain.ResourceKey {
	return domain.ResourceKey{Provider: "aws", Account: "111122223333", Region: "us-east-1", Type: typ, ID: id}
}

func TestChronosFixturePipelineAndBitemporalRevisions(t *testing.T) {
	store := testDatabase(t)
	ctx := context.Background()
	require(t, store.Migrate(ctx)) // Reapplying after a fresh migrate changes no schema.
	workspace(t, store, "synthetic")
	workspace(t, store, "isolated")

	base := importFixture(t, store, "synthetic", "01-base-config")
	trail := importFixture(t, store, "synthetic", "02-cloudtrail")
	if base.Revision == nil || *base.Revision != 1 || base.Summary == nil || base.Summary.Accepted < 10 ||
		trail.Revision == nil || *trail.Revision != 2 || trail.Summary == nil || trail.Summary.Accepted < 1 {
		t.Fatalf("unexpected import reports: %+v %+v", base, trail)
	}
	revisions, err := store.Revisions(ctx, "synthetic", 0, 10)
	require(t, err)
	if len(revisions) != 2 || revisions[0].KnownBy == nil || revisions[1].KnownBy == nil {
		t.Fatalf("missing committed clock bounds: %+v", revisions)
	}
	early := *revisions[0].KnownBy
	bucket := awsKey("AWS::S3::Bucket", "chronos-synthetic-evidence")
	before := single(t, selected(t, store, "synthetic", domain.Selection{At: at(10, 0), KnownAt: &early}, &bucket))
	if before.Provenance != "last_known" || !before.ObservedAt.Equal(at(9, 0)) {
		t.Fatalf("incorrect pre-late observation: %+v", before)
	}

	late := importFixture(t, store, "synthetic", "03-late-config")
	if late.Revision == nil || *late.Revision != 3 || late.Summary.Accepted != 1 {
		t.Fatalf("unexpected late import: %+v", late)
	}
	newView := single(t, selected(t, store, "synthetic", domain.Selection{At: at(10, 0)}, &bucket))
	oldView := single(t, selected(t, store, "synthetic", domain.Selection{At: at(10, 0), KnownAt: &early}, &bucket))
	if newView.Provenance != "observed" || !newView.ObservedAt.Equal(at(10, 0)) ||
		oldView.Provenance != before.Provenance || !oldView.ObservedAt.Equal(before.ObservedAt) ||
		newView.Evidence[0].ArtifactID != late.ID {
		t.Fatalf("inconsistent knowledge views: before %+v, new %+v, pinned %+v", before, newView, oldView)
	}

	delta := analysis.Compare(selected(t, store, "synthetic", domain.Selection{At: at(9, 0)}, &bucket),
		selected(t, store, "synthetic", domain.Selection{At: at(11, 0)}, &bucket))
	if len(delta.Changes) != 1 || len(delta.Changes[0].Supplementary) == 0 {
		t.Fatalf("configuration regression missing: %+v", delta)
	}
	var risk bool
	for _, f := range delta.Changes[0].Findings {
		risk = risk || f.RuleID == "s3-public-access-block" && f.Kind == "new" && f.After == "fail"
	}
	if !risk {
		t.Fatalf("expected recorded protection finding: %+v", delta.Changes[0].Findings)
	}

	regression := single(t, selected(t, store, "synthetic", domain.Selection{At: at(11, 0)}, &bucket))
	audit, err := store.Events(ctx, "synthetic", 3, persistence.EventFilter{From: at(9, 0), To: at(11, 0), Kind: "audit"}, 100)
	require(t, err)
	associated := analysis.Correlate(regression, audit)
	if len(associated) == 0 || associated[0].Category != "direct" {
		t.Fatalf("source-related CloudTrail event unavailable: %+v", associated)
	}

	graph := topology.Build(selected(t, store, "synthetic", domain.Selection{At: at(9, 0)}, nil), 100)
	if len(graph.Edges) < 4 || len(graph.Edges[0].Evidence) < 1 {
		t.Fatalf("historical topology unavailable: %+v", graph)
	}
	identity := awsKey("AWS::S3::Bucket", "chronos-synthetic-rehydration")
	created := single(t, selected(t, store, "synthetic", domain.Selection{At: at(9, 0)}, &identity))
	deleted := single(t, selected(t, store, "synthetic", domain.Selection{At: at(11, 30)}, &identity))
	recreated := single(t, selected(t, store, "synthetic", domain.Selection{At: at(12, 30)}, &identity))
	if deleted.Status != "deleted" || recreated.Status != "present" || created.Lifecycle == recreated.Lifecycle {
		t.Fatalf("incorrect lifecycle: %+v %+v %+v", created, deleted, recreated)
	}

	conflict := importFixture(t, store, "synthetic", "04-conflict-config")
	if conflict.Summary.Duplicate != 1 || conflict.Summary.Conflicting != 1 {
		t.Fatalf("unexpected conflict classification: %+v", conflict.Summary)
	}
	sg := awsKey("AWS::EC2::SecurityGroup", "sg-054138c0958d2273d")
	contradicted := single(t, selected(t, store, "synthetic", domain.Selection{At: at(9, 0)}, &sg))
	if contradicted.Status != "unknown" || contradicted.Provenance != "conflicting" || len(contradicted.Evidence) < 2 {
		t.Fatalf("conflict disappeared from projection: %+v", contradicted)
	}
	pinned := single(t, selected(t, store, "synthetic", domain.Selection{At: at(9, 0), Revision: base.Revision}, &sg))
	if pinned.Provenance != "observed" || pinned.Status != "present" {
		t.Fatalf("conflict leaked into prior knowledge: %+v", pinned)
	}
	importFixture(t, store, "synthetic", "05-recorder-stopped")
	importFixture(t, store, "synthetic", "06-recorder-resumed")
	unrecorded := awsKey("AWS::EC2::Instance", "i-0bcda81680c0e9dc3")
	missing := single(t, selected(t, store, "synthetic", domain.Selection{At: at(10, 35)}, &unrecorded))
	if missing.Status != "unknown" || len(missing.Configuration) != 0 || len(missing.Evidence) != 1 {
		t.Fatalf("unrecorded resource was not represented as evidence-backed unknown: %+v", missing)
	}
	gap := selected(t, store, "synthetic", domain.Selection{At: at(11, 45)}, &bucket)
	uncertain := single(t, gap)
	if uncertain.Provenance != "unknown" || len(uncertain.Configuration) != 0 || len(gap.Coverage) == 0 {
		t.Fatalf("recording gap concealed: %+v", gap)
	}
	if findings := analysis.Findings(gap); len(findings) != 2 || findings[0].Outcome != "unknown" || findings[1].Outcome != "unknown" {
		t.Fatalf("coverage gap produced confident rules: %+v", findings)
	}
	if _, err := store.Artifact(ctx, "isolated", base.ID); !errors.Is(err, persistence.ErrNotFound) {
		t.Fatalf("cross-workspace artifact lookup: %v", err)
	}
	if snapshot := selected(t, store, "isolated", domain.Selection{At: at(11, 45)}, nil); snapshot.Revision != 0 || len(snapshot.Resources) != 0 {
		t.Fatalf("cross-workspace state leaked: %+v", snapshot)
	}

	_, err = store.Pool.Exec(ctx, `INSERT INTO resource_versions SELECT * FROM resource_versions LIMIT 1`)
	var pgerr *pgconn.PgError
	if !errors.As(err, &pgerr) || pgerr.Code != "23P01" {
		t.Fatalf("temporal exclusion constraint failed: %v", err)
	}
}

func TestCoverageConflictRetainsItsKnowledgeBoundary(t *testing.T) {
	store := testDatabase(t)
	ctx := context.Background()
	ws := "coverage"
	workspace(t, store, ws)
	rows := []persistence.IntakeRow{{
		Disposition: ingestion.Accepted, Locator: "/0",
		Record: domain.Record{Kind: domain.Coverage, Source: "aws-config", Provider: "aws", Account: "111122223333",
			Region: "us-east-1", Status: "recording", ObservedAt: at(8, 30), SourceID: "recorder-capture", Fingerprint: "first"},
	}}
	queuedArtifact(t, store, ws, "first", []byte("first"))
	require(t, store.CommitImport(ctx, ws, "first", iterator(rows)))
	rows[0].Record.ObservedAt = at(8, 40)
	rows[0].Record.Fingerprint = "second"
	queuedArtifact(t, store, ws, "second", []byte("second"))
	require(t, store.CommitImport(ctx, ws, "second", iterator(rows)))
	earliest := int64(1)
	before := selected(t, store, ws, domain.Selection{At: at(8, 35), Revision: &earliest}, nil)
	after := selected(t, store, ws, domain.Selection{At: at(8, 35)}, nil)
	if len(before.Coverage) != 1 || len(after.Coverage) != 1 ||
		before.Coverage[0].Status != "recording" || after.Coverage[0].Status != "conflicting" {
		t.Fatalf("recorder identity conflicts were dropped or leaked across revisions: before=%+v after=%+v", before.Coverage, after.Coverage)
	}
}

func TestScopedCoverageMigrationPreservesPriorKnowledge(t *testing.T) {
	store := isolatedDatabase(t)
	ctx := context.Background()
	files, err := fs.Sub(db.Migrations, "migrations")
	require(t, err)
	database := stdlib.OpenDBFromPool(store.Pool)
	t.Cleanup(func() { _ = database.Close() })
	provider, err := goose.NewProvider(goose.DialectPostgres, database, files)
	require(t, err)
	_, err = provider.UpTo(ctx, 1)
	require(t, err)
	ws, id := "migration", "prior-artifact"
	workspace(t, store, ws)
	queuedArtifact(t, store, ws, id, []byte(id))
	key := awsKey("AWS::EC2::Instance", "i-0bcda81680c0e9dc3")
	r := domain.Record{
		ID: "legacy-record", Kind: domain.Coverage, Provider: "aws", Source: "aws-config", SourceID: "source",
		Account: key.Account, Region: key.Region, Status: "resource_not_recorded", Revision: 1, ObservedAt: at(9, 0),
		Resources: []domain.ResourceKey{key}, Evidence: domain.Ref{ArtifactID: id, Locator: "/0"},
	}
	_, err = store.Pool.Exec(ctx, `INSERT INTO knowledge_revisions(workspace,revision,ingested_at) VALUES($1,1,clock_timestamp())`, ws)
	require(t, err)
	_, err = store.Pool.Exec(ctx, `INSERT INTO evidence_records
		(workspace,id,provider,source,source_id,account,region,kind,observed_at,revision,resource_key,resource_keys,fingerprint,artifact_id,body)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,1,'',$10,'first',$11,$12)`, ws, r.ID, r.Provider, r.Source, r.SourceID, r.Account, r.Region, string(r.Kind), r.ObservedAt, []string{key.Key()}, id, r)
	require(t, err)
	_, err = store.Pool.Exec(ctx, `UPDATE workspaces SET revision=1 WHERE id=$1`, ws)
	require(t, err)
	require(t, store.Migrate(ctx))
	future := single(t, selected(t, store, ws, domain.Selection{At: at(9, 5)}, &key))
	if future.Status != "unknown" || len(future.Evidence) != 1 || future.Evidence[0] != r.Evidence {
		t.Fatalf("known coverage did not survive migration: %+v", future)
	}
	older := int64(0)
	prior := selected(t, store, ws, domain.Selection{At: at(9, 5), Revision: &older}, &key)
	if len(prior.Resources) != 0 {
		t.Fatalf("migration exposed identity in earlier knowledge: %+v", prior)
	}
}

func TestPersistedProjectionAgreesWithReplay(t *testing.T) {
	store := testDatabase(t)
	ctx := context.Background()
	workspace(t, store, "differential")
	r := newSynthetic(175, 12)
	for batch := range 7 {
		id := fmt.Sprintf("differential-%d", batch)
		rows := r[batch*25 : (batch+1)*25]
		queuedArtifact(t, store, "differential", id, []byte(id))
		require(t, store.CommitImport(ctx, "differential", id, iterator(rows)))
	}
	for _, revision := range []int64{1, 3, 5, 7} {
		records, err := store.Events(ctx, "differential", revision, persistence.EventFilter{From: at(0, 0), To: at(23, 59)}, 200)
		require(t, err)
		for minute := 52; minute <= 120; minute += 2 {
			instant := at(8, 0).Add(time.Duration(minute) * time.Minute)
			want := temporal.Replay(records, instant, revision)
			for i := range want {
				want[i].ID = want[i].Key.Key()
			}
			got := selected(t, store, "differential", domain.Selection{At: instant, Revision: &revision}, nil).Resources
			a, err := json.Marshal(want)
			require(t, err)
			b, err := json.Marshal(got)
			require(t, err)
			if !bytes.Equal(a, b) {
				for i := range min(len(want), len(got)) {
					if !equalState(want[i], got[i]) {
						t.Fatalf("revision=%d instant=%s mismatched state\nwant %+v\ngot %+v", revision, instant, want[i], got[i])
					}
				}
				t.Fatalf("revision=%d instant=%s mismatched lengths %d %d", revision, instant, len(want), len(got))
			}
		}
	}
}

func equalState(a, b domain.ResourceState) bool {
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return bytes.Equal(left, right)
}

func newSynthetic(count, resources int) []persistence.IntakeRow {
	return syntheticBatch(count, resources, 0)
}

func syntheticBatch(count, resources, firstResource int) []persistence.IntakeRow {
	r := make([]persistence.IntakeRow, 0, count)
	for i := range count {
		key := awsKey("AWS::EC2::VPC", fmt.Sprintf("vpc-%017x", firstResource+i%resources))
		point := (i / resources * 17) % 53
		sourceID := fmt.Sprintf("%s/%d", key.ID, i/resources)
		raw := json.RawMessage(fmt.Sprintf(`{"state":"available","enableDnsHostnames":%t,"value":%d}`, i%2 == 0, i%31))
		kind := domain.Configuration
		if i%29 == 0 {
			kind, raw = domain.Deletion, nil
		}
		record := domain.Record{
			Provider: "aws", Source: "aws-config", SourceID: sourceID, Account: key.Account, Region: key.Region,
			Kind: kind, Operation: string(kind), ObservedAt: at(9, 0).Add(time.Duration(point)*time.Minute + time.Duration(i/resources/53)*time.Millisecond),
			Resources: []domain.ResourceKey{key}, Configuration: raw, Relationships: []domain.Relation{},
			Fingerprint: fmt.Sprint(i), SchemaVersion: "1.3", AdapterVersion: "1",
		}
		r = append(r, persistence.IntakeRow{Record: record, Disposition: "accepted", Locator: fmt.Sprintf("/configurationItems/%d", i)})
	}
	return r
}

func waitUntil(ctx context.Context, check func() (bool, error)) error {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		ok, err := check()
		if err != nil || ok {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func waiter(ctx context.Context, store *persistence.Store) (bool, error) {
	var blocked bool
	err := store.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity
		WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE '%FROM workspaces%FOR UPDATE%')`).Scan(&blocked)
	return blocked, err
}

func TestConcurrentPublicationAndRollback(t *testing.T) {
	store := testDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	workspace(t, store, "concurrency")
	ws := "concurrency"
	data := newSynthetic(3, 3)
	for _, name := range []string{"first", "second", "retry"} {
		queuedArtifact(t, store, ws, name, []byte(name))
	}
	entered, release := make(chan struct{}), make(chan struct{})
	releaseFirst := sync.OnceFunc(func() { close(release) })
	defer releaseFirst()
	first, second := make(chan error, 1), make(chan error, 1)
	consume := iterator(data[:1])
	go func() {
		initial := true
		first <- store.CommitImport(ctx, ws, "first", func() (persistence.IntakeRow, error) {
			if initial {
				initial = false
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
					return persistence.IntakeRow{}, ctx.Err()
				}
			}
			return consume()
		})
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	go func() { second <- store.CommitImport(ctx, ws, "second", iterator(data[1:2])) }()
	require(t, waitUntil(ctx, func() (bool, error) { return waiter(ctx, store) }))
	if view := selected(t, store, ws, domain.Selection{At: at(12, 0)}, nil); view.Revision != 0 || len(view.Resources) != 0 {
		t.Fatalf("reader saw uncommitted changes: %+v", view)
	}
	releaseFirst()
	require(t, <-first)
	require(t, <-second)
	a, err := store.Artifact(ctx, ws, "first")
	require(t, err)
	b, err := store.Artifact(ctx, ws, "second")
	require(t, err)
	if a.Revision == nil || b.Revision == nil || *a.Revision != 1 || *b.Revision != 2 {
		t.Fatalf("revision order did not follow serialized publication: %+v %+v", a, b)
	}
	revisions, err := store.Revisions(ctx, ws, 0, 4)
	require(t, err)
	if len(revisions) != 2 || revisions[0].KnownBy == nil || revisions[1].KnownBy == nil ||
		revisions[0].KnownBy.Before(*revisions[1].KnownBy) {
		t.Fatalf("wall-clock publication bounds out of order: %+v", revisions)
	}

	fail := errors.New("synthetic row source interruption")
	send := true
	err = store.CommitImport(ctx, ws, "retry", func() (persistence.IntakeRow, error) {
		if send {
			send = false
			return data[2], nil
		}
		return persistence.IntakeRow{}, fail
	})
	if err == nil {
		t.Fatalf("expected rollback after row source error: %v", err)
	}
	if view := selected(t, store, ws, domain.Selection{At: at(12, 0)}, nil); view.Revision != 2 || len(view.Resources) != 2 {
		t.Fatalf("retry rollback leaked state: %+v", view)
	}
	require(t, store.CommitImport(ctx, ws, "retry", iterator(data[2:])))
	require(t, store.CommitImport(ctx, ws, "retry", iterator(data[2:]))) // At-least-once retry.
	revisions, err = store.Revisions(ctx, ws, 0, 5)
	require(t, err)
	got := make([]int64, 0, len(revisions))
	for _, r := range revisions {
		got = append(got, r.Revision)
	}
	if !slices.Equal(got, []int64{3, 2, 1}) {
		t.Fatalf("retry allocated duplicate or skipped revisions: %+v", got)
	}
}
