package temporal

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"time"

	"chronos/internal/domain"
	"chronos/internal/jsonvalue"
)

// Minimum is the first RFC 3339 instant Chronos admits on its observation axis.
var Minimum = time.Date(1, time.January, 1, 0, 0, 0, 0, time.UTC)

func Instant(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

func stateObservation(r domain.Record) bool {
	return (r.Kind == domain.Configuration || r.Kind == domain.Deletion) && r.Outcome != "failed" && scoped(r)
}

func scoped(r domain.Record) bool {
	return len(r.Resources) == 1 && r.Resources[0].ID != "" && !r.ObservedAt.IsZero()
}

// IdentifiesResource reports whether the record belongs in a resource's
// history. A not-recorded marker establishes an identity and a coverage limit.
func IdentifiesResource(r domain.Record) bool {
	return stateObservation(r) || r.Kind == domain.Coverage && r.Status == "resource_not_recorded" && scoped(r)
}

type sourceIdentity struct {
	provider string
	source   string
	account  string
	region   string
	id       string
}

func identity(r domain.Record) sourceIdentity {
	return sourceIdentity{r.Provider, r.Source, r.Account, r.Region, r.SourceID}
}

type identityIndex map[sourceIdentity]identityVersions

type identityVersions struct {
	fingerprint string
	conflicting bool
	firstRef    domain.Ref
	refs        []domain.Ref
}

func indexSources(records []domain.Record, revision *int64) identityIndex {
	index := make(identityIndex)
	for _, record := range records {
		if record.Kind == domain.Unsupported || record.SourceID == "" || revision != nil && record.Revision > *revision {
			continue
		}
		key := identity(record)
		entry, exists := index[key]
		fingerprint := record.Fingerprint
		if fingerprint == "" {
			// The parser provides fingerprints. Directly constructed observations
			// can still be replayed without hashing ingestion metadata.
			semantic := record
			semantic.ID = ""
			semantic.Evidence = domain.Ref{}
			semantic.Revision = 0
			semantic.IngestedAt = time.Time{}
			semantic.IdentityConflict = false
			semantic.ObservedAt = Instant(semantic.ObservedAt)
			bytes, _ := json.Marshal(semantic)
			fingerprint = string(bytes)
		}
		if !exists {
			entry.fingerprint = fingerprint
			entry.firstRef = record.Evidence
		} else {
			if entry.refs == nil {
				entry.refs = []domain.Ref{entry.firstRef}
			}
			entry.refs = append(entry.refs, record.Evidence)
		}
		entry.conflicting = entry.conflicting || entry.fingerprint != fingerprint || record.IdentityConflict
		index[key] = entry
	}
	return index
}

func unknown(key domain.ResourceKey) domain.ResourceState {
	return domain.ResourceState{
		Key: key, Status: "unknown", Provenance: "unknown", Evidence: []domain.Ref{},
		Unknown: []string{"No configuration observation is eligible at this time."},
	}
}

type observationDetails struct {
	Supplementary json.RawMessage `json:"supplementaryConfiguration"`
	RelatedEvents []string        `json:"relatedEvents"`
}

func snapshot(record domain.Record) domain.ResourceState {
	var details observationDetails
	// Malformed supplementary data cannot establish any rule outcome.
	if json.Unmarshal(record.Attributes, &details) != nil {
		details = observationDetails{}
	}
	state := domain.ResourceState{
		Key: record.Resources[0], Name: record.Name, ObservedAt: Instant(record.ObservedAt),
		Status: "present", Provenance: "observed", Frequency: record.Frequency,
		Configuration: record.Configuration, Supplementary: details.Supplementary,
		RelatedEvents: details.RelatedEvents, Relationships: normalizedRelations(record.Relationships),
	}
	if record.Kind == domain.Deletion {
		state.Status = "deleted"
		state.Configuration, state.Supplementary, state.Relationships = nil, nil, nil
	}
	return state
}

func normalizedRelations(relations []domain.Relation) []domain.Relation {
	out := slices.Clone(relations)
	slices.SortFunc(out, func(a, b domain.Relation) int {
		return cmp.Or(cmp.Compare(a.Target.Key(), b.Target.Key()), cmp.Compare(a.Type, b.Type))
	})
	return slices.Compact(out)
}

func sameState(a, b domain.ResourceState) bool {
	return a.Status == b.Status && a.Name == b.Name && a.Frequency == b.Frequency &&
		(a.Relationships == nil) == (b.Relationships == nil) && slices.Equal(a.Relationships, b.Relationships) &&
		jsonvalue.EqualRaw(a.Configuration, b.Configuration) &&
		jsonvalue.EqualRaw(a.Supplementary, b.Supplementary)
}

func observationOrder(a, b domain.Record) int {
	return cmp.Or(Instant(a.ObservedAt).Compare(Instant(b.ObservedAt)), cmp.Compare(a.SourceID, b.SourceID),
		cmp.Compare(a.Fingerprint, b.Fingerprint), cmp.Compare(a.ID, b.ID),
		compareRef(a.Evidence, b.Evidence))
}

func compareRef(a, b domain.Ref) int {
	return cmp.Or(cmp.Compare(a.ArtifactID, b.ArtifactID), cmp.Compare(a.Locator, b.Locator))
}

func evidenceRefs(refs []domain.Ref) []domain.Ref {
	refs = slices.DeleteFunc(refs, func(ref domain.Ref) bool { return ref.ArtifactID == "" })
	slices.SortFunc(refs, compareRef)
	return slices.Compact(refs)
}

func mergeObservation(group []domain.Record, index identityIndex) domain.ResourceState {
	slices.SortFunc(group, observationOrder)
	first := snapshot(group[0])
	var conflicts []string
	refs := make([]domain.Ref, 0, len(group))
	allEvents := make([]string, 0, len(first.RelatedEvents))
	for i, record := range group {
		refs = append(refs, record.Evidence)
		entry := index[identity(record)]
		if entry.conflicting || record.IdentityConflict {
			conflicts = append(conflicts, "Source identity has incompatible versions: "+record.SourceID)
			refs = append(refs, entry.refs...)
		}
		other := first
		if i != 0 {
			other = snapshot(record)
			if !sameState(first, other) {
				conflicts = append(conflicts, "Observations disagree at the available timestamp precision.")
			}
		}
		allEvents = append(allEvents, other.RelatedEvents...)
	}
	first.Evidence = evidenceRefs(refs)
	if len(conflicts) > 0 {
		slices.Sort(conflicts)
		return domain.ResourceState{
			Key: first.Key, ObservedAt: first.ObservedAt, Status: "unknown", Provenance: "conflicting",
			Evidence: first.Evidence, Conflicts: slices.Compact(conflicts),
			Unknown: []string{"Competing observations prevent selection of a supported state."},
		}
	}
	slices.Sort(allEvents)
	first.RelatedEvents = slices.Compact(allEvents)
	if first.Status == "present" {
		if len(first.Configuration) == 0 || jsonvalue.EqualRaw(first.Configuration, json.RawMessage("null")) {
			first.Unknown = append(first.Unknown, "Configuration was not captured.")
		}
		if first.Relationships == nil {
			first.Unknown = append(first.Unknown, "Relationships were not captured.")
		}
	}
	return first
}

type orderedIdentity struct {
	key domain.ResourceKey
	id  string
}

func orderedIdentities[V any](identities map[domain.ResourceKey]V) []orderedIdentity {
	keys := make([]orderedIdentity, 0, len(identities))
	for key := range identities {
		keys = append(keys, orderedIdentity{key, key.Key()})
	}
	slices.SortFunc(keys, func(a, b orderedIdentity) int { return cmp.Compare(a.id, b.id) })
	return keys
}

// Lifecycle keys anchored on a deletion boundary avoid treating name reuse as
// the same lifecycle. An initial key makes no claim about its creation date.
func lifecycleKey(key domain.ResourceKey, anchor *time.Time) string {
	text := key.Key() + "/initial"
	if anchor != nil {
		text = key.Key() + "/after-deletion/" + anchor.Format(time.RFC3339Nano)
	}
	digest := sha256.Sum256([]byte(text))
	return hex.EncodeToString(digest[:])
}

// At converts an observed interval anchor into the knowledge claim that can be
// made at the requested instant. It preserves immutable interval data.
func At(state domain.ResourceState, at time.Time) domain.ResourceState {
	if state.Provenance == "observed" && Instant(at).After(state.ObservedAt) {
		state.Provenance = "last_known"
		state.Unknown = append(slices.Clone(state.Unknown), "Intermediate changes may be missing.")
	}
	return state
}
