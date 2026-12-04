# Verification report

Chronos 0.1.0 was exercised on Apple M4 with macOS 26.5, Go 1.27.4, Node.js 26.13.1, a native PostgreSQL 18.7 instance and local Chromium through Playwright. PostgreSQL tests use isolated disposable databases both natively and through Testcontainers. The container workflow was exercised on Linux arm64 with Docker 29.1.3 and Compose 2.40.3. The demo uses bundled synthetic data and loopback. No live AWS operations ran.

## Acceptance evidence

| Requirement | Evidence |
| --- | --- |
| Fresh build and local startup | Native Go and Vite production builds, private PostgreSQL startup, a fresh-copy build with cached dependencies and network disabled, and the documented native demo seed |
| Containers | Runtime image build, private `/data` volume check, ten Testcontainers tests and a Compose startup, enrollment, import and reconstruction smoke test |
| Non-demo workflow and recovery | Administrator enrollment, six fixture imports, analyst read restrictions, an investigator's signed export, and a restore to a fresh PostgreSQL database and vault |
| Migrations | Fresh database migration as a non-superuser owner, scoped coverage upgrade and previous-knowledge retention exercised against PostgreSQL |
| CloudTrail and AWS Config ingestion | Real parser and worker tests, API imports and six embedded demo artifacts |
| Exact bytes and duplicate provenance | Vault tests, API byte-for-byte original download and PostgreSQL occurrence rows for repeated evidence |
| Conflicts and unsupported evidence | Parser and PostgreSQL tests cover rejected/unsupported rows, divergent IDs, deterministic projections and preserved earlier views |
| Observation and knowledge reconstruction | Replay versus range projection differential tests, pinned database views, earlier wall cutoffs, explicit unknown states and demonstrated late evidence |
| Commit ordering and recovery | Concurrent writer ordering, rollback, atomic visibility, interrupted River attempt and successful resumed work |
| Lifecycle, coverage, graph and comparison | Deletion, recreation, scoped recording gaps, bounded graph and evidence-backed relationships, comparison semantics with missing and null |
| Correlation and rules | Direct and candidate explanations, versioned findings and explicit unknown outcomes, recorded activity distinguished from reevaluation |
| Investigations | Real browser and API paths for case creation, annotation, evidence selection and signed export |
| Evidence integrity | Canonical vector tests, trusted-key offline CLI verification and modified archive rejection |
| Authorization | Enrollment, role checks, original and export restrictions, CSRF rejection, wrong-workspace requests and cross-workspace artifact references |
| Resource limits | Bounded JSON and gzip, historical response byte budgets, upload reservation and working quota test |
| Frontend | Strict TypeScript, ESLint, four unit tests and four Chromium workflows on real backend data, including mobile and light mode |
| Go quality | Formatting, vet, Staticcheck, unit, differential, ten PostgreSQL integration tests passed natively and through Testcontainers, plus the race detector |
| Fuzzing | Bounded JSON/gzip intake, temporal boundaries, manifest and archive parsers |
| API contract | OpenAPI 3.1 validated against the registered service routes |
| Source security | Local static review, govulncheck, npm advisories, Trivy and Gitleaks. Trivy generated a CycloneDX 1.7 SBOM at `.local/chronos.cdx.json` |
| Delivery | Apache 2.0, third-party notices, reproducible commands, technical report and captured workbench screenshots |
| Cost | All required services run locally without payment, accounts or cloud provisioning |

## Focused results

- The Go fuzz runs completed 304,181 intake cases, 307,626 temporal cases, 95,864 manifest cases and 268,225 archive verification cases in the recorded short runs.
- The CLI seed imported six artifacts. At 10:15 UTC, revision 2 used the 09:00 capture and revision 6 used the late 10:00 capture. The CLI verified six signed entries totaling 97,029 bytes in a separate case export. The Playwright flow selected earlier and later states, inspected original evidence, queued a signed export, verified the bundle locally and rejected a modified copy. The flow also checked that the browser made no cross-origin requests.
- The Compose stack started with fresh volumes and a non-superuser PostgreSQL role. It served the workbench, rejected unauthenticated evidence access, enrolled a local administrator through the CLI, imported 15 synthetic records, and returned 11 resource identities at revision 1. The disposable stack was removed after verification.
- The beta workbench was exercised in a separate non-demo workspace with all six bundled CloudTrail and AWS Config fixtures. All six downloaded originals matched the source files byte for byte. An analyst could read historical state and received a denial when requesting original evidence. An investigator followed a CloudTrail source record in Chromium, created and annotated a case, and exported a bundle with seven signed entries.
- The [recovery drill](security/deployment.md#backup-and-recovery) restored the database, vault, bundles, and signing material into fresh destinations. The restored case and revision 2 snapshot matched the source. All six original files and the retained signed bundle matched byte for byte. The CLI verified the restored bundle against the public key copied from the source independently of the bundle.
- The refreshed [timeline](screenshots/timeline.png) and [comparison](screenshots/comparison.png) screenshots were captured from the automated Chromium run with bundled synthetic evidence.
- Go's public vulnerability check and the npm advisory check reported zero vulnerabilities. Gitleaks reported no leaks. The Trivy filesystem run reported zero high/critical findings in the dependency, Dockerfile and secret scans it performed. Its runtime image scan reported zero high or critical findings across the three packaged Go binaries.
- [Experiments up to 1,000,000 observations, query plans, and the replay comparison](algorithms/database-benchmarks.md) and [parser and vault microbenchmarks](algorithms/intake-measurements.md) report measured results and exact parameters.

## Reproduce core checks

```sh
make bootstrap tools
make lint test build
CHRONOS_TEST_DATABASE_URL='YOUR_DISPOSABLE_POSTGRES_DSN' make test-integration test-race
make demo
make test-e2e
make container-check
make benchmark
./scripts/trivy-install.sh
PATH="$PWD/.tools/trivy:$PATH" make security sbom
```

With a local Docker-compatible engine, run `make test-integration` without `CHRONOS_TEST_DATABASE_URL` to use Testcontainers. The Make target fetches the digest-pinned PostgreSQL image if needed before the integration tests start.

The browser test suite uses the demo's independently obtained public key. For a different deployment, set `CHRONOS_BROWSER_URL`, `CHRONOS_CLI_PATH` and `CHRONOS_PUBLIC_KEY_PATH`. To use an installed Chromium browser, set `CHRONOS_BROWSER_EXECUTABLE`. The SDK tests use mocked AWS boundaries.

These reproduce the short fuzz checks.

```sh
go test ./internal/ingestion -run '^$' -fuzz '^FuzzParse$' -fuzztime=5s -parallel=4
go test ./internal/temporal -run '^$' -fuzz '^FuzzIntervalBoundaries$' -fuzztime=4s -parallel=4
go test ./internal/integrity -run '^$' -fuzz '^FuzzManifest$' -fuzztime=4s -parallel=4
go test ./internal/integrity -run '^$' -fuzz '^FuzzVerifier$' -fuzztime=4s -parallel=4
```

## Boundaries and remaining checks

- The Compose runtime was verified on Linux arm64. Linux amd64 binaries were cross-compiled.
- The pinned GitHub Actions workflow completed on the Ubuntu runner for the [pre-beta baseline](https://github.com/vedgharat/Chronos/actions/runs/47014793206).
- Network-backed AWS collection was exercised only at its mocked SDK boundary. Source-native CloudTrail digest validation, effective IAM authorization and internet reachability remain outside the implemented model.
- Recorded security indicators use versioned rules at supported captures. Separate historical reevaluation uses the rule code shipped with the running release. Wall-clock knowledge uses a conservative post-commit availability timestamp. Pin the revision for an exact reproducible view.
- The million-observation experiment measures normalized publication, paginated reads, and the benchmark client's peak RSS in a synthetic local workload. PostgreSQL peak RSS and raw upload throughput at that size remain unmeasured.

[Architecture decisions](adr/0001-local-evidence-and-time.md) · [Threat boundaries and recovery](security/deployment.md) · [Technical report](technical-report.md)
