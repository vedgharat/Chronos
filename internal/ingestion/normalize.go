package ingestion

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"chronos/internal/domain"
)

func normalize(raw json.RawMessage, locator, envelope string) Item {
	item := Item{Locator: locator, Disposition: Rejected}
	value, err := decodeValue(raw)
	if err != nil {
		item.Reason = err.Error()
		return item
	}
	o, ok := value.(object)
	if !ok || len(o) == 0 {
		item.Reason = "evidence record must be a nonempty JSON object"
		return item
	}
	source := ""
	switch {
	case envelope == "Events", envelope == "events", o["CloudTrailEvent"] != nil:
		evt, err := decodeValue([]byte(o.str("CloudTrailEvent")))
		var isObject bool
		trail, isObject := evt.(object)
		if err != nil || !isObject || len(trail) == 0 {
			item.Reason = "LookupEvents entry lacks a valid serialized CloudTrailEvent"
			return item
		}
		item.Locator += "/CloudTrailEvent"
		if wrapperID := o.str("EventId"); wrapperID != "" && wrapperID != trail.str("eventID") {
			item.Reason = "LookupEvents identifiers disagree"
			return item
		}
		o, source = trail, "cloudtrail"
	case envelope == "Records", o["eventID"] != nil, o["eventSource"] != nil:
		source = "cloudtrail"
	case envelope == "ConfigurationRecordersStatus", envelope == "configurationRecordersStatus", o["recording"] != nil:
		source = "aws-config-recorder"
	case envelope == "configurationItems", envelope == "ConfigurationItems", o["configurationItemCaptureTime"] != nil, o["configurationItemStatus"] != nil:
		source = "aws-config"
	}

	canonical, err := json.Marshal(o)
	if err != nil {
		item.Reason = "record cannot be encoded"
		return item
	}
	hash := sha256.Sum256(canonical)
	record := domain.Record{
		Provider:       "aws",
		Source:         source,
		Attributes:     canonical,
		AdapterVersion: "aws-json-v1",
		Fingerprint:    hex.EncodeToString(hash[:]),
	}
	switch source {
	case "cloudtrail":
		item.Disposition, item.Reason = cloudTrail(&record, o)
	case "aws-config-recorder":
		record.Source = "aws-config"
		item.Disposition, item.Reason = recorderStatus(&record, o)
	case "aws-config":
		item.Disposition, item.Reason = configItem(&record, o)
	default:
		record.Source = "unknown"
		item.Disposition, item.Reason = Unsupported, "unrecognized evidence record format"
	}
	if item.Disposition == Unsupported {
		record.Kind = domain.Unsupported
		if record.SourceID == "" {
			record.SourceID = "hash:" + record.Fingerprint
		}
	}
	item.Record = record
	return item
}
