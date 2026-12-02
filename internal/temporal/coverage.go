package temporal

import (
	"cmp"
	"slices"
	"time"

	"chronos/internal/domain"
)

type coverageScope struct {
	account  string
	region   string
	resource string
}

func gap(status string) bool {
	switch status {
	case "stopped", "failure", "resource_not_recorded", "conflicting":
		return true
	default:
		return false
	}
}

// CoverageAt selects recorder reports independently from resource state. It
// retains the most recent reported gap so recording resumption does not make
// a pre-gap capture current. No result constitutes full recording coverage.
func CoverageAt(records []domain.Record, at time.Time, revision int64) []domain.CoverageState {
	at = Instant(at)
	groups := make(map[coverageScope][]domain.Record)
	for _, record := range records {
		if record.Kind != domain.Coverage || record.Revision > revision || record.ObservedAt.IsZero() ||
			Instant(record.ObservedAt).After(at) || record.Account == "" || record.Region == "" {
			continue
		}
		scope := coverageScope{account: record.Account, region: record.Region}
		if len(record.Resources) > 0 {
			scope.resource = record.Resources[0].Key()
		}
		groups[scope] = append(groups[scope], record)
	}
	scopes := make([]coverageScope, 0, len(groups))
	for scope := range groups {
		scopes = append(scopes, scope)
	}
	slices.SortFunc(scopes, func(a, b coverageScope) int {
		return cmp.Or(cmp.Compare(a.account, b.account), cmp.Compare(a.region, b.region), cmp.Compare(a.resource, b.resource))
	})
	out := make([]domain.CoverageState, 0, len(groups))
	for _, scope := range scopes {
		group := groups[scope]
		slices.SortFunc(group, observationOrder)
		var item domain.CoverageState
		item.Account, item.Region = scope.account, scope.region
		if scope.resource != "" {
			key := group[0].Resources[0]
			item.Resource = &key
		}
		for i := 0; i < len(group); {
			record := group[i]
			instant := Instant(record.ObservedAt)
			item.ObservedAt, item.Evidence = instant, record.Evidence
			item.Status, item.Frequency = record.Status, record.Frequency
			if record.IdentityConflict {
				item.Status = "conflicting"
			}
			refs := []domain.Ref{record.Evidence}
			i++
			for i < len(group) && Instant(group[i].ObservedAt).Equal(instant) {
				if group[i].Status != item.Status || group[i].Frequency != item.Frequency || group[i].IdentityConflict {
					item.Status = "conflicting"
				}
				refs = append(refs, group[i].Evidence)
				i++
			}
			if gap(item.Status) {
				if item.GapAt == nil || item.GapUntil != nil {
					item.GapAt = &instant
					item.GapEvidence = evidenceRefs(refs)
					item.GapUntil = nil
				}
			} else if item.Status == "recording" && item.GapAt != nil && item.GapUntil == nil {
				item.GapUntil = &instant
			}
		}
		out = append(out, item)
	}
	return out
}

// WithCoverage invalidates extrapolation through a known recording gap.
// An exact capture still speaks for its own instant during incomplete recording.
func WithCoverage(state domain.ResourceState, coverage []domain.CoverageState) domain.ResourceState {
	if state.Provenance != "last_known" && state.Provenance != "unknown" {
		return state
	}
	var supporting []domain.Ref
	affected := false
	for _, item := range coverage {
		if item.Account != state.Key.Account || item.Region != state.Key.Region {
			continue
		}
		if item.Resource != nil && *item.Resource != state.Key {
			continue
		}
		if state.Provenance == "unknown" && item.Resource == nil {
			continue
		}
		ongoing := gap(item.Status)
		if item.Status == "resource_not_recorded" && state.ObservedAt.After(item.ObservedAt) {
			continue
		}
		knownGapAfterCapture := item.GapUntil != nil && state.ObservedAt.Before(*item.GapUntil)
		if ongoing || knownGapAfterCapture {
			affected = true
			supporting = append(supporting, item.Evidence)
			supporting = append(supporting, item.GapEvidence...)
		}
	}
	if !affected {
		return state
	}
	state.Status, state.Provenance = "unknown", "unknown"
	state.Configuration, state.Supplementary = nil, nil
	state.Relationships, state.RelatedEvents = nil, nil
	state.Lifecycle = ""
	state.Unknown = append(slices.Clone(state.Unknown), "A recorded coverage gap limits this reconstruction.")
	state.Evidence = evidenceRefs(append(slices.Clone(state.Evidence), supporting...))
	return state
}
