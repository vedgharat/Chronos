// Package topology translates historical relationship observations into a graph.
package topology

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"time"

	"chronos/internal/domain"
)

type Node struct {
	ID         string             `json:"id"`
	Key        domain.ResourceKey `json:"key"`
	Name       string             `json:"name"`
	Status     string             `json:"status"`
	Provenance string             `json:"provenance"`
	Evidence   []domain.Ref       `json:"evidence"`
}

type Edge struct {
	ID          string       `json:"id"`
	Source      string       `json:"source"`
	Target      string       `json:"target"`
	Type        string       `json:"type"`
	From        time.Time    `json:"from"`
	Until       *time.Time   `json:"until,omitempty"`
	Revision    int64        `json:"revision"`
	Provenance  string       `json:"provenance"`
	Uncertainty string       `json:"uncertainty,omitempty"`
	Evidence    []domain.Ref `json:"evidence"`
}

type Graph struct {
	At        time.Time `json:"at"`
	Revision  int64     `json:"revision"`
	Nodes     []Node    `json:"nodes"`
	Edges     []Edge    `json:"edges"`
	Truncated bool      `json:"truncated"`
}

func Build(snapshot domain.Snapshot, limit int) Graph {
	if limit <= 0 {
		limit = 150
	}
	limit = min(limit, 500)
	result := Graph{At: snapshot.At, Revision: snapshot.Revision, Nodes: []Node{}, Edges: []Edge{}}
	states := slices.Clone(snapshot.Resources)
	slices.SortFunc(states, func(a, b domain.ResourceState) int {
		return cmp.Or(cmp.Compare(a.Key.Account, b.Key.Account), cmp.Compare(a.Key.Region, b.Key.Region),
			cmp.Compare(a.Key.Type, b.Key.Type), cmp.Compare(a.Key.ID, b.Key.ID), cmp.Compare(a.Key.Provider, b.Key.Provider))
	})
	known := make(map[string]domain.ResourceState, len(states))
	shown := make(map[string]bool, limit)
	for _, state := range states {
		id := state.Key.Key()
		known[id] = state
		if len(result.Nodes) < limit && !shown[id] {
			shown[id] = true
			name := state.Name
			if name == "" {
				name = state.Key.ID
			}
			result.Nodes = append(result.Nodes, Node{id, state.Key, name, state.Status, state.Provenance, state.Evidence})
		} else if !shown[id] {
			result.Truncated = true
		}
	}

	for _, state := range states {
		source := state.Key.Key()
		if !shown[source] || state.Status != "present" || state.ObservedAt.IsZero() || len(state.Evidence) == 0 {
			continue
		}
		for _, relation := range state.Relationships {
			target := relation.Target.Key()
			if relation.Target.ID == "" || relation.Type == "" {
				continue
			}
			if len(result.Edges) == limit*4 {
				result.Truncated = true
				return result
			}
			targetState, targetKnown := known[target]
			if !shown[target] {
				if len(result.Nodes) == limit {
					result.Truncated = true
					continue
				}
				shown[target] = true
				result.Nodes = append(result.Nodes, Node{target, relation.Target, relation.Target.ID, "unknown", "reference", state.Evidence})
			}
			digest := sha256.Sum256([]byte(source + "/" + target + "/" + relation.Type))
			edge := Edge{
				ID: hex.EncodeToString(digest[:]), Source: source, Target: target, Type: relation.Type,
				From: state.ObservedAt, Until: state.Until, Revision: snapshot.Revision,
				Provenance: state.Provenance, Evidence: state.Evidence,
			}
			switch {
			case targetKnown && targetState.Status == "deleted":
				edge.Provenance = "conflicting"
				edge.Uncertainty = "The latest eligible observation of the target reports deletion."
			case !targetKnown || targetState.Status == "unknown":
				edge.Uncertainty = "The source recorded this relationship; the target has no established configuration."
			case state.Provenance == "last_known":
				edge.Uncertainty = "The relationship could have changed since capture."
			}
			result.Edges = append(result.Edges, edge)
		}
	}
	return result
}
