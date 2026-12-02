package analysis

import (
	"cmp"
	"slices"
	"time"

	"chronos/internal/domain"
)

type Reason struct {
	Code        string `json:"code"`
	Description string `json:"description"`
}

type Association struct {
	Category string             `json:"category"`
	Event    domain.Record      `json:"event"`
	Resource domain.ResourceKey `json:"resource"`
	Evidence []domain.Ref       `json:"evidence"`
	Reasons  []Reason           `json:"reasons"`
}

const fallbackWindow = time.Hour

var operations = map[string][]string{
	"AWS::S3::Bucket":         {"CreateBucket", "DeleteBucket", "PutPublicAccessBlock", "DeletePublicAccessBlock", "PutBucketPublicAccessBlock", "DeleteBucketPublicAccessBlock", "PutBucketEncryption", "DeleteBucketEncryption", "PutBucketPolicy", "DeleteBucketPolicy", "PutBucketAcl", "PutBucketTagging"},
	"AWS::EC2::Instance":      {"RunInstances", "TerminateInstances", "ModifyInstanceAttribute", "ModifyInstanceMetadataOptions", "StartInstances", "StopInstances"},
	"AWS::EC2::SecurityGroup": {"CreateSecurityGroup", "DeleteSecurityGroup", "AuthorizeSecurityGroupIngress", "RevokeSecurityGroupIngress", "AuthorizeSecurityGroupEgress", "RevokeSecurityGroupEgress", "ModifySecurityGroupRules"},
	"AWS::EC2::VPC":           {"CreateVpc", "DeleteVpc", "ModifyVpcAttribute"},
	"AWS::EC2::Subnet":        {"CreateSubnet", "DeleteSubnet", "ModifySubnetAttribute"},
	"AWS::IAM::Role":          {"CreateRole", "DeleteRole", "AttachRolePolicy", "DetachRolePolicy", "PutRolePolicy", "DeleteRolePolicy", "UpdateAssumeRolePolicy"},
	"AWS::IAM::User":          {"CreateUser", "DeleteUser", "AttachUserPolicy", "DetachUserPolicy", "PutUserPolicy", "DeleteUserPolicy"},
	"AWS::IAM::Policy":        {"CreatePolicy", "DeletePolicy", "CreatePolicyVersion", "DeletePolicyVersion", "SetDefaultPolicyVersion"},
	"AWS::RDS::DBInstance":    {"CreateDBInstance", "ModifyDBInstance", "DeleteDBInstance", "StartDBInstance", "StopDBInstance"},
	"AWS::CloudTrail::Trail":  {"CreateTrail", "UpdateTrail", "DeleteTrail", "StartLogging", "StopLogging", "PutEventSelectors"},
}

// Correlate collects independently plausible audit records. A direct match
// describes a source relationship, and strong classifies evidence alignment.
// Neither category proves that the actor caused an observed configuration.
func Correlate(state domain.ResourceState, audit []domain.Record) []Association {
	out := make([]Association, 0)
	if state.ObservedAt.IsZero() || state.Provenance == "unknown" || state.Provenance == "conflicting" {
		return out
	}
	from := state.ObservedAt.Add(-fallbackWindow)
	bracket := state.PreviousAt != nil && state.PreviousAt.Before(state.ObservedAt)
	if bracket {
		from = *state.PreviousAt
	}
	shared := make(map[string]bool)
	selected := make(map[string]bool)
	for _, event := range audit {
		if event.Kind != domain.Audit || event.Provider != state.Key.Provider || event.ID == "" || event.ObservedAt.IsZero() {
			continue
		}
		if selected[event.ID] {
			continue
		}
		resourceMatch := slices.Contains(event.Resources, state.Key)
		scopeMatch := event.Account == state.Key.Account && (event.Region == state.Key.Region || state.Key.Region == "global")
		linked := (scopeMatch || resourceMatch) && slices.Contains(state.RelatedEvents, event.SourceID)
		inWindow := event.ObservedAt.After(from) && !event.ObservedAt.After(state.ObservedAt)
		if !linked && !(resourceMatch && scopeMatch && inWindow) {
			continue
		}
		reasons := make([]Reason, 0, 7)
		if linked {
			reasons = append(reasons, Reason{"linked_event_id", "The configuration observation references this CloudTrail event ID."})
		}
		if resourceMatch {
			reasons = append(reasons, Reason{"resource_identity", "The record names the same provider, scoped account, region, type and resource ID."})
		}
		if scopeMatch {
			reasons = append(reasons, Reason{"event_scope", "The audit account and region agree with the recorded resource scope."})
		}
		if bracket && inWindow {
			reasons = append(reasons, Reason{"observation_window", "The activity falls after the preceding capture and at or before the selected capture."})
		} else if inWindow {
			reasons = append(reasons, Reason{"lookback_window", "The activity falls within the bounded lookback for an observation with no preceding capture."})
		}
		readOnly := auditReadOnly(event)
		matchingOperation := slices.Contains(operations[state.Key.Type], event.Operation)
		if matchingOperation {
			reasons = append(reasons, Reason{"related_operation", "The operation is in the supported configuration or lifecycle category for this resource type."})
		}
		switch event.Outcome {
		case "succeeded":
			reasons = append(reasons, Reason{"recorded_success", "The audit record reports a successful operation."})
		case "failed":
			reasons = append(reasons, Reason{"recorded_failure", "The audit record reports a failed attempt."})
		default:
			reasons = append(reasons, Reason{"unknown_outcome", "The success of the recorded operation is unknown."})
		}
		if readOnly {
			reasons = append(reasons, Reason{"read_only", "The audit record identifies read-only activity."})
		}
		category := "possible"
		switch {
		case event.IdentityConflict:
			category = "insufficient"
			reasons = append(reasons, Reason{"audit_conflict", "The audit record identity has incompatible versions."})
		case linked:
			category = "direct"
		case event.Outcome == "failed" || readOnly:
			category = "insufficient"
		case event.Outcome == "succeeded" && matchingOperation && bracket:
			category = "strong"
		}
		if event.SharedEventID != "" && category != "insufficient" {
			shared[event.SharedEventID] = true
		}
		selected[event.ID] = true
		out = append(out, associate(state, event, category, reasons))
	}
	for _, event := range audit {
		if event.Kind != domain.Audit || event.Provider != state.Key.Provider ||
			event.ID == "" || selected[event.ID] || !shared[event.SharedEventID] ||
			!event.ObservedAt.After(from) || event.ObservedAt.After(state.ObservedAt) {
			continue
		}
		category := "possible"
		if event.Outcome == "failed" || event.IdentityConflict || auditReadOnly(event) {
			category = "insufficient"
		}
		selected[event.ID] = true
		out = append(out, associate(state, event, category, []Reason{
			{"shared_event_id", "CloudTrail reports a shared event identifier also present on a relevant candidate."},
			{"cross_scope_context", "This record contributes related audit context within the observation window."},
		}))
	}
	priority := map[string]int{"direct": 0, "strong": 1, "possible": 2, "insufficient": 3}
	slices.SortFunc(out, func(a, b Association) int {
		return cmp.Or(cmp.Compare(priority[a.Category], priority[b.Category]), b.Event.ObservedAt.Compare(a.Event.ObservedAt), cmp.Compare(a.Event.ID, b.Event.ID))
	})
	return out
}

func auditReadOnly(record domain.Record) bool {
	switch object(record.Attributes)["readOnly"] {
	case true, "true":
		return true
	default:
		return false
	}
}

func associate(state domain.ResourceState, event domain.Record, category string, reasons []Reason) Association {
	refs := slices.Clone(state.Evidence)
	if event.Evidence.ArtifactID != "" && !slices.Contains(refs, event.Evidence) {
		refs = append(refs, event.Evidence)
	}
	reasons = append(reasons, Reason{"causation_unestablished", "The evidence does not establish the exact time or cause of a configuration change."})
	return Association{Category: category, Event: event, Resource: state.Key, Evidence: refs, Reasons: reasons}
}
