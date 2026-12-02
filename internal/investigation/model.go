// Package investigation defines versioned case data and portable report inputs.
package investigation

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"chronos/internal/analysis"
	"chronos/internal/domain"
)

const MaxSelections = 40

var idPattern = regexp.MustCompile(`^[a-f0-9]{32,64}$`)

type Note struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

type Comparison struct {
	Before domain.Selection `json:"before"`
	After  domain.Selection `json:"after"`
}

type Data struct {
	Description string           `json:"description"`
	Selection   domain.Selection `json:"selection"`
	From        *time.Time       `json:"from,omitempty"`
	ResourceIDs []string         `json:"resourceIds"`
	ArtifactIDs []string         `json:"artifactIds"`
	RecordIDs   []string         `json:"recordIds"`
	FindingIDs  []string         `json:"findingIds"`
	Notes       []Note           `json:"notes"`
	Comparisons []Comparison     `json:"comparisons"`
}

type Draft struct {
	Title  string `json:"title"`
	Status string `json:"status"`
	Data
}

type Case struct {
	ID        string    `json:"id"`
	Version   int64     `json:"version"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	Draft
}

func (draft *Draft) Validate() error {
	draft.Title = strings.TrimSpace(draft.Title)
	if draft.Status == "" {
		draft.Status = "open"
	}
	if len(draft.Title) < 1 || len(draft.Title) > 160 || len(draft.Description) > 4000 {
		return errors.New("a title of up to 160 bytes and a description of up to 4,000 bytes are allowed")
	}
	if draft.Status != "open" && draft.Status != "closed" {
		return errors.New("status must be open or closed")
	}
	if draft.Selection.At.IsZero() || (draft.From != nil && draft.From.After(draft.Selection.At)) {
		return errors.New("choose a valid observation time and case range")
	}
	if len(draft.Notes) > 50 || len(draft.Comparisons) > 10 {
		return errors.New("case note or comparison limit reached")
	}
	for _, note := range draft.Notes {
		if note.At.IsZero() || len(strings.TrimSpace(note.Text)) < 1 || len(note.Text) > 2000 {
			return errors.New("notes need a UTC timestamp and up to 2,000 bytes of text")
		}
	}
	for _, ids := range [][]string{draft.ResourceIDs, draft.ArtifactIDs, draft.RecordIDs} {
		if len(ids) > MaxSelections {
			return errors.New("case selection limit reached")
		}
		for _, id := range ids {
			if !idPattern.MatchString(id) {
				return errors.New("invalid case selection identifier")
			}
		}
	}
	if len(draft.FindingIDs) > MaxSelections {
		return errors.New("case finding limit reached")
	}
	for _, id := range draft.FindingIDs {
		if len(id) > 160 || id == "" {
			return errors.New("invalid finding identifier")
		}
	}
	return nil
}

type Report struct {
	Case         Case            `json:"case"`
	Snapshot     domain.Snapshot `json:"snapshot"`
	Findings     json.RawMessage `json:"findings"`
	Comparisons  json.RawMessage `json:"comparisons"`
	Associations json.RawMessage `json:"associations"`
	Events       []domain.Record `json:"events"`
	ArtifactIDs  []string        `json:"artifactIds"`
}

func (r Report) Markdown() []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "# Chronos investigation\n\nCase %s, version %d\n\n", r.Case.ID, r.Case.Version)
	fmt.Fprintf(&b, "Observation time %s. Knowledge revision %d.\n\n", r.Snapshot.At.Format(time.RFC3339Nano), r.Snapshot.Revision)
	b.WriteString("## Case notes\n\n")
	quote := func(s string) {
		s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
		for _, line := range strings.Split(s, "\n") {
			fmt.Fprintf(&b, "    %s\n", line)
		}
		b.WriteByte('\n')
	}
	quote(r.Case.Title)
	quote(r.Case.Description)
	for _, note := range r.Case.Notes {
		quote(note.At.UTC().Format(time.RFC3339Nano) + " " + note.Text)
	}
	b.WriteString("## Resources\n\n")
	for _, state := range r.Snapshot.Resources {
		quote(fmt.Sprintf("%s %s / %s / %s / %s", state.Key.Type, state.Key.ID, state.Status, state.Provenance, state.Lifecycle))
	}
	b.WriteString("## Coverage\n\n")
	for _, c := range r.Snapshot.Coverage {
		quote(fmt.Sprintf("%s / %s · %s · %s · %s %s", c.Account, c.Region, c.Status, c.ObservedAt.UTC().Format(time.RFC3339Nano), c.Evidence.ArtifactID, c.Evidence.Locator))
	}
	b.WriteString("## Findings\n\n")
	var findings []analysis.Finding
	if json.Unmarshal(r.Findings, &findings) == nil {
		for _, f := range findings {
			if f.Outcome == "not_applicable" {
				continue
			}
			quote(fmt.Sprintf("%s v%d · %s · %s · %s", f.RuleID, f.Version, f.Resource.ID, f.Outcome, f.Detail))
		}
	}
	b.WriteString("## Comparisons and associations\n\n")
	var comparisons []analysis.Comparison
	if json.Unmarshal(r.Comparisons, &comparisons) == nil {
		for _, c := range comparisons {
			quote(fmt.Sprintf("%s (revision %d) → %s (revision %d) · %d changed resource identities",
				c.Before.At.Format(time.RFC3339Nano), c.Before.Revision, c.After.At.Format(time.RFC3339Nano), c.After.Revision, len(c.Changes)))
		}
	}
	var associations []analysis.Association
	if json.Unmarshal(r.Associations, &associations) == nil {
		for _, a := range associations {
			quote(fmt.Sprintf("%s · %s · %s · %s", a.Category, a.Event.ObservedAt.UTC().Format(time.RFC3339Nano), a.Event.Operation, a.Resource.ID))
		}
	}
	fmt.Fprintf(&b, "Artifacts in this bundle %d. Selected source events %d.\n\n", len(r.ArtifactIDs), len(r.Events))
	b.WriteString("Configuration captures establish observations at source-reported times. Between captures, configuration changes may be unobserved. Derived claims, unknown fields, rule evaluations and candidate associations appear with supporting evidence in report.json. Source authenticity and source completeness remain unverified.\n")
	return []byte(b.String())
}
