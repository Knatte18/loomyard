// hubtemplates_integration_test.go declares the hub templates that several tests or table rows of this package copy.
// Each template is built once per test binary, so a test that copies one starts with its pairs made.

package battencli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
)

// copyHub returns a copy of shape's template.
func copyHub(t *testing.T, shape hubforge.Shape) *hubforge.Hub {
	t.Helper()
	return hubforge.CopyHub(t, shape)
}

// copyRegistered returns a copy of registration's template.
func copyRegistered(t *testing.T, registration *hubforge.Registration) *hubforge.Hub {
	t.Helper()
	return hubforge.CopyRegistered(t, registration)
}

// subjectHub is the prime-anchored hub with the pushed pair "subject", the run the dobby readings list.
var subjectHub = hubforge.Registration{
	Key:  "battencli-subject",
	Base: hubforge.Shape{Anchor: ".", Pairs: []string{"subject"}},
}

// alphaBetaHub is the prime-anchored hub with the pushed pairs "alpha" and "beta", the runs the catch-up pushes.
// The serial catch-up and pusher tests share this template:
// a template a test without t.Parallel copies first is built in the serial phase, which delays every parallel test.
var alphaBetaHub = hubforge.Registration{
	Key:  "battencli-alpha-beta",
	Base: hubforge.Shape{Anchor: ".", Pairs: []string{"alpha", "beta"}},
}

// taskHubSlug is the slug of the pair taskHub holds.
const taskHubSlug = "task1"

// taskHub is the prime-anchored hub with the pushed task pair taskHubSlug.
var taskHub = hubforge.Registration{
	Key:  "battencli-task",
	Base: hubforge.Shape{Anchor: ".", Pairs: []string{taskHubSlug}},
}

// beamOnlyHub is the prime-anchored hub with the marked beam "b", not pushed, and no other pair.
var beamOnlyHub = hubforge.Registration{
	Key:  "battencli-beam-only",
	Base: hubforge.Shape{Anchor: "."},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		hubforge.AddPairWith(tb, h, "b", fabricengine.AddOptions{SkipPush: true, Beam: true})
	},
}

// taskBenchHub is the prime-anchored hub with the pushed task pair "task1" and its pushed bench pair "task1-b1".
var taskBenchHub = hubforge.Registration{
	Key:  "battencli-task-bench",
	Base: hubforge.Shape{Anchor: ".", Pairs: []string{"task1", "task1-b1"}},
}

// leftoverHub is the prime-anchored hub with three pushed pairs.
// A test leaves one of them with neither a board entry nor a run.
var leftoverHub = hubforge.Registration{
	Key:  "battencli-leftover",
	Base: hubforge.Shape{Anchor: ".", Pairs: []string{"on-board", "has-run-directory", "orphan"}},
}

// gonePairHub is the prime-anchored hub with the pushed pair "gone-pair", whose directories a test then deletes.
var gonePairHub = hubforge.Registration{
	Key:  "battencli-gone-pair",
	Base: hubforge.Shape{Anchor: ".", Pairs: []string{"gone-pair"}},
}

// oneRepositoryHub is the prime-anchored one-repository hub with no pair.
var oneRepositoryHub = hubforge.Registration{
	Key:  "battencli-one-repository",
	Base: hubforge.Shape{Anchor: ".", OneRepository: true},
}

// pairBranch returns the task branch of slug's pair in h, read from the pair's code worktree.
func pairBranch(t *testing.T, h *hubforge.Hub, slug string) string {
	t.Helper()
	return gitkit.CurrentBranch(t, h.PairCodeWorktree(slug))
}
