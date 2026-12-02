package ingestion

import (
	"strings"

	"chronos/internal/domain"
)

func cloudTrail(rec *domain.Record, o object) (string, string) {
	rec.SchemaVersion = o.str("eventVersion")
	rec.SourceID = o.str("eventID")
	rec.Operation = o.str("eventName")
	rec.ObservedAt, _ = observationTime(o["eventTime"])
	if raw, exists := o["eventVersion"]; exists && raw != nil && rec.SchemaVersion == "" {
		return Rejected, "invalid CloudTrail eventVersion"
	}
	rec.Region = normalizeRegion(o.str("awsRegion"))
	if account := o.str("recipientAccountId"); validAccount(account) {
		rec.Account = account
	}
	if !supportedVersion(rec.SchemaVersion) {
		// Never allow a new, unsupported schema to join the existing identity
		// conflict set merely because it contains a familiar field name.
		rec.SourceID = ""
		return Unsupported, "unsupported CloudTrail schema version"
	}
	if !validIdentifier(rec.SourceID, 256) || !validIdentifier(rec.Operation, 256) || rec.ObservedAt.IsZero() {
		return Rejected, "CloudTrail event requires an identifier, operation and valid event time"
	}
	rec.Kind = domain.Audit
	identity := o.nested("userIdentity")
	rec.Actor = firstNonempty(identity.str("arn"), identity.str("principalId"), identity.str("invokedBy"), identity.str("userName"))
	rec.RequestID = o.str("requestID")
	rec.SharedEventID = o.str("sharedEventID")
	rec.Outcome = "unknown"
	switch {
	case o.str("errorCode") != "" || o.str("errorMessage") != "":
		rec.Outcome = "failed"
	case o.str("eventSource") != "" && (o.str("eventType") == "" || o.str("eventType") == "AwsApiCall"):
		rec.Outcome = "succeeded"
	}
	rec.Resources = cloudTrailResources(*rec, o)
	return Accepted, ""
}

// A resource entry's owner or ARN can differ from the event recipient. Only
// interpret identifiers and request fields with documented resource semantics.
func cloudTrailResources(rec domain.Record, o object) []domain.ResourceKey {
	seen := make(map[domain.ResourceKey]bool)
	keys := make([]domain.ResourceKey, 0)
	add := func(key domain.ResourceKey, ok bool) {
		if ok && !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	entries, _ := o["resources"].([]any)
	for _, value := range entries {
		entry, ok := value.(object)
		if !ok {
			continue
		}
		arnString := firstNonempty(entry.str("ARN"), entry.str("arn"))
		explicit, ok := parseARN(arnString)
		if !ok {
			continue
		}
		account := firstNonempty(explicit.account, entry.str("accountId"), rec.Account)
		region := firstNonempty(explicit.region, rec.Region)
		resourceType, id := arnResource(explicit, arnString)
		if configuredType := entry.str("type"); configuredType != "" && configuredType != resourceType {
			continue
		}
		add(resourceKey(account, region, resourceType, id))
	}
	params := o.nested("requestParameters")
	addRequest := func(resourceType, id string) {
		for _, key := range keys {
			if key.Type == resourceType && key.ID == id {
				return
			}
		}
		// Shared deliveries identify an event recipient. Only an explicitly
		// scoped resource entry can identify the owner across accounts.
		if rec.SharedEventID == "" {
			add(resourceKey(rec.Account, rec.Region, resourceType, id))
		}
	}
	service := o.str("eventSource")
	switch service {
	case "s3.amazonaws.com":
		switch rec.Operation {
		case "PutBucketPublicAccessBlock", "DeleteBucketPublicAccessBlock", "PutBucketEncryption", "DeleteBucketEncryption",
			"PutBucketPolicy", "DeleteBucketPolicy", "PutBucketAcl", "PutBucketVersioning", "CreateBucket", "DeleteBucket":
			addRequest("AWS::S3::Bucket", params.str("bucketName"))
		}
	case "ec2.amazonaws.com":
		switch rec.Operation {
		case "AuthorizeSecurityGroupIngress", "RevokeSecurityGroupIngress", "AuthorizeSecurityGroupEgress",
			"RevokeSecurityGroupEgress", "ModifySecurityGroupRules", "DeleteSecurityGroup":
			addRequest("AWS::EC2::SecurityGroup", params.str("groupId"))
		case "ModifyInstanceMetadataOptions", "ModifyInstanceAttribute":
			addRequest("AWS::EC2::Instance", params.str("instanceId"))
		}
	}
	return keys
}

func arnResource(value arn, raw string) (resourceType, id string) {
	category, identifier, _ := strings.Cut(value.resource, "/")
	switch value.service {
	case "s3":
		if identifier == "" && !strings.ContainsAny(category, ":/") {
			return "AWS::S3::Bucket", category
		}
	case "ec2":
		switch category {
		case "instance":
			return "AWS::EC2::Instance", identifier
		case "security-group":
			return "AWS::EC2::SecurityGroup", identifier
		case "vpc":
			return "AWS::EC2::VPC", identifier
		case "subnet":
			return "AWS::EC2::Subnet", identifier
		}
	case "iam":
		// IAM ARNs carry names and paths, whereas AWS Config IDs can be
		// immutable service IDs. Preserve the ARN without conflating them.
		switch category {
		case "role":
			return "AWS::IAM::Role", raw
		case "user":
			return "AWS::IAM::User", raw
		case "policy":
			return "AWS::IAM::Policy", raw
		}
	case "rds":
		if strings.HasPrefix(value.resource, "db:") {
			return "AWS::RDS::DBInstance", raw
		}
	case "cloudtrail":
		if category == "trail" {
			return "AWS::CloudTrail::Trail", raw
		}
	}
	return "", ""
}
