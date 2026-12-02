package ingestion

import (
	"encoding/json"
	"fmt"
	"strings"

	"chronos/internal/domain"
)

func configItem(rec *domain.Record, o object) (string, string) {
	rec.SchemaVersion = o.str("version")
	rec.ObservedAt, _ = observationTime(o["configurationItemCaptureTime"])
	rec.Account = firstNonempty(o.str("accountId"), o.str("awsAccountId"))
	if other := o.str("awsAccountId"); other != "" && other != rec.Account {
		return Rejected, "AWS Config account identifiers disagree"
	}
	recordedRegion := normalizeRegion(o.str("awsRegion"))
	rec.Region = recordedRegion
	rec.Name = o.str("resourceName")
	rec.Operation = o.str("configurationItemStatus")
	rec.Status = rec.Operation
	rec.Frequency = frequency(o)
	resourceType := o.str("resourceType")
	key, ok := resourceKey(rec.Account, rec.Region, resourceType, o.str("resourceId"))
	if !ok || rec.ObservedAt.IsZero() {
		return Rejected, "AWS Config item requires a scoped resource identifier and valid capture time"
	}
	rec.Region = key.Region
	rec.Resources = []domain.ResourceKey{key}
	if id := o.scalarID("configurationStateId"); validIdentifier(id, 256) {
		rec.SourceID = key.Key() + ":state:" + id
	} else {
		// With an identifier omitted, preserve divergent captures at the same
		// timestamp as conflicts rather than choosing by import order.
		rec.SourceID = key.Key() + ":capture:" + rec.ObservedAt.Format("2006-01-02T15:04:05.999999Z")
	}
	if raw, exists := o["version"]; exists && raw != nil && rec.SchemaVersion == "" {
		return Rejected, "invalid AWS Config version"
	}
	if !supportedVersion(rec.SchemaVersion) {
		return Unsupported, "unsupported AWS Config schema version"
	}
	if _, supported := supportedTypes[resourceType]; !supported {
		return Unsupported, "unsupported AWS Config resource type"
	}

	switch rec.Status {
	case "OK", "ResourceDiscovered":
		rec.Kind = domain.Configuration
		var err error
		if rec.Configuration, err = configJSON(o); err != nil {
			return Rejected, err.Error()
		}
		if rec.Relationships, err = configRelationships(o, key.Account, recordedRegion); err != nil {
			return Rejected, err.Error()
		}
	case "ResourceDeleted", "ResourceDeletedNotRecorded":
		rec.Kind = domain.Deletion
	case "ResourceNotRecorded":
		rec.Kind = domain.Coverage
		rec.Status = "resource_not_recorded"
	case "":
		return Rejected, "AWS Config item requires configurationItemStatus"
	default:
		return Unsupported, "unsupported AWS Config item status"
	}
	return Accepted, ""
}

func configJSON(o object) (json.RawMessage, error) {
	value, exists := o["configuration"]
	if !exists {
		return nil, nil
	}
	if encoded, ok := value.(string); ok {
		var err error
		value, err = decodeValue([]byte(encoded))
		if err != nil {
			return nil, fmt.Errorf("invalid serialized AWS Config configuration: %w", err)
		}
	}
	if _, ok := value.(object); !ok && value != nil {
		return nil, fmt.Errorf("AWS Config configuration must be an object or null")
	}
	return json.Marshal(value)
}

func configRelationships(o object, account, region string) ([]domain.Relation, error) {
	value := o["relationships"]
	if value == nil {
		return nil, nil
	}
	entries, ok := value.([]any)
	if !ok {
		return nil, fmt.Errorf("AWS Config relationships must be an array")
	}
	seen := make(map[domain.Relation]bool)
	relations := make([]domain.Relation, 0, len(entries))
	for _, entry := range entries {
		r, ok := entry.(object)
		if !ok {
			return nil, fmt.Errorf("AWS Config relationship must be an object")
		}
		// AWS Config may omit resource identity/name fields. Leave the list
		// unknown when an endpoint cannot be identified safely.
		relationType := r.str("relationshipName")
		target, ok := resourceKey(account, region, r.str("resourceType"), r.str("resourceId"))
		if !ok || !validIdentifier(relationType, 256) {
			return nil, nil
		}
		relation := domain.Relation{Target: target, Type: relationType}
		if !seen[relation] {
			seen[relation] = true
			relations = append(relations, relation)
		}
	}
	return relations, nil
}

func frequency(o object) string {
	switch f := o.str("recordingFrequency"); f {
	case "CONTINUOUS", "DAILY":
		return f
	}
	return ""
}

func recorderStatus(rec *domain.Record, o object) (string, string) {
	rec.Operation = "DescribeConfigurationRecorderStatus"
	rec.Kind = domain.Coverage
	rec.Frequency = frequency(o)
	rec.Name = o.str("name")
	arnText := o.str("arn")
	value, ok := parseARN(arnText)
	if !ok || !validIdentifier(arnText, 1000) || value.service != "config" || !strings.HasPrefix(value.resource, "configuration-recorder/") ||
		!validAccount(value.account) || normalizeRegion(value.region) == "" {
		return Unsupported, "recorder status needs a scoped AWS Config recorder ARN"
	}
	rec.Account, rec.Region = value.account, normalizeRegion(value.region)
	if o.str("servicePrincipal") != "" {
		return Unsupported, "service-linked recorder status does not establish account and region coverage"
	}
	recording, known := o["recording"].(bool)
	if !known {
		return Rejected, "recorder status requires a recording flag"
	}
	if recording {
		rec.Status = "recording"
		rec.ObservedAt, _ = observationTime(o["lastStartTime"])
		failureAt, valid := observationTime(o["lastStatusChangeTime"])
		if strings.EqualFold(o.str("lastStatus"), "Failure") && valid && !failureAt.Before(rec.ObservedAt) {
			rec.Status, rec.ObservedAt = "failure", failureAt
		}
	} else {
		rec.Status = "stopped"
		rec.ObservedAt, _ = observationTime(o["lastStopTime"])
	}
	if rec.ObservedAt.IsZero() {
		return Rejected, "recorder status requires a valid transition time"
	}
	rec.SourceID = arnText + ":" + rec.Status + ":" + rec.ObservedAt.Format("2006-01-02T15:04:05.999999Z")
	return Accepted, ""
}
