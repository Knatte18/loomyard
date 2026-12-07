// finalize_queue_landing_test.go drives queued Finalize runs over real parents.
// Each flow lands its runs one after another over one hub.
// Two flows read the index row each landing keeps.
// Another acts on a run whose entry or parent already says how its landing stands.
// What a run does with its entry's outcome is pinned at tier0 in internal/landingshed.

package loomcli

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/prkit"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestFinalize_IndexRowOverRealParents lands runs over real parents and reads the index row each landing keeps.
// Its phases run over one hub, one after another, so the test's subtests are not parallel.
func TestFinalize_IndexRowOverRealParents(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	q := newQueueHub(t)

	// The pull-request landing runs first, while the parent owes no push.
	q.phase(t, "ATrailLandingThroughItsPullRequestWritesNoEntryNamesTheSquashOnOriginAndHoldsTheURL", func(q *queueHub) {
		t := q.t
		q.addWorked("trail")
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

	q.phase(t, "AResumeAfterAnotherRunLandedLeavesAByteIdenticalRow", func(q *queueHub) {
		q.addWorked("resumed", "other")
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

	q.phase(t, "AResumeWhoseMergeMakesANewCommitRecordsThatCommit", func(q *queueHub) {
		t := q.t
		q.addWorked("stale")
		stale := strings.Repeat("1", 40)
		record := shedrun.LandingRecord{KeptTip: q.taskHead("stale"), LandingCommit: stale}
		if err := shedrun.WriteLandingRecord(shedrun.KeptDir(q.location("stale")), record); err != nil {
			t.Fatalf("WriteLandingRecord() error = %v", err)
		}

		q.requireDone(q.deps("stale", true, "true"))

		q.requireRow("stale", q.wantRow("stale", q.primeHead()))
	})
}

// TestFinalize_IndexRowOfHandLandings reads the index row each landing keeps.
// Its runs were landed already by a hand merge or squash, or their commits leave no net change.
// Its phases run over one hub, one after another, so the test's subtests are not parallel.
func TestFinalize_IndexRowOfHandLandings(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	q := newQueueHub(t)

	q.phase(t, "AHandMergeWithAnotherRunsCommitOnTopThatFinalizeMergesIntoTheTaskNamesTheHandMerge", func(q *queueHub) {
		t := q.t
		q.addWorked("handmerged")
		deps := q.deps("handmerged", true, "true")
		var handMerge string
		// The operator lands the task by hand, and another run lands on top, between the unlocked merge-in and the locked one.
		beforeSync(&deps, func() {
			handMerge = q.merge("handmerged", q.h.PrimeWorktree())
			q.commitOnParent("ontop.txt", "on top\n")
			q.pushParent()
		})

		q.requireDone(deps)

		if handMerge == "" {
			t.Fatal("the hand merge was never made")
		}
		q.requireRow("handmerged", q.wantRow("handmerged", handMerge))
	})

	q.phase(t, "AHandSquashAfterAMergeInHaltedOnItsGateIsNamedByTheResumeThatLandsThroughTheHeldParent", func(q *queueHub) {
		t := q.t
		q.addWorked("halted")
		q.commitOnParent("parent.txt", "parent\n")
		q.pushParent()
		if outcome, pointer, err := q.call(q.deps("halted", true, "false")); err != nil || outcome != shedengine.Stuck {
			t.Fatalf("Call() = %q, %+v, %v; want Stuck at the gate", outcome, pointer, err)
		}
		squash := q.squashOntoParent("halted")
		q.pushParent()

		q.requireDone(q.deps("halted", true, "true"))

		q.requireRow("halted", q.wantRow("halted", squash))
	})

	q.phase(t, "AnAdopterFirstSquashWithAnotherCommitOnTopNamesTheSquash", func(q *queueHub) {
		q.addWorked("adopted")
		squash := q.squashOntoParent("adopted")
		q.commitOnParent("adopterontop.txt", "on top\n")
		q.pushParent()

		q.requireDone(q.deps("adopted", true, "true"))

		q.requireRow("adopted", q.wantRow("adopted", squash))
	})

	q.phase(t, "ATaskWhoseCommitsLeaveNoNetChangeGivesARowWithNoCommitAndNoTimeThatSaysSo", func(q *queueHub) {
		t := q.t
		q.pushParent()
		q.addRun("nonet", "", false)
		pair := q.h.PairCodeWorktree("nonet")
		gitkit.CommitFile(t, pair, "scratch.txt", "scratch\n", "add scratch")
		gitkit.Git(t, pair, "rm", "-q", "scratch.txt")
		gitkit.Git(t, pair, "commit", "-q", "-m", "remove scratch")

		q.requireDone(q.deps("nonet", true, "true"))

		want := q.wantRow("nonet", q.primeHead())
		want.LandingCommit, want.LandingTime, want.NoLanding = "", "", fabricengine.LandingNoNetChange
		q.requireRow("nonet", want)
	})
}

// TestFinalizeQueue_ActsOnItsOutcome covers a run whose entry or parent already says how its landing stands.
// Its phases run over one hub, one after another, so the test's subtests are not parallel.
func TestFinalizeQueue_ActsOnItsOutcome(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	q := newQueueHub(t)

	// requireHeld runs Finalize of slug and fails unless it records want with no merge, no gate and no session.
	requireHeld := func(q *queueHub, slug, want string) *landedCommits {
		q.t.Helper()
		gate, record := q.recordingGate()
		deps := q.deps(slug, true, gate)
		shuttle := &shedfake.MergeShuttle{}
		deps.Shuttle = shuttle
		seen := recordLandings(&deps)
		parent, task := q.primeHead(), q.taskHead(slug)

		q.requireDone(deps)

		runs, _ := gateRuns(q.t, record)
		if runs != 0 || len(shuttle.Specs) != 0 || q.primeHead() != parent || q.taskHead(slug) != task {
			q.t.Errorf("gate runs = %d, sessions = %d, prime = %s, task = %s; want none, %s and %s", runs, len(shuttle.Specs), q.primeHead(), q.taskHead(slug), parent, task)
		}
		if !slices.Equal(seen.recorded, []string{want}) || !slices.Equal(seen.landed, []string{want}) {
			q.t.Errorf("recorded = %v, landed = %v; want %s for both", seen.recorded, seen.landed, want)
		}
		return seen
	}

	// requireLandsAgain runs Finalize of slug and fails unless it gates once and the parent then holds file.
	requireLandsAgain := func(q *queueHub, slug, file string) {
		q.t.Helper()
		gate, record := q.recordingGate()

		q.requireDone(q.deps(slug, true, gate))

		if runs, _ := gateRuns(q.t, record); runs != 1 {
			q.t.Errorf("gate runs = %d; want 1", runs)
		}
		gitkit.Git(q.t, q.h.PrimeWorktree(), "cat-file", "-e", "HEAD:"+file)
	}

	q.phase(t, "ALandedRunWhoseFileTheParentRewroteIsStillHeld", func(q *queueHub) {
		q.addWorked("rewritten")
		commit := q.merge("rewritten", q.h.PrimeWorktree())
		q.commitOnParent("rewritten.txt", "rewritten by the parent\n")
		q.enqueue("rewritten", landingqueue.OutcomeLanded, commit)

		requireHeld(q, "rewritten", commit)
	})

	q.phase(t, "AParentHoldingTheWorkIsHeldWithNoOutcome", func(q *queueHub) {
		q.addWorked("heldplain")
		commit := q.merge("heldplain", q.h.PrimeWorktree())

		requireHeld(q, "heldplain", commit)
	})

	q.phase(t, "ASquashWithNoTrailerRecordsTheParentHeadWithNoSize", func(q *queueHub) {
		t := q.t
		q.addWorked("squashed")
		gitkit.Git(t, q.h.PrimeWorktree(), "merge", "--squash", "-q", q.branches["squashed"])
		gitkit.Git(t, q.h.PrimeWorktree(), "commit", "-q", "-m", "squashed by hand")

		seen := requireHeld(q, "squashed", q.primeHead())

		if seen.sizes != 0 || !slices.Equal(seen.empty, []bool{false}) {
			t.Errorf("sizes recorded = %d, empty = %v; want no size and a landing read as not empty", seen.sizes, seen.empty)
		}
	})

	q.phase(t, "ALandedCommitTheParentDroppedIsLandedAgain", func(q *queueHub) {
		q.addWorked("dropped")
		commit := q.merge("dropped", q.h.PrimeWorktree())
		q.enqueue("dropped", landingqueue.OutcomeLanded, commit)
		gitkit.Git(q.t, q.h.PrimeWorktree(), "reset", "-q", "--keep", "HEAD~1")

		requireLandsAgain(q, "dropped", "dropped.txt")
	})

	q.phase(t, "ACommitMadeAfterTheLandingIsLanded", func(q *queueHub) {
		q.addWorked("continued")
		commit := q.merge("continued", q.h.PrimeWorktree())
		q.pushParent()
		q.enqueue("continued", landingqueue.OutcomeLanded, commit)
		gitkit.CommitFile(q.t, q.h.PairCodeWorktree("continued"), "later.txt", "later\n", "more work")

		requireLandsAgain(q, "continued", "later.txt")
	})

	q.phase(t, "AMoveWhoseLeaderDiedGetsItsLandingsBeforeAnyEntryIsPruned", func(q *queueHub) {
		t := q.t
		q.addWorked("survivor", "deadone", "deadtwo")
		mark := landingqueue.MoveMark{}
		for _, slug := range []string{"deadone", "deadtwo"} {
			commit := q.merge(slug, q.h.PrimeWorktree())
			records := gitkit.RevParse(t, q.h.PairRecordsSibling(slug), "HEAD")
			mark.Members = append(mark.Members, landingqueue.MarkMember{Slug: slug, Commit: commit, TaskHead: q.taskHead(slug), Records: records})
			dead := landingqueue.Entry{Slug: slug, TaskHead: q.taskHead(slug), PID: 1, StartTime: "dead", JoinedAt: time.Now().UTC()}
			if err := q.store.Join(dead); err != nil {
				t.Fatalf("Join(%s): %v", slug, err)
			}
		}
		if err := q.store.WriteMark(mark); err != nil {
			t.Fatalf("WriteMark: %v", err)
		}

		q.requireDone(q.deps("survivor", true, "true"))

		landings := q.entry(pushledger.LandingKey).Landings
		for _, member := range mark.Members {
			if !slices.ContainsFunc(landings, func(l pushledger.Landing) bool {
				return l.Run == member.Slug && l.Tip == member.Commit && l.RecordsCommit == member.Records
			}) {
				t.Errorf("landings = %+v; want one of %s at %s holding %s", landings, member.Slug, member.Commit, member.Records)
			}
			if entry, found := q.queued(member.Slug); !found || entry.Outcome != landingqueue.OutcomeLanded {
				t.Errorf("entry of %s = %+v, %v; want it kept as landed", member.Slug, entry, found)
			}
		}
	})
}
