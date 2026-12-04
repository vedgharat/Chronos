# Reconstructing observed cloud configuration with bitemporal evidence

## Problem and related approaches

An investigator may need to reconstruct settings at a past point while accounting for incomplete captures and evidence received later. AWS Config offers configuration items, snapshots and resource history. CloudTrail records operation and identity metadata. The streams describe different observations and can have different completeness boundaries. [AWS Config history](https://docs.aws.amazon.com/config/latest/developerguide/config-concepts.html) · [CloudTrail records](https://docs.aws.amazon.com/awscloudtrail/latest/userguide/cloudtrail-event-reference-record-contents.html).

Git preserves an inspectable history of committed snapshots. That model motivates reproducible named investigation points. A cloud capture history can include observations collected after investigative decisions and source records without enough information to establish configuration. The two independent time axes follow the temporal database distinction between when a fact applies and when a database acquired it, with source-reported captures as the application’s observation axis. [Git history](https://git-scm.com/docs/user-manual.html) · [Temporal database foundations](https://www.cs.arizona.edu/~rts/tdbbook.pdf).

## Model

Chronos preserves raw bytes in a SHA-256 vault and creates immutable normalized records with workspace, source identity, capture time and artifact locator. A single database transaction records occurrences and source conflicts, revises affected projections and publishes the workspace revision. Resource identity includes provider, account, region or global scope, resource type and source identifier. Observed deletion closes a present lifecycle. A subsequent supported capture can establish a new lifecycle. With missing starting evidence, existence and configuration remain uncertain.

The reference algorithm filters immutable records by knowledge revision and replays eligible observations in source-time order. The materialized algorithm groups simultaneous observations and writes non-overlapping observation and knowledge ranges per resource and relationship. Late evidence ends previous range visibility at the new knowledge boundary and publishes rebuilt ranges for affected identities. Config captures describe observations at their timestamps. The comparison engine preserves missing, null, false, zero and different empty containers, and treats array order according to documented semantics.

Coverage uncertainty and recorded rule outcomes accompany configuration. Correlation uses source-provided links, scoped resource references and bounded observation intervals, with machine-readable reasons. A chronological association can guide review. Causation needs additional evidence.

## Experimental method and findings

The PostgreSQL study used deterministic synthetic workloads of 1,000 observations across 100 resources and 10,000 observations across 400 resources. It ran against PostgreSQL 18.7 over a local Unix socket on Apple M4 hardware with Go 1.27.4. Tests compared pinned database states with reference replay, including late records, concurrent publication, conflict visibility, interrupted work and revision rollback. Measurement separates full import from normalized publication and point queries.

At 10,000 observations, the complete import pipeline processed 6,312 observations per second in one measured iteration. Current snapshot p50 and p95 were 12.95 ms and 25.96 ms. Earlier wall-cutoff p50 and p95 were 13.10 ms and 14.00 ms. Late single-resource publication p50 was 7.86 ms. The observed interval scan used the bilateral GiST exclusion index. In the in-memory 10,000-record workload, reference replay took 6.55 ms per operation and selection over precomputed intervals took 0.100 ms. A separate 100,000-record publication took 14.32 seconds after replacing repeated bulk conflict lookups with a single grouped workspace scan. That run used one sample per operation. [Parameters, plans, allocations and complete results](algorithms/database-benchmarks.md).

The million-observation experiment used 40 normalized batches over 4,000 resource identities. In the initial run, publication took 7 minutes 21 seconds and the database grew by 3.12 GiB. Current and earlier knowledge selections returned pages of 100 identities with p95 latencies of 197.00 ms and 175.01 ms respectively across 24 samples per operation. [Million-observation workload and measurements](algorithms/database-benchmarks.md#1000000-observation-run).

## Limitations and future work

Benchmarks represent synthetic, single-machine workloads. Retained knowledge revisions grow with rebuilt intervals. Very long resource histories and large unfiltered comparisons need budget-aware querying. Provenance depends on recorded coverage and supported resource semantics. Current rule evaluations cover recorded indicators. Source authenticity, effective IAM policy, account-wide recording completeness and internet reachability require additional models and validation. AWS-native digest validation and live AWS verification remain outside the exercised release scope.

Further work includes large-workload measurements, finer range reuse for affected histories, additional provider-specific relationship semantics and source-native authenticity validation.
