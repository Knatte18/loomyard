// runpaths_test.go tests which paths a started run is expected to change, over a hub with one pair.

package hubboard_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hubboard"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRunPathsReaderGivesTheBranchsPathsAndThePlansOrTheTouches(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hub := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}})
	worktree := hub.PairCodeWorktree(hubforge.TemplatePairSlug)
	planDir := planparser.PlanDir(worktree)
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

	gitkit.CommitFile(t, worktree, "first.cs", "one", "first")
	want := []string{"first.cs", "src/Shop/Shop.csproj"}
	if got := read(task); !slices.Equal(got, want) {
		t.Errorf("after a commit: run paths = %v; want %v", got, want)
	}

	// With every object gone, only an answer that walks no history can still name the branch's path.
	// The empty directory stays, because git takes a directory without one for no repository.
	objects := filepath.Join(gitkit.Git(t, worktree, "rev-parse", "--path-format=absolute", "--git-common-dir"), "objects")
	hidden := objects + "-hidden"
	if err := os.Rename(objects, hidden); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(objects, 0o755); err != nil {
		t.Fatal(err)
	}
	gitrepo.ReleaseObjectMemory()
	got := read(task)
	if err := os.Remove(objects); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(hidden, objects); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("read again with no commit since: run paths = %v; want %v without a walk of the history", got, want)
	}

	gitkit.CommitFile(t, worktree, "second.cs", "two", "second")
	want = []string{"first.cs", "second.cs", "src/Shop/Shop.csproj"}
	if got := read(task); !slices.Equal(got, want) {
		t.Errorf("after another commit: run paths = %v; want %v", got, want)
	}
}
