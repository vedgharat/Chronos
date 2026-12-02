package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"
)

// ResourceKey names an AWS identity within a workspace. Region may be "global".
type ResourceKey struct {
	Provider string `json:"provider"`
	Account  string `json:"account"`
	Region   string `json:"region"`
	Type     string `json:"type"`
	ID       string `json:"id"`
}

// Key produces an opaque identifier for API paths and persistence keys.
func (r ResourceKey) Key() string {
	b, _ := json.Marshal(r)
	d := sha256.Sum256(b)
	return hex.EncodeToString(d[:])
}

type Ref struct {
	ArtifactID string `json:"artifactId"`
	Locator    string `json:"locator"`
}

type Relation struct {
	Target ResourceKey `json:"target"`
	Type   string      `json:"type"`
}

type Kind string

const (
	Audit         Kind = "audit"
	Configuration Kind = "configuration"
	Deletion      Kind = "deletion"
	Coverage      Kind = "coverage"
	Unsupported   Kind = "unsupported"
)

type Record struct {
	ID             string          `json:"id"`
	Provider       string          `json:"provider"`
	Source         string          `json:"source"`
	SourceID       string          `json:"sourceId"`
	Account        string          `json:"account"`
	Region         string          `json:"region"`
	Kind           Kind            `json:"kind"`
	Operation      string          `json:"operation"`
	ObservedAt     time.Time       `json:"observedAt"`
	IngestedAt     time.Time       `json:"ingestedAt"`
	Revision       int64           `json:"revision"`
	Outcome        string          `json:"outcome"`
	Actor          string          `json:"actor,omitempty"`
	RequestID      string          `json:"requestId,omitempty"`
	SharedEventID  string          `json:"sharedEventId,omitempty"`
	Resources      []ResourceKey   `json:"resources,omitempty"`
	Configuration  json.RawMessage `json:"configuration,omitempty"`
	Relationships  []Relation      `json:"relationships"`
	Attributes     json.RawMessage `json:"attributes,omitempty"`
	Frequency      string          `json:"frequency,omitempty"`
	Status         string          `json:"status,omitempty"`
	Name           string          `json:"name,omitempty"`
	Evidence       Ref             `json:"evidence"`
	SchemaVersion  string          `json:"schemaVersion"`
	AdapterVersion string          `json:"adapterVersion"`
	// Fingerprint is the digest of canonicalized source record content.
	Fingerprint      string `json:"fingerprint,omitempty"`
	IdentityConflict bool   `json:"identityConflict,omitempty"`
}

type Scope struct {
	Account string `json:"account,omitempty"`
	Region  string `json:"region,omitempty"`
	Type    string `json:"type,omitempty"`
}

type Selection struct {
	At       time.Time  `json:"at"`
	Revision *int64     `json:"revision,omitempty"`
	KnownAt  *time.Time `json:"knownAt,omitempty"`
	Scope    Scope      `json:"scope,omitempty"`
}

type ResourceState struct {
	ID            string          `json:"id,omitempty"`
	Key           ResourceKey     `json:"key"`
	Name          string          `json:"name,omitempty"`
	Lifecycle     string          `json:"lifecycle,omitempty"`
	Status        string          `json:"status"`
	Provenance    string          `json:"provenance"`
	ObservedAt    time.Time       `json:"observedAt,omitzero"`
	PreviousAt    *time.Time      `json:"previousAt,omitempty"`
	Until         *time.Time      `json:"until,omitempty"`
	Configuration json.RawMessage `json:"configuration,omitempty"`
	Supplementary json.RawMessage `json:"supplementary,omitempty"`
	RelatedEvents []string        `json:"relatedEvents,omitempty"`
	Relationships []Relation      `json:"relationships"`
	Evidence      []Ref           `json:"evidence"`
	Conflicts     []string        `json:"conflicts,omitempty"`
	Unknown       []string        `json:"unknown,omitempty"`
	Frequency     string          `json:"frequency,omitempty"`
}

type CoverageState struct {
	Account     string       `json:"account"`
	Region      string       `json:"region"`
	Resource    *ResourceKey `json:"resource,omitempty"`
	Status      string       `json:"status"`
	ObservedAt  time.Time    `json:"observedAt"`
	Evidence    Ref          `json:"evidence"`
	Frequency   string       `json:"frequency,omitempty"`
	GapAt       *time.Time   `json:"gapAt,omitempty"`
	GapEvidence []Ref        `json:"gapEvidence,omitempty"`
	GapUntil    *time.Time   `json:"gapUntil,omitempty"`
}

type Snapshot struct {
	At        time.Time       `json:"at"`
	Revision  int64           `json:"revision"`
	Resources []ResourceState `json:"resources"`
	Coverage  []CoverageState `json:"coverage"`
}
