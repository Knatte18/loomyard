// finalize_queue_landing_test.go holds the phase of the queued-Finalize flow that lands a run through its pull request.
// Its phase reads the index row that landing keeps.
// What a run does with its entry's outcome is pinned at tier0 in internal/landingshed.

package loomcli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/testkit/prkit"
)

// aPullRequestLandingKeepsItsIndexRow lands the run waiting through its pull request over real parents.
// It reads the index row the landing keeps, the entry the landing writes and the squash it names on origin.
// It first removes the entries earlier phases left, the run's own among them, and settles their landings.
func (q *queueHub) aPullRequestLandingKeepsItsIndexRow(t *testing.T) {
	q.phase(t, "APullRequestLandingKeepsItsIndexRow", func(q *queueHub) {
		t := q.t
		q.clearQueue()
		// A landing that merges on GitHub waits while the parent owes the push of an earlier landing,
		// so a pusher pass settles the landings of the phases before it.
		q.pass(runpusher.LandingTarget(q.h.Location))
		q.setPullRequestMode("waiting", beamsetting.PullRequestTrail)
		// GitHub's squash lands on origin alone, so the local parent lacks it until the landing fast-forwards.
		squash := q.squashOntoParent("waiting")
		q.pushParent()
		gitkit.Git(t, q.h.PrimeWorktree(), "reset", "-q", "--hard", "HEAD~1")
		const url = "https://github.com/acme/widgets/pull/7"
		api := &prkit.API{}
		api.Script(prkit.MethodCreate, prkit.Answer{Ref: pullrequest.Ref{Number: 7, URL: url}})
		api.Script(prkit.MethodMerge, prkit.Answer{MergeSHA: squash})
		deps := q.deps("waiting", true, "true")
		githubOrigin(&deps, api)
		entryAtLanding := false
		land := deps.LandLocally
		deps.LandLocally = func(tip string) error {
			_, found := q.queued("waiting")
			entryAtLanding = entryAtLanding || found
			return land(tip)
		}

		q.requireDone(deps)

		if entryAtLanding || len(api.Calls(prkit.MethodMerge)) != 1 {
			t.Errorf("entry at the landing = %v, GitHub merges = %v; want no entry and one merge", entryAtLanding, api.Calls(prkit.MethodMerge))
		}
		want := q.wantRow("waiting", squash)
		want.PullRequestURL = url
		q.requireRow("waiting", want)
	})
}
