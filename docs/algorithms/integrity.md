# Evidence bundle integrity

Chronos signs a manifest that names every original artifact and generated report in an export. For each artifact, the SHA-256 digest and size refer to the exact imported file, including its compressed bytes when its content encoding is gzip. The exporter streams each file out of the vault, compares its size and digest with the recorded metadata, and finishes the archive only when every file checks out.

Verification requires an independently trusted Ed25519 public key in PKIX PEM format. It checks the signature, the Merkle root, every signed file's digest and size, and the absence of unsigned files. The process runs offline and can read an archive directly without unpacking it. A successful verification establishes that the inspected bytes match the signed export. AWS source authenticity, evidence completeness, custody before ingestion, reconstruction accuracy and any legal conclusions require independent corroboration. [RFC 8032](https://www.rfc-editor.org/rfc/rfc8032)

## Archive format

Schema 1 uses a file-only USTAR archive. The first entry is `manifest.json`. The remaining regular files follow in ascending byte order by manifest path. The encoding uses 512-byte blocks, zero padding and exactly two zero end blocks. Each portable path is at most 100 ASCII bytes. Components start with a lowercase letter or digit and can also contain a period, hyphen or underscore. A component ends with a letter, digit, hyphen or underscore. Reserved device names, duplicate paths, and file names used as directories are invalid. The archive prohibits link, directory and extension entries.

The verifier can also read an unpacked bundle. The directory contains exactly the manifest, the declared regular files and their parent directories. It opens each child relative to the already-open parent directory descriptor with no-follow flags and checks the file type before and after opening. Symlinks, hardlinked regular files, devices and unsigned entries fail verification. Verify the archive itself before extracting evidence with any other tool. Unpacked verification opens only declared paths and makes no modifications.

Limits are 4 MiB of manifest JSON, 4,096 signed entries, 128 MiB per entry and 4 GiB of total signed contents. Verification streams file contents and checks for cancellation between reads. The directory verifier is implemented for the Linux and macOS targets. In a mutable directory the result describes the bytes read, so authenticate the archive and hold a read-only copy when custody matters.

## Canonical manifest

Manifest v1 defines compact UTF-8 JSON with fixed object member order, no whitespace outside strings and no final newline. Matches are byte-for-byte. Integers use decimal ASCII without fractions, exponents or extra leading zeroes. Timestamps use UTC RFC 3339 with a `Z` suffix and omit unnecessary fractional digits at nanosecond precision. Strings follow JSON escaping and encode control characters, U+2028, U+2029, and the characters `<`, `>`, and `&` as Go's standard JSON encoder does. The manifest schema uses no floating-point numbers or maps. Unknown members, duplicate keys, alternate encodings, trailing bytes and invalid UTF-8 are invalid.

Object member order is part of schema v1.

| Object | Members in wire order |
| --- | --- |
| Manifest | `schemaVersion`, `metadata`, `entries`, `merkleRoot`, `signingKeyId`, `signatureAlgorithm`, `signature` |
| Metadata | `investigationId`, `exportedAt`, `toolVersion`, `reconstruction`, `projectionRevision` |
| Reconstruction | `observationTime`, optional `knowledgeRevision` or `knownAt`, optional `account`, `region`, `resourceType` |
| Entry | `path`, `kind`, `artifactId` for artifacts, `sha256`, `size`, optional `source`, `originalLocator`, `contentEncoding` |

Optional empty strings and missing knowledge selectors are omitted. An explicit revision of zero is retained. An empty entry list is `[]`. Entry kind is `artifact` or `report`. Digests use 64 lowercase hexadecimal digits. The locator is signed metadata. Only the validated relative path is used to locate a file in a bundle.

## Merkle root and signature

1. Sort entries by the bytes of their relative paths.
2. Compute each Merkle leaf as SHA-256 of the single byte `00` followed by the canonical JSON encoding of the entry.
3. Compute each internal node as SHA-256 of the single byte `01` followed by the 32 raw bytes of its left child and the 32 raw bytes of its right child. For an odd layer, duplicate the final child when pairing it. The root of a single-entry tree is its leaf.
4. Define the empty root as SHA-256 of the single byte `02`.
5. Encode the root as lowercase hexadecimal. Set the algorithm field to `Ed25519` and the key identifier to `sha256:` followed by the lowercase SHA-256 hash of the 32 raw public-key bytes.
6. Sign the ASCII text `chronos-manifest-v1`, a zero byte, and the canonical JSON of the manifest with its final `signature` member omitted. Store the signature as standard padded Base64.

The manifest signature binds the investigation, reconstruction parameters, projection revision, tool version, artifact and report metadata, and Merkle root. Each file digest binds the original bytes. Archive filesystem attributes such as mode and owner are outside the signed manifest.

The golden test uses a development-only seed made of bytes 0 through 31, the `case-1` investigation, the UTC instant `2026-01-15T10:00:00Z`, and the three entries in `bundle_test.go`. Python generated the expected Merkle value independently and OpenSSL signed the canonical payload.

| Value | Hex |
| --- | --- |
| Public key | `03a107bff3ce10be1d70dd18e74bc09967e4d6309ba50d5f1ddc8664125531b8` |
| Merkle root | `057ec9417a4cc19cb8507bcad7e3ad22b43bef087491c5af0bdeaa59f7a0f19c` |
| Ed25519 signature | `27d26286970aec82a1fc46d8e532cb09a2a8134cb5e2b51e750beb2bc61ac792226168de8069407b262431f341d336957cf96b826e8deb0510e5df1c51e88800` |
| Empty Merkle root | `dbc1b4c900ffe48d575b5da5c638040125f65db0fe3e24494b76ea986457d986` |

```sh
go test ./internal/integrity -run '^TestSignedManifestGoldenVector$'
```

## Keys and custody

Use a deployment-specific signing key generated through the OS random source. The private key is PKCS#8 PEM with owner-only permissions and the public key is PKIX PEM. Exclusive creation preserves existing key files. Keep the files in an operator-owned directory and back up the private file through an approved secret-storage process. A crash between the two file creations can leave one file behind. The private key can reproduce its public key through an established Ed25519 tool. Confirm both filenames and file permissions before startup.

Distribute the public key and its SHA-256 key identifier out of band. An investigator can verify a file or unpacked directory with the same offline command.

```sh
chronos verify ./investigation.tar --public-key ./trusted-public-key.pem
```

Generate a new key pair at new paths for rotation, update the deployment's signing key, and record the activation time and fingerprint. Preserve independently trusted older public keys to verify historical bundles. Revocation and deployment custody are operational controls. Chronos signatures establish integrity from signing and their value depends on protection of the private key and provenance of the trusted public key.

## Measured verification throughput

This microbenchmark verifies a prebuilt archive held in memory. Each iteration checks one signed synthetic report, including manifest decoding, signature verification, Merkle calculation and SHA-256 streaming. The host was Apple M4, Darwin arm64 on macOS 26.5, with Go 1.27.4. The measurements are a range across three one-second runs.

| Signed report size | Time per archive | Report throughput | Allocation per archive |
| --- | ---: | ---: | ---: |
| 1 KiB | 42.3–71.3 µs | 14.4–24.2 MB/s | approximately 15.3 kB |
| 1 MiB | 407.4–421.6 µs | 2,487–2,574 MB/s | approximately 47.3 kB |

The workload isolates the verifier. Real bundle verification also includes filesystem or input-stream throughput, and larger manifests add per-entry work.

```sh
go test ./internal/integrity -run '^$' -bench '^BenchmarkVerifyTar$' -benchtime=1s -count=3
```
