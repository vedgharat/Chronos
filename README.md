# Chronos

**Cloud Forensics Time Machine**

Reconstruct the past. Understand the incident. Verify the evidence.

Chronos is a local forensic workbench for CloudTrail and AWS Config evidence. Select an observation time and a knowledge revision to see what configuration was supported by the evidence then available. Inspect changes, associated audit events, historical relationships, rule outcomes, and their source records. Assemble a case, export a signed bundle, and verify it offline with an independently trusted public key.

```mermaid
flowchart LR
    A["Local files or web upload"] --> V["SHA-256 evidence vault"]
    A --> Q["River job"]
    Q --> P["Validate and normalize"]
    V --> P
    P --> D["PostgreSQL revision and range projection"]
    D --> W["React workbench and Cobra CLI"]
    W --> E["Investigation bundle"]
    E --> O["Offline Ed25519 verifier"]
```

[Timeline workbench](docs/screenshots/timeline.png) · [Semantic comparison](docs/screenshots/comparison.png)

A PostgreSQL transaction publishes evidence, conflicts and affected projections together. A reference replay algorithm and a separate materialized range lookup agree across randomized tests. Earlier revisions preserve what Chronos knew before late evidence arrived. AWS Config establishes captured configuration. CloudTrail supports audit activity and explained associations. Exact mutation times, source gaps and ambiguous captures remain visible.

## Run a five-minute offline demonstration

Use Go 1.27.4, Node.js 26.13.1 with npm, Make, and PostgreSQL 18 with `btree_gist`. Set `CHRONOS_PG_BIN` to your PostgreSQL 18 binary directory if `pg_config` resolves to another installation. Native startup works on Linux and macOS.

```sh
make bootstrap
make demo
```

Open <http://127.0.0.1:8080> and choose **Open demo workbench**. The demo uses a private PostgreSQL Unix socket and a dedicated evidence directory under `.local/native/demo`. The application makes no AWS calls. After bootstrap, the demo can run offline using the local dependencies.

1. On **Timeline**, select `2026-01-15 11:00 UTC`. Open the affected S3 bucket and review recorded public-access protection, audit associations, and original evidence.
2. On **Compare states**, compare 09:00, 11:00, and 13:00 UTC. The corresponding captures show the baseline, regression and restoration.
3. At 10:15 UTC, compare knowledge revision 2 with the latest revision. The later import includes a capture from 10:00 that revision 2 had yet to receive.
4. At 11:45 UTC, inspect the recording gap and the S3 deletion. Select 12:30 UTC to inspect the separately established recreation.
5. In **Investigations**, save a case, queue a signed export and download the bundle. Verify it with the independently obtained local public key.

More detail, including repeated and conflicting evidence, is in [the synthetic scenario guide](docs/architecture/demo-evidence.md). `make down` stops managed native and Compose services. `make reset-demo` stops and archives the managed demo in a private directory so a fresh seed can run without deleting past evidence.

## Run a local workspace

```sh
make bootstrap
make native
```

Open <http://127.0.0.1:8080> to enroll the initial administrator. Read the generated token from `.local/native/local/data/enrollment.token` on the host. Use a different `CHRONOS_PORT` to run the demo and local workspace simultaneously.

You can exercise the bundled investigation in a regular workspace using the synthetic CloudTrail and AWS Config files. Sign in with the CLI, then import the fixtures.

```sh
bin/chronos --session-file .local/native/local/session auth login --name YOUR_USERNAME
bin/chronos --session-file .local/native/local/session ingest --directory fixtures
```

Use the observation times and knowledge revisions in the [scenario guide](docs/architecture/demo-evidence.md) to trace the configuration change and its supporting records.

A Compose-compatible alternative uses PostgreSQL 18.7 and a non-root Chronos image. The app publishes a loopback port. PostgreSQL uses the isolated container network. `DOCKER=podman make dev` can use a compatible Compose provider.

```sh
make dev
docker compose run --rm --entrypoint /chronos app enrollment-token
```

For an existing PostgreSQL instance, set `CHRONOS_DATABASE_URL` and run `./bin/server` after `make build`. The embedded River worker is enabled by default. For separate processes, set `CHRONOS_EXTERNAL_WORKER=1` on the server and run `./bin/worker` with the same PostgreSQL URL and private evidence directory. Deploy outside loopback with TLS and a configured canonical `CHRONOS_ORIGIN`. [Deployment and recovery guide](docs/security/deployment.md).

## CLI

```sh
export CHRONOS_SESSION_FILE=.local/native/demo/session

bin/chronos state --at 2026-01-15T10:15:00Z --revision 2
bin/chronos state --at 2026-01-15T10:15:00Z
bin/chronos diff --from 2026-01-15T09:00:00Z --to 2026-01-15T11:00:00Z
bin/chronos resource history --id RESOURCE_ID
bin/chronos imports list

CASE_ID=$(bin/chronos investigation create \
  --title "Public access protection review" \
  --from 2026-01-15T09:00:00Z --at 2026-01-15T11:00:00Z | jq -r .id)
bin/chronos investigation export --id "$CASE_ID" --output case.tar
bin/chronos verify case.tar --public-key .local/native/demo/data/trusted-public.pem
```

Use `--known-at RFC3339` to resolve a conservative wall-clock knowledge cutoff. `--revision` pins the durable logical boundary used in reproducible reports. Set `CHRONOS_API` or pass `--api` to target a different origin. For ordinary workspaces, `chronos auth login --name NAME` reads the password from standard input. `chronos ingest --file evidence.json.gz` or `chronos ingest --directory ./evidence` submits local files through the API. `chronos verify` works without services or internet and exits with status 2 for trust/signature errors and 3 for content/schema/limit errors.

## Evidence support

| Input | What Chronos preserves and reconstructs |
| --- | --- |
| CloudTrail log JSON, gzip and LookupEvents | Original bytes, audit operation, source time, identity and session attributes, resource references, outcomes, request and shared event IDs |
| AWS Config history, snapshots, API responses and gzip | Captured configuration, supplementary values, lifecycle/deletion markers, source-linked relationships and resource-scoped identities |
| AWS Config recorder status | Explicit recording activity, gaps and uncertainty for the identified recorder scope |
| Unknown resource types and unsupported schema versions | Original artifact, record disposition and inspectable normalized metadata when available |
| Malformed records | Boundaries and rejection reasons within otherwise valid documents. A document or gzip failure rolls back all tentative records and retains the original bytes |

AWS Config observations support EC2 instances, security groups, VPCs, subnets, S3 buckets, IAM roles, users and policies, RDS DB instances, and CloudTrail trails. CloudTrail operations are audit evidence. Documented resource configuration indicators include S3 public-access protection and encryption, security group ingress, EC2 metadata, RDS public access and encryption, broad supported IAM statements, and CloudTrail logging and log validation. Missing or conflicting inputs can produce unknown outcomes. [Scope and algorithm details](docs/algorithms/temporal.md).

## Verify and measure

```sh
make tools
make lint test test-race
make test-integration
make test-e2e
make benchmark
./scripts/trivy-install.sh
PATH="$PWD/.tools/trivy:$PATH" make security sbom
```

For native integration tests, set `CHRONOS_TEST_DATABASE_URL` to a disposable PostgreSQL connection whose role can create test databases. Otherwise the integration target uses Testcontainers with your local Docker-compatible engine. It fetches the pinned PostgreSQL image before starting tests if it is absent. The browser suite expects a running seeded demo. Install its Chromium locally with `cd web && npx playwright install chromium` and set `CHRONOS_BROWSER_URL` when using a custom port. The [verification report](docs/VERIFICATION.md) records executed checks and exact commands. The [technical report](docs/technical-report.md) explains the measured workloads and limitations.

## Cost and trust

| Component | Default runtime | Required charge |
| --- | --- | --- |
| Chronos server, CLI and River OSS worker | Local executables | $0 |
| PostgreSQL | Native service or local open-source container engine | $0 |
| Web workbench and fonts | Local static files served by Chronos | $0 |
| Evidence, bundles and sessions | Local disk and PostgreSQL | $0 |
| Authentication, metrics and offline verification | Local process | $0 |

Dependencies and images can be retrieved from public registries. No external account or card is needed for local operation. Optional AWS collection requires explicit CLI flags and preexisting permissions and may incur AWS account charges. [Optional AWS collection](docs/architecture/ingestion.md).

The optional [local observability configuration](docs/architecture/observability.md) uses Prometheus and Grafana OSS.

Chronos signatures authenticate the signed manifest against a trusted Chronos signing key. Independent evidence is required for AWS origin, real-world completeness, completeness of a recorder, and precise timing between captures. Historical network reachability and full IAM authorization are outside the supported model. Host and database administrators are trusted operators. See the [security model](docs/security/deployment.md) and [integrity wire format](docs/algorithms/integrity.md).

Chronos is licensed under [Apache 2.0](LICENSE). [Third-party notices](THIRD_PARTY_NOTICES.md).
