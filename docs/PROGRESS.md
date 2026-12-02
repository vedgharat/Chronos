# Chronos implementation and acceptance

| Track | Deliverable | Verification |
| --- | --- | --- |
| Foundation | Local toolchains, workspace, database, migrations, queue and licensing | Pending |
| Evidence | CloudTrail and Config adapters, bounded vault, repeat imports, conflicting versions and provenance | Pending |
| Temporal | Atomic revisions, replay oracle, materialized ranges, late arrivals, lifecycle and coverage | Pending |
| Analysis | Topology, comparison, historical rules, correlation and timeline | Pending |
| Investigations | Case management, reports, signed bundles and independent verifier | Pending |
| Security | Enrollment, roles, isolation, audit, request protection and limits | Pending |
| Product | React workbench, Cobra CLI, OpenAPI and offline synthetic demos | Pending |
| Delivery | Fresh start, database and browser tests, scanners, benchmarks and measured limitations | Pending |

## Order of work

1. Establish shared domain contracts, local tooling and the PostgreSQL schema.
2. Exercise adapters and the temporal oracle against synthetic data, then integrate the vault, River and projection transactions.
3. Connect analysis, signed export and scoped HTTP access to those transactions.
4. Connect the frontend and CLI to the live API and run the offline demonstration.
5. Run focused and full verification, benchmark real workloads and record outstanding requirements.

## Cost constraints

- Local compute and disk provide all runtime infrastructure.
- Production, demo and integration tests require no AWS credentials, cloud API calls or remote services.
- Dependencies and images are downloaded from public registries before offline use.
- Publishing, deployment, and provisioning are outside this task.
