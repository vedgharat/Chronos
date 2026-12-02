# Synthetic evidence scenarios

The demo account is `111122223333` in `us-east-1`. All times are UTC on January 15, 2026. Principals, account IDs and resources are synthetic. Source IP addresses come from the documentation network `192.0.2.0/24`.

| Artifact | Rows | Investigation prompt |
| --- | ---: | --- |
| `01-base-config.json` | 15 | Compare the bucket `chronos-synthetic-evidence` at 09:00, 11:00 and 13:00. Its recorded public-access configuration regressed at the second capture and was restored by the third capture. View the EC2 topology at 09:00 to inspect recorded VPC, subnet and security group relationships. |
| `02-cloudtrail.json` | 7 | Inspect the event at 10:52 and the failed operation at 11:20. The changed Config observation references the earlier event explicitly. Two distinct events carry a shared event ID across two recipients. |
| `03-late-config.json` | 1 | Reconstruct 10:00 at an earlier knowledge revision captured before this import and again at the latest revision. The latest revision has a direct observation at 10:00. |
| `04-conflict-config.json` | 2 | The first row duplicates the earlier security group observation. The second has the same source state identifier and different content. The latest reconstruction shows conflicting evidence for `sg-054138c0958d2273d`. |
| `05-recorder-stopped.json` | 1 | At 11:45 the Config recorder has a reported stop at 11:40. The last known resource configuration cannot safely be extrapolated through the gap. |
| `06-recorder-resumed.json` | 1 | Resumption at 12:00 signals reported recording activity. New captures can establish subsequent states. |

The lifecycle scenario uses the bucket `chronos-synthetic-rehydration`, observed at 09:00, reported deleted at 11:30 and observed under the same name after recreation at 12:30. The separate resource in a `ResourceNotRecorded` row at 10:30 establishes a resource-specific recording limitation.

The base artifact groups ConfigurationItem objects from several types for the demo. Service-delivered AWS Config history files usually contain one resource type. The Config items carrying explicit CloudTrail event associations use the older 1.2 schema because AWS documents the field as empty as of version 1.3. [AWS Config data formats and concepts](https://docs.aws.amazon.com/config/latest/developerguide/config-concepts.html), [AWS Config ConfigurationItem relatedEvents](https://docs.aws.amazon.com/config/latest/APIReference/API_ConfigurationItem.html).
