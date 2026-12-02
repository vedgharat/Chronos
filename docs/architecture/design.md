# Chronos architecture

Chronos reconstructs observed AWS configuration on two independent axes. Source time determines what had been observed at the requested point. A workspace-local logical revision determines what evidence is eligible. Configuration observations can establish observed state. Audit records describe operations and candidate associations. A snapshot does not establish the exact time of a mutation. Coverage, integrity and provenance are independent.

```mermaid
flowchart LR
    Import["File or authenticated upload"] --> Vault["SHA-256 evidence vault"]
    Import --> Queue["PostgreSQL and River"]
    Vault --> Worker["Normalization worker"]
    Queue --> Worker
    Worker --> Ledger["Immutable normalized records"]
    Ledger --> Projection["Observation and knowledge range projection"]
    Projection --> API["Versioned REST API"]
    Ledger --> API
    API --> Web["React workbench"]
    API --> CLI["Cobra CLI"]
    API --> Bundle["Signed portable bundle"]
    Bundle --> Verify["Offline verifier"]
```

The workspace revision row serializes publication. A worker parses and validates evidence before taking the row lock. It appends normalized records and provenance, projects only affected resources and advances the revision in one transaction. Readers pin a revision for compound queries. Earlier projection rows remain queryable. Use the immutable observations as the reference oracle and materialized PostgreSQL ranges as the API read path.

Use a native PostgreSQL test instance or the pinned Compose stack. PostgreSQL replaces separate queue and graph services. The vault uses a private, local content-addressed directory. Chronos runs without external accounts. Demo data uses a separate workspace and explicit loopback mode.

For application threat modeling, the untrusted boundaries are uploads, session requests, PostgreSQL workspace predicates, stored evidence, and bundles received for offline verification. Direct host and database administrators are within the deployment trust boundary. The verifier trusts public keys distributed independently of a bundle. Signing establishes integrity from the signed export boundary. AWS provenance and source completeness require separate evidence.
