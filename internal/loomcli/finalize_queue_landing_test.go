// finalize_queue_landing_test.go lands a queued run through its pull request over a copy of its registered hub template.
// Its flow reads the index row that landing keeps.
// What a run does with its entry's outcome is pinned at tier0 in internal/landingshed.

package loomcli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/testkit/prkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestFinalize_IndexRowOverRealParents lands a run through its pull request over real parents.
// It reads the index row the landing keeps, the entry the landing writes and the squash it names on origin.
func TestFinalize_IndexRowOverRealParents(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	q := newQueueHub(t, "trail")
	q.setPullRequestMode("trail", beamsetting.PullRequestTrail)
	// GitHub's squash lands on origin alone, so the local parent lacks it until the landing fast-forwards.
	squash := q.squashOntoParent("trail")
	q.pushParent()
	gitkit.Git(t, q.h.PrimeWorktree(), "reset", "-q", "--hard", "HEAD~1")
	const url = "https://github.com/acme/widgets/pull/7"
	api := &prkit.API{}
	api.Script(prkit.MethodCreate, prkit.Answer{Ref: pullrequest.Ref{Number: 7, URL: url}})
	api.Script(prkit.MethodMerge, prkit.Answer{MergeSHA: squash})
	deps := q.deps("trail", true, "true")
	githubOrigin(&deps, api)
	entryAtLanding := false
	land := deps.LandLocally
	deps.LandLocally = func(tip string) error {
		_, found := q.queued("trail")
		entryAtLanding = entryAtLanding || found
		return land(tip)
	}

	q.requireDone(deps)

	if entryAtLanding || len(api.Calls(prkit.MethodMerge)) != 1 {
		t.Errorf("entry at the landing = %v, GitHub merges = %v; want no entry and one merge", entryAtLanding, api.Calls(prkit.MethodMerge))
	}
	want := q.wantRow("trail", squash)
	want.PullRequestURL = url
	q.requireRow("trail", want)
}
