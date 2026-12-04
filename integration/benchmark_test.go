package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"chronos/internal/analysis"
	"chronos/internal/domain"
	"chronos/internal/jobs"
	"chronos/internal/persistence"
	"chronos/internal/storage"

	"github.com/jackc/pgx/v5"
)

func BenchmarkPostgres(b *testing.B) {
	store := testDatabase(b)
	ctx := context.Background()
	count := 1000
	if setting := os.Getenv("CHRONOS_BENCH_OBSERVATIONS"); setting != "" {
		n, err := strconv.Atoi(setting)
		if err != nil || n < 1000 || n > 100000 {
			b.Fatal("CHRONOS_BENCH_OBSERVATIONS must be between 1000 and 100000")
		}
		count = n
	}
	resources := min(count/10, 400)
	rows := newSynthetic(count, resources)
	workspace(b, store, "query")
	before := databaseBytes(b, store)
	batchSize := min(count/4, 25000)
	for offset := 0; offset < count; offset += batchSize {
		benchPublish(b, store, "query", fmt.Sprintf("data-%d", offset), rows[offset:min(offset+batchSize, count)])
	}
	after := databaseBytes(b, store)
	var server string
	require(b, store.Pool.QueryRow(ctx, "SHOW server_version").Scan(&server))
	b.Logf("PostgreSQL %s, %d observations, %d resources, durable database delta %d bytes", server, count, resources, after-before)
	require(b, store.Pool.Ping(ctx))

	b.Run("publish", func(b *testing.B) {
		counter := 0
		for b.Loop() {
			ws := fmt.Sprintf("publish-%d", counter)
			workspace(b, store, ws)
			benchPublish(b, store, ws, "new", rows)
			counter++
		}
		b.ReportMetric(float64(count*b.N)/b.Elapsed().Seconds(), "observations/s")
	})
	b.Run("evidence_pipeline", func(b *testing.B) {
		benchmarkEvidencePipeline(b, store, rows[:min(count, 10000)])
	})
	b.Run("deduplicate", func(b *testing.B) {
		counter := 0
		for b.Loop() {
			benchPublish(b, store, "query", fmt.Sprintf("duplicate-%d", counter), rows)
			counter++
		}
		b.ReportMetric(float64(count*b.N)/b.Elapsed().Seconds(), "observations/s")
	})

	instant := at(9, 20)
	fixedRevision := int64(2)
	var knownAt time.Time
	require(b, store.Pool.QueryRow(ctx, `SELECT known_by FROM knowledge_revisions WHERE workspace='query' AND revision=$1`, fixedRevision).Scan(&knownAt))
	b.Run("point_in_time", func(b *testing.B) {
		timed(b, func() {
			result := selected(b, store, "query", domain.Selection{At: instant}, nil)
			if len(result.Resources) != resources {
				b.Fatalf("expected %d resources, got %d", resources, len(result.Resources))
			}
		})
	})
	b.Run("knowledge_time", func(b *testing.B) {
		timed(b, func() {
			result := selected(b, store, "query", domain.Selection{At: instant, KnownAt: &knownAt}, nil)
			if result.Revision < fixedRevision || len(result.Resources) != resources {
				b.Fatalf("earlier knowledge query returned revision=%d resources=%d", result.Revision, len(result.Resources))
			}
		})
	})
	b.Run("compare_states", func(b *testing.B) {
		timed(b, func() {
			first := selected(b, store, "query", domain.Selection{At: at(9, 0), Revision: &fixedRevision}, nil)
			second := selected(b, store, "query", domain.Selection{At: at(9, 50)}, nil)
			if len(analysis.Compare(first, second).Changes) == 0 {
				b.Fatal("benchmark generated no differences")
			}
		})
	})
	b.Run("late_reprojection", func(b *testing.B) {
		counter := 0
		timed(b, func() {
			row := rows[1]
			row.Record.ObservedAt = at(8, 59).Add(-time.Duration(counter) * time.Microsecond)
			row.Record.SourceID = fmt.Sprintf("late-state-%d", counter)
			row.Record.Fingerprint = row.Record.SourceID
			benchPublish(b, store, "query", row.Record.SourceID, []persistence.IntakeRow{row})
			counter++
		})
	})

	if os.Getenv("CHRONOS_BENCH_EXPLAIN") == "1" {
		explainHistoricalRead(b, store, instant, fixedRevision, rows[1].Record.Resources[0])
		explainApplicationPhases(b, store, instant, fixedRevision)
	}
}

func BenchmarkPostgresMillion(b *testing.B) {
	if os.Getenv("CHRONOS_BENCH_MILLION") != "1" {
		b.Skip("set CHRONOS_BENCH_MILLION=1 to run the million-observation workload")
	}
	const (
		ws                = "scale"
		batches           = 40
		batchSize         = 25000
		resourcesPerBatch = 100
		pageSize          = 100
	)
	store := testDatabase(b)
	ctx := context.Background()
	workspace(b, store, ws)
	before := databaseBytes(b, store)
	start := time.Now()
	for batch := range batches {
		rows := syntheticBatch(batchSize, resourcesPerBatch, batch*resourcesPerBatch)
		benchPublish(b, store, ws, fmt.Sprintf("batch-%d", batch), rows)
	}
	loadTime := time.Since(start)
	var observations, resources int
	require(b, store.Pool.QueryRow(ctx, `SELECT count(*) FROM evidence_records WHERE workspace=$1`, ws).Scan(&observations))
	require(b, store.Pool.QueryRow(ctx, `SELECT count(*) FROM resource_identities WHERE workspace=$1`, ws).Scan(&resources))
	if observations != batches*batchSize || resources != batches*resourcesPerBatch {
		b.Fatalf("unexpected workload size: %d observations across %d resources", observations, resources)
	}
	b.Logf("loaded %d observations across %d resources in %s (%.0f observations/s), database grew by %d bytes",
		observations, resources, loadTime, float64(observations)/loadTime.Seconds(), databaseBytes(b, store)-before)

	earlier := int64(batches / 2)
	latest := int64(batches)
	var cutoff time.Time
	require(b, store.Pool.QueryRow(ctx, `SELECT known_by FROM knowledge_revisions WHERE workspace=$1 AND revision=$2`, ws, earlier).Scan(&cutoff))
	snapshot := func(b *testing.B, selection domain.Selection, revision int64) domain.Snapshot {
		b.Helper()
		result, err := store.Snapshot(ctx, ws, selection, "", "", pageSize)
		require(b, err)
		if result.Revision != revision || len(result.Resources) != pageSize {
			b.Fatalf("expected revision %d and %d resources, got revision %d and %d resources",
				revision, pageSize, result.Revision, len(result.Resources))
		}
		return result
	}
	b.Run("point_in_time", func(b *testing.B) {
		timed(b, func() { snapshot(b, domain.Selection{At: at(9, 20)}, latest) })
	})
	b.Run("knowledge_time", func(b *testing.B) {
		timed(b, func() { snapshot(b, domain.Selection{At: at(9, 20), KnownAt: &cutoff}, earlier) })
	})
	b.Run("compare_states", func(b *testing.B) {
		timed(b, func() {
			first := snapshot(b, domain.Selection{At: at(9, 0), Revision: &latest}, latest)
			second := snapshot(b, domain.Selection{At: at(9, 50), Revision: &latest}, latest)
			if len(analysis.Compare(first, second).Changes) == 0 {
				b.Fatal("benchmark generated no differences")
			}
		})
	})
	b.Run("late_reprojection", func(b *testing.B) {
		row := syntheticBatch(2, 2, 0)[1]
		instant := at(8, 59)
		key := row.Record.Resources[0]
		pinnedSelection := domain.Selection{At: instant, Revision: &latest}
		before := single(b, selected(b, store, ws, pinnedSelection, &key))
		if before.Status != "unknown" {
			b.Fatalf("expected an unknown state before any capture, got %s", before.Status)
		}
		counter := 0
		timed(b, func() {
			row.Record.ObservedAt = instant.Add(-time.Duration(counter) * time.Microsecond)
			row.Record.SourceID = fmt.Sprintf("late-scale-%d", counter)
			row.Record.Fingerprint = row.Record.SourceID
			benchPublish(b, store, ws, row.Record.SourceID, []persistence.IntakeRow{row})
			counter++
		})
		pinned := single(b, selected(b, store, ws, pinnedSelection, &key))
		current := selected(b, store, ws, domain.Selection{At: instant}, &key)
		updated := single(b, current)
		if !equalState(before, pinned) || updated.Status != "present" || !updated.ObservedAt.Equal(instant) || current.Revision != latest+int64(counter) {
			b.Fatalf("unexpected late publication state: pinned=%s current=%s observed=%s revision=%d",
				pinned.Status, updated.Status, updated.ObservedAt, current.Revision)
		}
	})
}

func benchmarkEvidencePipeline(b *testing.B, store *persistence.Store, rows []persistence.IntakeRow) {
	b.Helper()
	ctx := context.Background()
	root := b.TempDir()
	vault, err := storage.Open(filepath.Join(root, "evidence"))
	require(b, err)
	b.Cleanup(func() { _ = vault.Close() })
	queue, err := jobs.New(store, vault, nil, nil, root, true)
	require(b, err)
	require(b, queue.Client.Start(ctx))
	defer func() {
		wait, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		require(b, queue.Client.Stop(wait))
	}()
	raw := benchmarkConfigJSON(b, rows)
	counter := 0
	timed(b, func() {
		ws := fmt.Sprintf("evidence-%d", counter)
		workspace(b, store, ws)
		artifact, err := queue.Submit(ctx, ws, "benchmark", "synthetic.json", bytes.NewReader(raw))
		require(b, err)
		deadline, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		var accepted int
		require(b, waitUntil(deadline, func() (bool, error) {
			result, err := store.Artifact(deadline, ws, artifact.ID)
			if err != nil {
				return false, err
			}
			if result.Status == "failed" || result.Status == "cancelled" {
				return false, fmt.Errorf("benchmark artifact reached %s", result.Status)
			}
			if result.Summary != nil {
				accepted = result.Summary.Accepted
			}
			return result.Status == "completed", nil
		}))
		if accepted != len(rows) {
			b.Fatalf("benchmark normalized %d records, expected %d", accepted, len(rows))
		}
		counter++
	})
	b.ReportMetric(float64(len(rows)*b.N)/b.Elapsed().Seconds(), "observations/s")
}

func benchmarkConfigJSON(b *testing.B, rows []persistence.IntakeRow) []byte {
	b.Helper()
	var data bytes.Buffer
	data.WriteString("{\"configurationItems\":[")
	encoder := json.NewEncoder(&data)
	for i, item := range rows {
		if i > 0 {
			data.WriteByte(',')
		}
		r := item.Record
		key := r.Resources[0]
		status := "OK"
		if r.Kind == domain.Deletion {
			status = "ResourceDeleted"
		}
		require(b, encoder.Encode(map[string]any{
			"version": "1.3", "awsAccountId": key.Account, "awsRegion": key.Region,
			"resourceType": key.Type, "resourceId": key.ID, "configurationItemCaptureTime": r.ObservedAt,
			"configurationStateId": i + 1, "configurationItemStatus": status,
			"configuration": r.Configuration, "relationships": r.Relationships,
		}))
	}
	data.WriteString("]}")
	return data.Bytes()
}

func benchPublish(b *testing.B, store *persistence.Store, ws, id string, rows []persistence.IntakeRow) {
	b.Helper()
	queuedArtifact(b, store, ws, id, []byte(id))
	require(b, store.CommitImport(context.Background(), ws, id, iterator(rows)))
}

func timed(b *testing.B, operation func()) {
	b.Helper()
	samples := make([]time.Duration, 0, 4096)
	b.ReportAllocs()
	for b.Loop() {
		start := time.Now()
		operation()
		if len(samples) < cap(samples) {
			samples = append(samples, time.Since(start))
		}
	}
	slices.Sort(samples)
	b.ReportMetric(float64(samples[(len(samples)-1)*50/100].Nanoseconds()), "p50-ns/op")
	b.ReportMetric(float64(samples[(len(samples)-1)*95/100].Nanoseconds()), "p95-ns/op")
}

func databaseBytes(b *testing.B, store *persistence.Store) int64 {
	b.Helper()
	var size int64
	require(b, store.Pool.QueryRow(context.Background(), "SELECT pg_database_size(current_database())").Scan(&size))
	return size
}

func explainHistoricalRead(b *testing.B, store *persistence.Store, instant time.Time, revision int64, key domain.ResourceKey) {
	b.Helper()
	ctx := context.Background()
	_, err := store.Pool.Exec(ctx, "ANALYZE resource_versions")
	require(b, err)
	_, err = store.Pool.Exec(ctx, "ANALYZE resource_identities")
	require(b, err)
	for _, scope := range []struct{ label, key string }{{"workspace", ""}, {"resource", key.Key()}} {
		rows, err := store.Pool.Query(ctx, `EXPLAIN (ANALYZE, BUFFERS, MEMORY, FORMAT TEXT)
			SELECT v.state FROM resource_versions v JOIN resource_identities r
			ON (r.workspace,r.id)=(v.workspace,v.resource_key)
			WHERE v.workspace=$1 AND v.observed_during @> $2::timestamptz AND v.known_during @> $3::bigint
			AND ($4='' OR r.id=$4) ORDER BY r.id LIMIT 1000`, "query", instant, revision, scope.key)
		require(b, err)
		var plan []string
		for rows.Next() {
			var line string
			require(b, rows.Scan(&line))
			plan = append(plan, line)
		}
		rows.Close()
		require(b, rows.Err())
		b.Logf("%s point-in-time plan:\n%s", scope.label, strings.Join(plan, "\n"))
	}
}

func explainApplicationPhases(b *testing.B, store *persistence.Store, instant time.Time, revision int64) {
	b.Helper()
	ctx := context.Background()
	const sql = `SELECT v.state FROM resource_versions v JOIN resource_identities r
		ON (r.workspace,r.id)=(v.workspace,v.resource_key)
		WHERE v.workspace=$1 AND v.observed_during @> $2::timestamptz AND v.known_during @> $3::bigint
		AND r.id>$4 AND ($5='' OR r.id=$5) AND ($6='' OR r.account=$6)
		AND ($7='' OR r.region=$7) AND ($8='' OR r.resource_type=$8)
		ORDER BY r.id LIMIT $9`
	for _, phase := range []struct {
		label string
		op    func()
	}{
		{"resolve_revision", func() {
			got, err := store.Resolve(ctx, "query", domain.Selection{Revision: &revision})
			require(b, err)
			if got != revision {
				b.Fatalf("revision=%d", got)
			}
		}},
		{"recorder_evidence", func() {
			_, err := store.RecorderEvidence(ctx, "query", instant, revision, domain.Scope{})
			require(b, err)
		}},
		{"latest_snapshot", func() {
			_, err := store.Snapshot(ctx, "query", domain.Selection{At: instant}, "", "", 1000)
			require(b, err)
		}},
		{"pinned_snapshot", func() {
			_, err := store.Snapshot(ctx, "query", domain.Selection{At: instant, Revision: &revision}, "", "", 1000)
			require(b, err)
		}},
		{"prepared_range_read", func() {
			rows, err := store.Pool.Query(ctx, sql, "query", instant, revision, "", "", "", "", "", 1000)
			require(b, err)
			_, err = pgx.CollectRows(rows, pgx.RowTo[domain.ResourceState])
			require(b, err)
		}},
		{"custom_range_read", func() {
			rows, err := store.Pool.Query(ctx, sql, pgx.QueryExecModeExec, "query", instant, revision, "", "", "", "", "", 1000)
			require(b, err)
			_, err = pgx.CollectRows(rows, pgx.RowTo[domain.ResourceState])
			require(b, err)
		}},
	} {
		samples := make([]time.Duration, 32)
		for i := range samples {
			begin := time.Now()
			phase.op()
			samples[i] = time.Since(begin)
		}
		slices.Sort(samples)
		b.Logf("%s median of %d: %s", phase.label, len(samples), samples[len(samples)/2])
	}
}
