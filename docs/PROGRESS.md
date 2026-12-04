# Chronos implementation status

| Track | Implemented and exercised |
| --- | --- |
| Foundation | Go binaries, strict React build, PostgreSQL 18.7 migrations and startup on native and Compose deployments with an embedded River worker |
| Evidence | Local immutable-by-operation vault, bounded AWS adapters, durable jobs, original bytes and per-occurrence provenance |
| Temporal | Workspace-local revision publication, bitemporal ranges, deterministic late reprojection and randomized differential tests |
| Analysis | Evidence-backed topology, exact JSON comparison, explainable associations, versioned recorded findings and a combined timeline |
| Investigations | Cases, annotations, signed portable reports, Ed25519 verification and browser tamper rejection |
| Security | Enrollment, scoped roles, CSRF, origin checks, upload quotas, export quotas, scanners and third-party license inventory |
| Product | Live workbench, Cobra CLI, OpenAPI and offline demonstration |
| Delivery | Native and Testcontainers integration, container startup, browser verification, hosted CI, benchmark reports, captured screenshots and operator documentation |

The container image, its private mounted data directory and the Compose enrollment and import workflow have been verified. The [beta verification report](VERIFICATION.md#focused-results) also records an investigation in a non-demo workspace with synthetic evidence and a restore of its database, vault, and signed bundle. A pilot with exported evidence from a test account and live AWS collection remain unverified. The [architecture decision record](adr/0001-local-evidence-and-time.md) describes the design and tradeoffs, and the [benchmark report](algorithms/database-benchmarks.md) details measured workloads and limits.

The default installation uses local executables, PostgreSQL and disk. The browser serves bundled assets. AWS collection requires explicit CLI enablement. No default runtime feature requires a paid service.
