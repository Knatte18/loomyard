// finalize_queue_landing_test.go lands queued runs over a copy of its registered hub template.
// Its flow reads the index row each landing keeps.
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

// indexRowTemplate holds the runs of TestFinalize_IndexRowOverRealParents.
var indexRowTemplate = newQueueTemplate("loomcli-queue-index-row", plainRuns("trail", "adopted", "resumed", "other")...)

// TestFinalize_IndexRowOverRealParents lands runs over real parents and reads the index row each landing keeps:
// a landing through its pull request, a landing made by hand and a resume after another run landed.
// Its steps run over one hub, one after another, so the test's subtests are not parallel.
func TestFinalize_IndexRowOverRealParents(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	q := newQueueHub(t, indexRowTemplate)

	// The pull-request landing runs first, while the parent owes no push.
	q.phase(t, "ATrailLandingThroughItsPullRequestWritesNoEntryNamesTheSquashOnOriginAndHoldsTheURL", func(q *queueHub) {
		t := q.t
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
	})

	q.phase(t, "AHandSquashWithAnotherCommitOnTopNamesTheSquash", func(q *queueHub) {
		squash := q.squashOntoParent("adopted")
		q.commitOnParent("ontop.txt", "on top\n")
		q.pushParent()

		q.requireDone(q.deps("adopted", true, "true"))

		q.requireRow("adopted", q.wantRow("adopted", squash))
	})

	q.phase(t, "AResumeAfterAnotherRunLandedLeavesAByteIdenticalRow", func(q *queueHub) {
		q.requireDone(q.deps("resumed", true, "true"))
		landed := q.primeHead()
		first := q.keptRowBytes("resumed")
		q.requireDone(q.deps("other", true, "true"))

		q.requireDone(q.deps("resumed", true, "true"))

		if got := q.keptRowBytes("resumed"); string(got) != string(first) {
			q.t.Errorf("index row after the resume = %s; want %s byte for byte", got, first)
		}
		q.requireRow("resumed", q.wantRow("resumed", landed))
	})
}
