package analysis

import (
	"bytes"
	"cmp"
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"chronos/internal/domain"
	"chronos/internal/jsonvalue"
)

const maxFieldChanges = 500

type Point struct {
	At       time.Time `json:"at"`
	Revision int64     `json:"revision"`
}

type Comparison struct {
	Before           Point            `json:"before"`
	After            Point            `json:"after"`
	KnowledgeChanged bool             `json:"knowledgeChanged"`
	CoverageChanged  bool             `json:"coverageChanged"`
	Changes          []ResourceChange `json:"changes"`
}

type StateSummary struct {
	Name               string       `json:"name,omitempty"`
	Status             string       `json:"status"`
	Provenance         string       `json:"provenance"`
	Lifecycle          string       `json:"lifecycle,omitempty"`
	ObservedAt         time.Time    `json:"observedAt,omitzero"`
	Evidence           []domain.Ref `json:"evidence"`
	Conflicts          []string     `json:"conflicts,omitempty"`
	Unknown            []string     `json:"unknown,omitempty"`
	Frequency          string       `json:"frequency,omitempty"`
	RelationshipsKnown bool         `json:"relationshipsKnown"`
}

type ResourceChange struct {
	Key                    domain.ResourceKey   `json:"key"`
	ResourceID             string               `json:"resourceId"`
	Kind                   string               `json:"kind"`
	Basis                  string               `json:"basis"`
	Before                 *StateSummary        `json:"before"`
	After                  *StateSummary        `json:"after"`
	LifecycleChanged       bool                 `json:"lifecycleChanged"`
	EvidenceQualityChanged bool                 `json:"evidenceQualityChanged"`
	Configuration          []FieldChange        `json:"configuration"`
	Supplementary          []FieldChange        `json:"supplementary"`
	Relationships          []RelationshipChange `json:"relationships"`
	Findings               []FindingChange      `json:"findings"`
	Truncated              bool                 `json:"truncated"`
}

type FieldValue struct {
	Present bool `json:"present"`
	Value   any  `json:"value"`
}

type FieldChange struct {
	Path   string     `json:"path"`
	Before FieldValue `json:"before"`
	After  FieldValue `json:"after"`
}

type RelationshipChange struct {
	Kind         string          `json:"kind"`
	Relationship domain.Relation `json:"relationship"`
}

type FindingChange struct {
	RuleID   string       `json:"ruleId"`
	Version  int          `json:"version"`
	Kind     string       `json:"kind"`
	Before   string       `json:"before,omitempty"`
	After    string       `json:"after,omitempty"`
	Evidence []domain.Ref `json:"evidence"`
}

// Compare reports changes in selected views. A missing or unknown prior
// resource never establishes that it was first created in the interval.
func Compare(before, after domain.Snapshot) Comparison {
	knowledgeChanged := before.Revision != after.Revision
	basis := "observation"
	if knowledgeChanged && before.At.Equal(after.At) {
		basis = "knowledge"
	} else if knowledgeChanged {
		basis = "mixed"
	}
	result := Comparison{
		Before: Point{before.At, before.Revision}, After: Point{after.At, after.Revision},
		KnowledgeChanged: knowledgeChanged, CoverageChanged: !reflect.DeepEqual(before.Coverage, after.Coverage),
		Changes: []ResourceChange{},
	}
	left, right := indexed(before.Resources), indexed(after.Resources)
	ids := make([]string, 0, len(left)+len(right))
	for id := range left {
		ids = append(ids, id)
	}
	for id := range right {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range slices.Compact(ids) {
		change, changed := compareResource(left[id], right[id], id, basis)
		if changed {
			result.Changes = append(result.Changes, change)
		}
	}
	return result
}

func indexed(states []domain.ResourceState) map[string]*domain.ResourceState {
	out := make(map[string]*domain.ResourceState, len(states))
	for i := range states {
		out[states[i].Key.Key()] = &states[i]
	}
	return out
}

func summary(s *domain.ResourceState) *StateSummary {
	if s == nil {
		return nil
	}
	return &StateSummary{
		Name: s.Name, Status: s.Status, Provenance: s.Provenance, Lifecycle: s.Lifecycle,
		ObservedAt: s.ObservedAt, Evidence: s.Evidence, Conflicts: s.Conflicts, Unknown: s.Unknown, Frequency: s.Frequency,
		RelationshipsKnown: relationshipsKnown(s),
	}
}

func compareResource(before, after *domain.ResourceState, id, basis string) (ResourceChange, bool) {
	key := domain.ResourceKey{}
	var a, b domain.ResourceState
	if before != nil {
		a, key = *before, before.Key
	}
	if after != nil {
		b, key = *after, after.Key
	}
	config, configTruncated := compareJSON(a.Configuration, b.Configuration, false)
	supplementary, supplementalTruncated := compareJSON(a.Supplementary, b.Supplementary, true)
	relations := compareRelations(before, after)
	findings := compareFindings(before, after)
	lifecycleChanged := a.Lifecycle != "" && b.Lifecycle != "" && a.Lifecycle != b.Lifecycle
	qualityChanged := a.Provenance != b.Provenance || a.Frequency != b.Frequency ||
		!slices.Equal(a.Conflicts, b.Conflicts) || !slices.Equal(a.Unknown, b.Unknown) ||
		relationshipsKnown(before) != relationshipsKnown(after)
	kind := "modified"
	switch {
	case a.Status == "present" && b.Status == "deleted":
		kind = "removed"
	case a.Status == "deleted" && b.Status == "present":
		kind = "added"
	case !known(a.Status) && known(b.Status):
		kind = "unknown_to_known"
	case known(a.Status) && !known(b.Status):
		kind = "known_to_unknown"
	}
	changed := kind != "modified" || (before == nil) != (after == nil) ||
		a.Name != b.Name || a.Status != b.Status || lifecycleChanged || qualityChanged ||
		len(config)+len(supplementary)+len(relations)+len(findings) > 0
	return ResourceChange{
		Key: key, ResourceID: id, Kind: kind, Basis: basis, Before: summary(before), After: summary(after),
		LifecycleChanged: lifecycleChanged, EvidenceQualityChanged: qualityChanged,
		Configuration: config, Supplementary: supplementary, Relationships: relations, Findings: findings,
		Truncated: configTruncated || supplementalTruncated,
	}, changed
}

func known(status string) bool { return status == "present" || status == "deleted" }

func compareJSON(a, b json.RawMessage, supplementary bool) ([]FieldChange, bool) {
	if bytes.Equal(a, b) {
		return []FieldChange{}, false
	}
	left, ea := jsonvalue.Decode(a)
	right, eb := jsonvalue.Decode(b)
	if supplementary {
		left, right = decodeSupplementary(left), decodeSupplementary(right)
	}
	out := fieldDiff{changes: []FieldChange{}}
	out.walk("", FieldValue{ea == nil, left}, FieldValue{eb == nil, right}, 0)
	return out.changes, out.truncated
}

func decodeSupplementary(value any) any {
	m, ok := value.(map[string]any)
	if !ok {
		return value
	}
	// AWS Config API serializes these structures. Compare recognized values
	// by JSON shape while retaining the original bytes in the vault.
	for _, key := range []string{"PublicAccessBlockConfiguration", "ServerSideEncryptionConfiguration", "TrailStatus"} {
		if decoded := decodedObject(m[key]); decoded != nil {
			m[key] = decoded
		}
	}
	return m
}

type fieldDiff struct {
	changes   []FieldChange
	truncated bool
}

func (out *fieldDiff) walk(path string, a, b FieldValue, depth int) {
	if out.truncated || !a.Present && !b.Present {
		return
	}
	if a.Present && b.Present {
		if left, ok := a.Value.(map[string]any); ok && depth < 128 {
			if right, ok := b.Value.(map[string]any); ok {
				out.objects(path, left, right, depth)
				return
			}
		}
		if left, ok := a.Value.([]any); ok && depth < 128 {
			if right, ok := b.Value.([]any); ok {
				out.arrays(path, left, right, depth)
				return
			}
		}
		if jsonvalue.Equal(a.Value, b.Value) {
			return
		}
	}
	if len(out.changes) == maxFieldChanges {
		out.truncated = true
		return
	}
	out.changes = append(out.changes, FieldChange{Path: path, Before: a, After: b})
}

var jsonPointer = strings.NewReplacer("~", "~0", "/", "~1")

func (out *fieldDiff) objects(path string, left, right map[string]any, depth int) {
	keys := make([]string, 0, len(left)+len(right))
	for k := range left {
		keys = append(keys, k)
	}
	for k := range right {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range slices.Compact(keys) {
		before, inLeft := left[k]
		after, inRight := right[k]
		out.walk(path+"/"+jsonPointer.Replace(k), FieldValue{inLeft, before}, FieldValue{inRight, after}, depth+1)
		if out.truncated {
			return
		}
	}
}

func (out *fieldDiff) arrays(path string, left, right []any, depth int) {
	for i := range max(len(left), len(right)) {
		var before, after FieldValue
		if i < len(left) {
			before = FieldValue{true, left[i]}
		}
		if i < len(right) {
			after = FieldValue{true, right[i]}
		}
		out.walk(path+"/"+strconv.Itoa(i), before, after, depth+1)
		if out.truncated {
			return
		}
	}
}

func relationshipsKnown(state *domain.ResourceState) bool {
	return state != nil && (state.Status == "deleted" || state.Status == "present" && state.Relationships != nil)
}

func compareRelations(a, b *domain.ResourceState) []RelationshipChange {
	left, right := relationshipSet(a), relationshipSet(b)
	result := make([]RelationshipChange, 0)
	for relation := range left {
		if !right[relation] {
			kind := "removed"
			if !relationshipsKnown(b) {
				kind = "uncertain"
			}
			result = append(result, RelationshipChange{Kind: kind, Relationship: relation})
		}
	}
	for relation := range right {
		if !left[relation] {
			kind := "added"
			if !relationshipsKnown(a) {
				kind = "observed"
			}
			result = append(result, RelationshipChange{Kind: kind, Relationship: relation})
		}
	}
	slices.SortFunc(result, func(a, b RelationshipChange) int {
		return cmp.Or(cmp.Compare(a.Relationship.Target.Key(), b.Relationship.Target.Key()), cmp.Compare(a.Relationship.Type, b.Relationship.Type), cmp.Compare(a.Kind, b.Kind))
	})
	return result
}

func relationshipSet(state *domain.ResourceState) map[domain.Relation]bool {
	set := make(map[domain.Relation]bool)
	if state != nil && state.Status == "present" {
		for _, relation := range state.Relationships {
			set[relation] = true
		}
	}
	return set
}

func compareFindings(before, after *domain.ResourceState) []FindingChange {
	items := make(map[string]FindingChange)
	if before != nil {
		for _, finding := range runRules(*before) {
			items[finding.RuleID] = FindingChange{RuleID: finding.RuleID, Version: finding.Version, Before: finding.Outcome, Evidence: slices.Clone(finding.Evidence)}
		}
	}
	if after != nil {
		for _, finding := range runRules(*after) {
			item := items[finding.RuleID]
			item.RuleID, item.Version, item.After = finding.RuleID, finding.Version, finding.Outcome
			for _, ref := range finding.Evidence {
				if !slices.Contains(item.Evidence, ref) {
					item.Evidence = append(item.Evidence, ref)
				}
			}
			items[finding.RuleID] = item
		}
	}
	out := make([]FindingChange, 0)
	for _, item := range items {
		if item.Before == item.After {
			continue
		}
		switch {
		case item.After == fail:
			item.Kind = "new"
		case item.Before == fail && item.After == pass:
			item.Kind = "resolved"
		case item.After == notApplicable:
			item.Kind = "no_longer_applicable"
		case item.After == unknown || item.After == "":
			item.Kind = "indeterminate"
		default:
			item.Kind = "outcome_changed"
		}
		out = append(out, item)
	}
	slices.SortFunc(out, func(a, b FindingChange) int { return cmp.Compare(a.RuleID, b.RuleID) })
	return out
}
