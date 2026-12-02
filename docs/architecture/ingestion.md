# Local evidence intake

Chronos imports bytes supplied by an authorized operator and derives records from them. A vault digest identifies the exact input stream, including gzip headers and trailers. The parser reads a separate decoded stream. An import can preserve the same bytes under a distinct artifact identifier so each file locator, job and record occurrence retains its provenance.

| Source | Input shapes | Interpretation |
| --- | --- | --- |
| CloudTrail | A log with a `Records` array, a `LookupEvents` response with serialized events, or individual event objects | Recorded operations and their source-reported metadata. Request parameters and supported explicit resource references can support associations. |
| AWS Config | History, snapshot or API exports with `configurationItems`, or individual configuration items | Direct presence and configuration observations or deletion observations at capture time. |
| AWS Config recorder | `DescribeConfigurationRecorderStatus` output with a regional customer-managed recorder ARN | Reported start, stop or failure in that scope. Coverage remains uncertain between observations. |
| Other object formats | JSON objects or arrays of objects | Unsupported rows remain inspectable through provenance. |

An unwrapped array of records may contain more than one source format. Compression is identified from the input bytes. Locators are JSON Pointers. For a CloudTrail lookup entry the final segment is `CloudTrailEvent`, referring to the string that contains the event.

The supported configuration types are EC2 Instance, Security Group, VPC and Subnet, S3 Bucket, IAM Role, User and Policy, RDS DBInstance and CloudTrail Trail. Configuration contents remain provider-shaped objects. Missing configuration, explicit JSON null and an empty object are distinct. Relationships require an explicit type and resource ID. AWS Config relationship entries use the recorder's account and region where the entry carries no destination scope. IAM relationship targets use global scope. A relationship list with an unresolved endpoint remains unknown. CloudTrail ARN references for IAM and RDS preserve the ARN when it cannot be mapped to the immutable AWS Config resource ID.

Chronos uses the recipient account for CloudTrail event scope and explicit resource ownership for resource references. A multi-account delivery with a shared event ID requires an explicitly scoped resource reference. CloudTrail outcomes distinguish a reported failure from an API call with no top-level error and from operations with insufficient status metadata. Audit status never establishes resulting resource configuration.

AWS Config state identifiers are unique only in their resource context. When one is absent, Chronos uses the resource identity and capture timestamp. Timestamps are converted to UTC and truncated to microseconds for PostgreSQL. Higher precision and time zone spelling remain in the original artifact. The record fingerprint hashes the decoded source object with sorted property keys, preserving array order, number tokens and embedded strings. Therefore an identical CloudTrail event copied into a LookupEvents wrapper deduplicates. A source format that changes embedded JSON spelling or metadata can produce competing versions of the same source identity.

The parser streams each record and enforces these bounds.

| Input | Limit |
| --- | --- |
| Decoded evidence document | 128 MiB |
| Individual record | 4 MiB |
| Record count per artifact | 200,000 |
| Standalone object and envelope top-level fields | 256 |
| Normalized JSON nesting | 64 |
| Normalized numeric token | 1,024 characters and absolute decimal exponent at most 4,096 |

A well-framed record with an invalid schema, duplicate keys, NUL or unsupported value has an explicit disposition. The vault retains its original bytes. An invalid document envelope, a terminal decompression error or unrelated trailing content invalidates all tentative records in the file. The worker stages rows outside the revision transaction, checks the raw digest, then commits the valid document's dispositions, observations and projection atomically. See the authoritative AWS formats for field definitions and version semantics. [CloudTrail record contents](https://docs.aws.amazon.com/awscloudtrail/latest/userguide/cloudtrail-event-reference-record-contents.html), [AWS Config configuration item](https://docs.aws.amazon.com/config/latest/APIReference/API_ConfigurationItem.html), [AWS Config recorder status](https://docs.aws.amazon.com/config/latest/APIReference/API_DescribeConfigurationRecorderStatus.html).

## Vault durability and recovery

Vault objects have lowercase hexadecimal SHA-256 filenames beneath a private operator-configured directory. The vault streams to a temporary file with mode 0600, enforces the supplied byte bound, syncs the bytes, sets mode 0400 and publishes through a same-directory hard link. Concurrent writers can publish one object. A writer that finds the digest filename already present verifies the existing object. Application storage resolves only literal digests and opens regular files below the already-open vault root.

The filesystem and PostgreSQL do not share a transaction. A worker validates the bytes and digest before publishing reconstruction. A failed database transaction can leave an unreferenced digest file. A terminated process can leave an `.incoming-*` file. To reconcile safely, stop the server and workers, back up PostgreSQL and the vault, and compare regular filenames against the union of recorded artifact and export hashes from the database. Move unreferenced objects into a private quarantine during this maintenance window so operators can recover interrupted uploads if needed. Keep referenced files and record missing or digest-mismatched files as unavailable until investigated. Never remove an object while uploads, workers or exports are active. Recovery assumes host administrators control the storage and database. Filesystems that lack directory sync have weaker crash durability.

## Optional SDK collection

The default server, CLI verification, demo and tests operate on local files. The optional AWS collection adapter requires explicit enablement, a region, an expected account and a time range of at most seven days. It uses the SDK credential chain and can assume a named role for that account. It checks STS caller identity before collection. The adapter can call CloudTrail `LookupEvents` and AWS Config `GetResourceConfigHistory`. Config collection requires one explicit resource type and identifier. It cannot enable sources or provision AWS services.

Collection uses bounded attempts, per-request and collection timeouts, page limits and CloudTrail pacing. A continuation beyond the limit reports an incomplete collection. Each emitted page is an independent local JSON artifact. CloudTrail event strings and Config configuration strings retain the contents returned by the SDK. The page serialization represents an SDK response and excludes continuation tokens. Scope, completeness and AWS source authenticity require independent verification. The mocked SDK tests run offline. No live AWS API call is part of the test or demo workflow. Existing AWS recording or delivery arrangements and any explicitly enabled AWS requests are subject to the operator's account terms and quotas. [AWS SDK for Go credential configuration](https://docs.aws.amazon.com/sdk-for-go/v2/developer-guide/configure-gosdk.html), [CloudTrail LookupEvents limits](https://docs.aws.amazon.com/awscloudtrail/latest/APIReference/API_LookupEvents.html), [AWS Config GetResourceConfigHistory limits](https://docs.aws.amazon.com/config/latest/APIReference/API_GetResourceConfigHistory.html).

The CLI exposes the adapter through `chronos aws cloudtrail` and `chronos aws config-history`. Use `--help` for the exact flags. Both commands require `--enable-aws` and write pages into a new directory. Import the resulting local pages with `chronos ingest --directory DIRECTORY`.
