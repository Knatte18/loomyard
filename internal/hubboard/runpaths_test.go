// runpaths_test.go tests which paths a started run is expected to change, over a hub with one pair.

package hubboard_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/hubboard"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRunPathsReaderAddsTheTouchesWhenATargetNamesNoPath(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hub := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}})
	planDir := planparser.PlanDir(hub.PairCodeWorktree(hubforge.TemplatePairSlug))
	read := hubboard.RunPathsReader(hub.Location)
	task := boardengine.Task{Slug: hubforge.TemplatePairSlug, Touches: []string{"src/Shop/Orders"}}

	tests := []struct {
		name    string
		targets []string
		want    []string
	}{
		{"MemberOnly", []string{"Shop.Orders#Order.Total"}, []string{"src/Shop/Orders"}},
		{"MemberAndFile", []string{"Shop.Orders#Order.Total", "src/Shop/Shop.csproj"}, []string{"src/Shop/Shop.csproj", "src/Shop/Orders"}},
		{"MemberAndRootFile", []string{"Shop.Orders#Order.Total", "Directory.Packages.props"}, []string{"Directory.Packages.props", "src/Shop/Orders"}},
		{"FileOnly", []string{"src/Shop/Shop.csproj"}, []string{"src/Shop/Shop.csproj"}},
	}
	// Each row rewrites the plan of the one pair, so the rows run in turn.
	for _, tt := range tests {
		plankit.Write(t, planDir, plankit.Plan{
			Approved: true,
			Language: "csharp",
			Cards: []plankit.Card{{
				Number: 1,
				Slug:   "total",
				Groups: []plankit.Group{{Label: "Edit", Targets: tt.targets}},
				Commit: "1: total",
			}},
		})
		if got := read(task); !slices.Equal(got, tt.want) {
			t.Errorf("%s: run paths = %v; want %v", tt.name, got, tt.want)
		}
	}
}
