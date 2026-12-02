# Chronos security and deployment

Chronos assumes the operator controls the host, PostgreSQL, the evidence directories and the signing key. Workspace roles constrain ordinary application access. A database superuser or an administrator with access to the host process can read or modify local state. Preserve exported bundles and the corresponding public keys outside that administrative boundary when independent verification matters.

## Local deployment

1. Start with the loopback listener and origin `http://127.0.0.1:8080`. Use the configured origin exactly. The server checks the request host against it, and browser mutations check the full origin.
2. Keep PostgreSQL on a private interface or local socket and assign Chronos a dedicated database and role. The role needs migration privileges within that database. Keep the connection settings and passwords in private local configuration.
3. Run the application and worker as a dedicated operating system user. Give that user exclusive access to `CHRONOS_DATA` and restrict the directory to mode 0700. Protect the database and vault using local encrypted storage where evidence confidentiality requires it.
4. Enroll the first administrator using the generated `enrollment.token` in the data directory. The server logs the file location. Enrollment closes when the default workspace gains its first member. Keep enrollment tokens, sessions and passwords out of terminal history, shared logs and source control.
5. Serve remote deployments over HTTPS. For direct TLS, set `CHRONOS_ORIGIN` to the client-visible HTTPS origin and configure both `CHRONOS_TLS_CERT` and `CHRONOS_TLS_KEY`. Behind a reverse proxy, expose only the HTTPS edge, keep the upstream listener private and forward the canonical Host header. Set `CHRONOS_TRUST_PRIVATE_PROXY=1` only for a non-loopback plaintext upstream on a private network. Limit access to metrics and health endpoints at the proxy or network boundary. Apply authentication rate limits at the same boundary if the service is reachable by multiple operators.

Use a separate disposable database and data directory for the explicit `CHRONOS_DEMO=1` workflow. Demo mode requires a loopback listener and origin. Its session is confined to the synthetic demo workspace. The demo uploader checks the exact digests of bundled synthetic evidence.

## Access control

| Capability | Administrator | Investigator | Analyst |
| --- | :---: | :---: | :---: |
| Read workspace state, normalized observations, findings and evidence metadata | Yes | Yes | Yes |
| Submit, cancel and verify evidence imports | Yes | Yes | |
| Retrieve original bytes and signed bundles | Yes | Yes | |
| Create or update investigations and request exports | Yes | Yes | |
| Manage local members and view the workspace audit log | Yes | | |

Workspace membership is checked in the backend before scoped operations. Account and region selectors narrow the already authorized evidence. Paths, SQL lookups and object references use workspace identifiers on the server. Browser sessions use HttpOnly, SameSite Strict cookies with Secure in HTTPS deployments. Cookie-authenticated mutations require the current session CSRF token and exact origin. CLI sessions use opaque bearer tokens. Sessions expire after twelve hours and use a digest of the bearer value in local storage. Passwords use Argon2id with a random salt. Audit entries record evidence submission, cancellation, download and verification requests, membership changes, case writes and bundle activity.

Treat API access to normalized evidence as access to incident data. Recorded actor, network, request and response fields can contain sensitive values. Keep export archives on private storage and share them through channels permitted for the investigation.

## Capacity limits

The upload worker accepts up to 32 MiB of original bytes per artifact and 128 MiB after decompression. PostgreSQL reserves a workspace slot and an upload byte allowance before the vault finalizes a blob. Each process allows four simultaneous uploads. Each workspace starts with an 8 GiB referenced-original quota and an independent 8 GiB signed export quota. `CHRONOS_WORKSPACE_EVIDENCE_BYTES` configures the original quota in bytes. Identical files count toward logical workspace capacity on each import and share physical blob bytes. The browser downloads up to 256 MiB at once. The CLI can stream larger authorized archives.

Historical requests apply row, byte, concurrency and time limits. Reports use a cumulative 8 MiB JSON budget. Limits protect the local service, and disk space, PostgreSQL storage growth and orphaned files still require operator monitoring. Local login attempts are rate-limited per process and source address.

## Threat boundaries

| Boundary | Control | Operational assumption |
| --- | --- | --- |
| Browser and CLI requests | Host and origin checks, session membership, CSRF protection, role checks, database parameters and response limits | Operators protect browsers, passwords, enrollment tokens and bearer sessions. |
| Imported files | Exact-byte staging, private storage, bounded parsing and decompression, schema validation and explicit per-record dispositions | Evidence may be incomplete, truncated, mislabeled or supplied by an untrusted collector. |
| Artifact and export retrieval | Workspace and role checks, regular-file vault access, size and digest verification, audited response | Direct filesystem and database administration remain privileged actions. |
| Portable bundles | SHA-256 object hashes, deterministic Merkle tree, Ed25519 signature and independently trusted verifier key | Verifiers obtain the expected public key and fingerprint through a separate trusted channel. |
| Operational dependency integrity | Pinned source dependency versions and local security checks | Operators update underlying runtimes and inspect dependencies before deployments. |

## Signing keys and independent verification

The first server start generates `signing.pem` and `trusted-public.pem` in its data directory. The worker reads the protected signing key from that location. Keep the private key and encrypted backups of it under restricted operator control. Distribute the public key and its fingerprint separately from export bundles.

To rotate signing keys, complete or pause pending exports, stop the server and workers, and archive the existing pair under operator-controlled storage. Restart the server to generate a fresh pair and distribute the new public key before relying on new exports. Keep the prior public key independently available for bundles signed before rotation.

```sh
chronos verify ./chronos-case.tar --public-key ./trusted-public.pem
```

Signature verification establishes consistency with the independently trusted signing key and the signed bundle bytes. Completeness, source authenticity and correctness of a historical reconstruction depend on the upstream evidence and documented temporal semantics. Chronos reports source authenticity as unverified. A host or signing-key compromise can affect future export trust. [Bundle integrity algorithm](../algorithms/integrity.md).

## Backup and recovery

Stop uploads and drain or stop the server and workers before taking a coordinated PostgreSQL and vault backup. Protect dumps because they contain normalized incident evidence, membership metadata and hashed credentials. Use the site’s private PostgreSQL connection configuration when running these commands.

```sh
umask 077
mkdir ./chronos-backup
pg_dump --format=custom --file=./chronos-backup/postgres.dump chronos
tar -C "$CHRONOS_DATA" -cf ./chronos-backup/evidence.tar vault bundles
```

Back up signing material separately under equivalent operator protection. Restore into a new database and private data directory while the server is stopped. Inspect a vault archive’s expected contents before extracting it and preserve the original ownership and vault modes.

```sh
createdb chronos_restore
pg_restore --exit-on-error --dbname=chronos_restore ./chronos-backup/postgres.dump
```

After restoration, reconcile artifact hashes against both vaults, verify sampled originals and independently verify a retained signed bundle. Run the server against the restored database and directory only after that check. See the intake guide for orphan recovery. [PostgreSQL backup and restore](https://www.postgresql.org/docs/18/backup.html), [Vault durability and recovery](../architecture/ingestion.md#vault-durability-and-recovery).

## Optional AWS collections

Run the AWS CLI subcommands only for evidence that the relevant account has already recorded. Chronos requests explicit account, region, time range and enablement. The AWS SDK uses local credentials and temporary assumed-role credentials where configured. Restrict the collection principal to the selected reads, `cloudtrail:LookupEvents` and `config:GetResourceConfigHistory`, with STS identity verification and optional `sts:AssumeRole` for the specific role. Keep configuration of the credential chain and role under operator control. Treat the resulting SDK-shaped pages as independent evidence artifacts. Existing AWS services and explicitly requested network operations remain subject to account charges and quotas. [AWS adapter semantics](../architecture/ingestion.md#optional-sdk-collection).
