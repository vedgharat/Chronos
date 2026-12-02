package topology

import (
	"testing"
	"time"

	"chronos/internal/domain"
)

func TestHistoricalEdgesCarrySourceEvidence(t *testing.T) {
	at := time.Date(2026, 1, 15, 11, 0, 0, 0, time.UTC)
	until := at.Add(time.Hour)
	subnet := domain.ResourceKey{Type: "AWS::EC2::Subnet", ID: "subnet-example"}
	instance := domain.ResourceKey{Type: "AWS::EC2::Instance", ID: "instance-example"}
	evidence := []domain.Ref{{ArtifactID: "raw", Locator: "/configurationItems/0"}}
	graph := Build(domain.Snapshot{At: at, Revision: 3, Resources: []domain.ResourceState{
		{Key: instance, Status: "present", Provenance: "observed", ObservedAt: at, Until: &until, Evidence: evidence,
			Relationships: []domain.Relation{{Target: subnet, Type: "attached"}}},
	}}, 25)
	if len(graph.Nodes) != 2 || len(graph.Edges) != 1 {
		t.Fatalf("wrong graph: %+v", graph)
	}
	edge := graph.Edges[0]
	if edge.Source != instance.Key() || edge.Target != subnet.Key() || edge.Revision != 3 || edge.Evidence[0] != evidence[0] || edge.Until == nil || !edge.Until.Equal(until) || edge.Provenance != "observed" {
		t.Fatalf("edge lost source evidence: %+v", edge)
	}
	for _, node := range graph.Nodes {
		if node.Key == subnet && (node.Status != "unknown" || node.Provenance != "reference") {
			t.Fatalf("reference became an invented resource state: %+v", node)
		}
	}
}

func TestGraphLimitsAndNoInventedEdges(t *testing.T) {
	states := []domain.ResourceState{
		{Key: domain.ResourceKey{ID: "one"}, Status: "present", Provenance: "observed"},
		{Key: domain.ResourceKey{ID: "two"}, Status: "present", Provenance: "observed"},
	}
	g := Build(domain.Snapshot{Resources: states}, 1)
	if len(g.Nodes) != 1 || len(g.Edges) != 0 || !g.Truncated {
		t.Fatalf("unexpected bounded topology: %+v", g)
	}
	g = Build(domain.Snapshot{}, 0)
	if g.Nodes == nil || g.Edges == nil || g.Truncated {
		t.Fatalf("empty graph must use empty arrays: %+v", g)
	}
}
