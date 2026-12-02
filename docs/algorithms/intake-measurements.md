# Intake microbenchmarks

Ran on December 2, 2026 with Go 1.27.4 on macOS 26.5, Apple M4, 16 GB RAM. The benchmark process used two Go scheduler threads. Each result below is the median of three one-second benchmark runs.

```sh
GOMAXPROCS=2 go test ./internal/ingestion ./internal/storage -run '^$' \
  -bench 'Benchmark(ConfigFixture|VaultVerify4MiB)$' -count=3 -benchmem -benchtime=1s
```

| Benchmark | Median time | Range across runs | Median throughput | Allocations |
| --- | ---: | ---: | ---: | ---: |
| Parse and normalize 15 AWS Config fixture rows | 155.7 µs | 154.6–160.4 µs | 94.59 MB/s | 156,589 B/op, 2,898 allocs/op |
| Reopen a 4 MiB object and verify SHA-256 | 1.444 ms | 1.384–1.668 ms | 2,905.46 MB/s | 33,960 B/op, 15 allocs/op |

The parse benchmark reads a fixture already in memory with a callback that discards completed records. The vault benchmark repeatedly reads the same object from a warm filesystem cache. These measurements exclude PostgreSQL, request upload and projection work and should be interpreted as isolated component results.

The workload generator emits bounded JSON artifacts. Use a different output directory for each invocation.

```sh
go run ./benchmarks/generate --observations 1000 --resources 100 --batch 100 --output ./synthetic-batch
```

Two runs at this scale produced byte-identical outputs with 1,000 observations across 100 resource identities.
