# ADR 0001 · Local evidence and time

**Status** Accepted

## Runtime and deployment

Go provides static distribution, context-aware networking, cryptographic primitives and a standalone verifier. Python or Java could implement the algorithms. Go fits the target of one small local service with reproducible binaries and platform-level filesystem controls.

A modular monolith keeps custody metadata, normalization and projection on one transactional boundary. PostgreSQL already supplies range exclusions, indexed relationship tables and job storage. A separate graph database would add identity synchronization and another consistency boundary for the bounded historical adjacency queries. River OSS binds insertion to the same PostgreSQL transaction. A message broker would require an outbox and an additional service.

The local filesystem vault keeps exact bytes outside the database and supports byte-level deduplication. File and database commit boundaries remain distinct. A private local content directory and published metadata define recovery ownership. An object store could implement the same content interface later.

## Temporal evidence

Source time supports point-in-time reconstruction. A workspace-local revision counts committed publications and preserves the chain even when observations arrive late. A workspace row lock serializes publications so the ordering follows durable commit order. PostgreSQL sequences offer inexpensive allocation and can diverge from commit order. Sampling an availability timestamp after commit gives a conservative wall-clock mapping, while an explicit revision is authoritative.

Only bounded config semantics establish state. CloudTrail events support audit and explained association. A successful operation can omit the final configuration, AWS side effects and intermediate changes. Chronos exposes this as uncertainty at the resource boundary.

Replay provides an oracle suitable for randomized differential checks. Materialized range versions make reads indexable and bound late reprojection to affected destinations. Whole-workspace replay remains useful for testing, while full affected-resource reprojection trades extra writes for a simpler correctness invariant.

## Integrity and cost

A digest identifies exact bytes. A signed canonical manifest binds export decisions and hashes to an independent trusted key. Source origin and completeness require separate validation. Signing bundle content establishes its integrity under a trusted Chronos key and makes later substitution detectable.

The default pipeline reads files and synthetic inputs. Developers and reviewers can run the application without accounts, paid infrastructure, a credit card or a trial. Explicit collection through the read-only SDK adapter is an operator action against authorized existing evidence. No collection or provisioning occurs at application startup.

[Temporal algorithm](../algorithms/temporal.md) · [Integrity wire format](../algorithms/integrity.md) · [Deployment model](../security/deployment.md)
