# Bitemporal reconstruction

Chronos maps source observations and committed evidence onto separate axes. The observation axis is a UTC timestamp truncated to PostgreSQL's microsecond precision. The knowledge axis is a workspace-local integer. An observation captured at 10:00 and imported after revision 2 can improve a 10:00 reconstruction at revision 3. It stays ineligible at revision 2.

## Publication and wall-clock selections

An import worker validates and stages an entire source artifact before publishing it. A PostgreSQL transaction locks the workspace row, assigns the next revision, appends the eligible normalized records and rewrites the affected projections. It updates the workspace head in the same transaction. A failed transaction exposes neither the revision nor any of its rows. Workspaces serialize independently. IDs and upstream sequence allocation play no part in commit ordering.

The receipt timestamp records when the publication transaction began preparing its commit. The `knownBy` timestamp is a conservative wall-clock bound assigned after publication through the workspace lock. It can cover several adjacent revisions with one timestamp, and an unassigned timestamp remains ineligible for wall-clock queries until the bound is published. Chronos resolves `known-at` to the greatest revision with a published bound at or before the requested UTC instant. Repeated timestamps resolve to the greatest eligible revision. An explicit revision selects the exact durable boundary and is suitable for reproducible investigations.

## Reference replay and materialized ranges

`temporal.Replay` filters immutable records by the knowledge revision, buckets configuration records by scoped resource identity and scans the eligible captures. It locates the selected time bucket and independently walks backwards to find the applicable lifecycle boundary. The replay oracle uses no projected rows.

`temporal.Project` sorts each affected history once, then scans forwards. It opens a half-open observation interval at each capture and closes it at the next known capture. Each stored row also has a half-open interval on the knowledge axis. A revised history closes the old knowledge ranges before appending new ones. PostgreSQL's GiST exclusion constraint prevents rows for the same resource from overlapping on both axes. Readers pin one revision even if newer imports publish while their query is in progress.

Replay and projection share the interpretation of a single observation bucket, including conflict resolution. Their selection and lifecycle algorithms are independent. Each uses up to linear working storage in the supplied history, with sorting contributing an upper bound of O(n log n) time. An ordinary read uses PostgreSQL range filtering and decodes the matching rows. A late import projects the histories of affected identities, including previous observations touched by a newly discovered source identity collision. It does not replay unrelated resource histories. Long histories can therefore increase rewrite and storage cost for an often-updated identity.

## Interpretation

- Chronos labels configuration values as observed at the capture instant. Between captures the same values are last known. Any mutation time inside an interval remains uncertain.
- A known resource has an earlier unknown interval before its first eligible capture. The lower range anchor is year 0001 UTC, and unknown states omit the capture timestamp. An identity with only a resource-not-recorded marker has an unbounded unknown interval. The marker supports the unknown result once its observation time is eligible.
- An explicit, unambiguous deletion ends a recorded lifecycle. A subsequent present capture receives a distinct lifecycle key anchored to the first deletion in the intervening run. Repeated deletion captures retain the same boundary. Chronos cannot detect identity reuse during an unobserved deletion.
- Incompatible capture states at the available timestamp precision and incompatible versions of one source identity yield conflicting state. Input ordering serves reproducibility. Unsupported records remain available as source evidence outside state selection. All CloudTrail records stay on the audit axis.
- A recording gap blocks a state carried forward through that gap. A capture still supports a claim at its own exact instant. After recording resumes, an earlier capture stays insufficient until another configuration is captured. A resource-specific recording marker applies only to that resource. Regional recorder status does not establish global IAM coverage.
- Coverage and provenance are independent of file integrity. The absence of a recorder report gives no completeness guarantee, and a daily recording frequency supplies no evidence of intervening changes.

AWS documents capture timestamps and configuration item statuses separately from CloudTrail operation fields. [AWS Config configuration items](https://docs.aws.amazon.com/config/latest/APIReference/API_ConfigurationItem.html), [CloudTrail record contents](https://docs.aws.amazon.com/awscloudtrail/latest/userguide/cloudtrail-event-reference-record-contents.html)

## Observation-backed analysis

Topology edges use explicit configuration relationships. Their intervals are the source projection intervals. A referenced target without a supported state can appear as a reference with unknown configuration. If the target's latest eligible observation reports deletion, the edge carries that uncertainty. These edges express recorded association.

JSON comparison retains missing, null, Boolean, numeric, array, and object values. RFC 6901 JSON Pointer identifies field changes. Object member order is insignificant. Array positions remain meaningful, and numbers use decimal token comparison without rounding to a binary float. The comparison limits field differences per resource and marks truncation. Added and removed lifecycle states require corresponding evidence. A first observation is an unknown-to-known transition.

Correlation first looks for a source-linked CloudTrail event ID. A matching resource and account/region, related operation, and successful outcome between captures can establish a strong association. Request IDs and shared event IDs remain inspectable. A shared ID supplies separate context when a qualifying event supports the association. A failed or read-only event supplies audit evidence of activity, and no audit association establishes the exact cause of a change. Each returned candidate includes links and reason codes.

Version 1 of the historical rules evaluates the recorded fields described in the rule catalog. It returns unknown for missing, ambiguous or unsupported required attributes. A pass or failure for last-known configuration retains that provenance. The S3 checks operate on captured bucket-level settings, the security group check covers documented TCP ports and unrestricted literal CIDRs, and the IAM check examines supported recorded statement elements. Effective permissions and network reachability need additional evidence. [S3 supplementary configuration format](https://docs.aws.amazon.com/config/latest/APIReference/API_GetResourceConfigHistory.html), [EC2 metadata options](https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/configuring-instance-metadata-options.html), [IAM action wildcard rule](https://docs.aws.amazon.com/config/latest/developerguide/iam-policy-no-statements-with-full-access.html)
