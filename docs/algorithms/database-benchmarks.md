# Chronos benchmark report

Measured against PostgreSQL 18.7 on Apple M4, macOS arm64 (Darwin 25.5.0), with Go 1.27.4 and GOMAXPROCS 10. PostgreSQL ran natively over a Unix socket. Each suite created and removed its own database. The source timestamps and resource identities came from a deterministic synthetic workload. No AWS service was contacted.

## Reproduction

Use a local PostgreSQL role with permission to create test databases. Set `CHRONOS_TEST_DATABASE_URL` to that instance or set `CHRONOS_TESTCONTAINERS=1` for the pinned local container.

```sh
CHRONOS_BENCH_OBSERVATIONS=10000 CHRONOS_BENCH_EXPLAIN=1 \
  go test ./integration -v -run '^$' -bench '^BenchmarkPostgres$' -benchmem -benchtime=250ms

go test ./internal/temporal -run '^$' \
  -bench '^BenchmarkReferenceAndMaterialized$' -benchmem -benchtime=250ms
```

`BenchmarkPostgres` accepts 1,000–100,000 observations. Each experiment used four initial publication batches, with 100 distinct resources at 1,000 observations and 400 at 10,000. Their capture times interleave within a 53-minute window. Publication applies staged normalized records. The full pipeline benchmark includes raw bytes, the vault, transactional enqueueing, worker scheduling, validation, normalization and publication. It observes completion with a 10 ms polling interval. Deduplication imports known records as a new artifact and preserves each occurrence. A late import changes a single identity with an earlier capture. Comparison retrieves two snapshots and computes their structured differences.

## PostgreSQL measurements

| Operation | 1,000 observations / 100 resources | 10,000 observations / 400 resources |
| --- | ---: | ---: |
| Normalized publication throughput | 12,464 observations/s | 11,271 observations/s |
| Full evidence pipeline throughput | Unmeasured | 6,312 observations/s |
| Duplicate publication throughput | 52,103 observations/s | 43,171 observations/s |
| Point-in-time read p50 / p95 | 24.81 / 25.00 ms | 12.95 / 25.96 ms |
| Earlier knowledge-time read p50 / p95 | 24.61 / 25.01 ms | 13.10 / 14.00 ms |
| Two-snapshot comparison mean | 47.79 ms | 28.66 ms |
| Late single-resource publication p50 / p95 | 6.35 / 9.38 ms | 7.86 / 10.74 ms |
| Database size increase after initial four batches | 6,848,512 bytes | 63,987,712 bytes |

The 10,000-observation full pipeline ran one 1.58 s iteration with the 250 ms benchmark target. The read measurements used 12 to 21 samples per operation. The late evidence measurements used 45 and 74 samples. The machine also ran development work. These measurements are exploratory and give no scaling trend between the two workload sizes.

At 10,000 observations the measured Go allocations were approximately 298 MB per complete pipeline iteration, 198 MB per normalized publication, 40 MB per duplicate publication, 1.11 MB per point-in-time read and 6.14 MB per two-snapshot comparison. These are cumulative allocation counts and size metrics from `-benchmem`. PostgreSQL size is the database's allocated size delta, including indexes and multiple retained knowledge versions.

## 100,000-observation run

This separate experiment used 400 resources, four 25,000-record initial batches, and one measured iteration per operation. Repeated synthetic minute slots received distinct millisecond timestamps. The first attempts hit PostgreSQL's 60-second statement timeout during conflict detection in a single 100,000-record publication. The storage path now groups large batches in one workspace scan and checks only the eligible incoming identities for small batches. The regression suite verifies that both paths preserve collisions and earlier knowledge.

```sh
CHRONOS_BENCH_OBSERVATIONS=100000 go test ./integration -v -run '^$' \
  -bench '^BenchmarkPostgres$' -benchtime=1x -benchmem
```

| Operation | One observed sample |
| --- | ---: |
| One 100,000-record normalized publication | 14.32 s · 6,983 observations/s |
| Duplicate publication at 100,000 records | 12.04 s · 8,304 observations/s |
| Full upload and worker pipeline at 10,000 records | 1.58 s · 6,325 observations/s |
| Current point selection on the 100,000-record history | 171.90 ms |
| Earlier knowledge selection | 71.97 ms |
| Two-snapshot comparison | 205.61 ms |
| Late single-resource publication | 60.60 ms |
| Database growth after the initial four batches | 610,659,152 bytes |

The large publication allocated 1.93 GB cumulatively during the measured iteration. Peak resident memory was unmeasured. The 100,000-record figures are individual samples and give no latency distribution. Other local work, including a browser check, ran during the experiment. The 1,000/10,000 section reports the repeated latency measurements.

## 1,000,000-observation run

`BenchmarkPostgresMillion` measures a single workspace with 4,000 resource identities in PostgreSQL. It publishes 40 batches of 25,000 normalized observations. Each batch adds a distinct group of 100 resource identities. Point selections and comparisons read pages of 100 identities. The late publication updates one existing identity and verifies that its pinned view still returns the previous result.

```sh
CHRONOS_BENCH_MILLION=1 go test ./integration -v -run '^$' \
  -bench '^BenchmarkPostgresMillion$' -benchtime=24x -benchmem -timeout=15m
```

The initial run published 1,000,000 observations in 7 minutes 21 seconds, or 2,268 observations per second. The database grew by 3,346,587,648 bytes (3.12 GiB). The benchmark client's maximum resident set size was 83,410,944 bytes (79.55 MiB), measured with `/usr/bin/time -l` on the compiled test binary. PostgreSQL memory, filesystem cache, and raw evidence vault storage are outside that client measurement.

| Operation | Mean | p50 | p95 |
| --- | ---: | ---: | ---: |
| Current point selection | 317.91 ms | 111.14 ms | 197.00 ms |
| Earlier knowledge selection | 128.22 ms | 117.89 ms | 175.01 ms |
| Two-snapshot comparison | 433.34 ms | 235.83 ms | 536.87 ms |

Each read operation used 24 samples. The initial run produced these publication and read measurements before a late-publication assertion was corrected to account for the explicitly unknown pre-capture state. The scale workload measures normalized publication and reads on one local database. Raw-file ingestion is measured separately above, and storage and latency can differ with repeated publications against the same identities.

## Query plans

In `EXPLAIN ANALYZE`, the 10,000-observation workspace selection used the GiST exclusion index for both the observation timestamp and revision containment checks. It returned 400 rows through a bitmap heap scan and the resource identity join in 1.813 ms. The single-resource plan used the identity primary key and the same GiST index, returning one row in 0.046 ms. At 1,000 observations the corresponding SQL times were 0.383 ms and 0.048 ms.

The separate warm diagnostics at 10,000 observations recorded 2.75 ms median for an application snapshot over 32 samples. The prepared and explicitly custom range-read medians were 2.44 ms and 2.38 ms. These runs gave no reason to change PostgreSQL's query execution mode.

## Reference and materialized selection

The in-memory benchmark uses 10,000 mixed records over 400 identity slots. The reference walks immutable evidence. The materialized variant filters precomputed intervals and applies read-time provenance. This isolates the algorithms from database transport and durable writes.

| Mode | Initial mean | Optimized mean | Optimized Go allocation |
| --- | ---: | ---: | ---: |
| Replay one selection | 6.55 ms | 4.99 ms | 10.44 MB/op |
| Filter precomputed ranges | 0.100 ms | 0.100 ms | 0.45 MB/op |
| Project all intervals | 20.50 ms | 16.69 ms | 38.44 MB/op |

The optimization keys intermediate maps by typed resource identity and computes the opaque sort identifier once per resource. It also defers provenance-list allocations until a source identity has multiple records. The projector used 210,223 allocations per measured iteration after these changes, compared with 279,635 initially. These measurements are from the same deterministic input and independent runs.

See the projection invariants and limits in [Bitemporal reconstruction](temporal.md).
