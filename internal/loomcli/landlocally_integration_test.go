// landlocally_integration_test.go drives local landings over one hub with bare origins:
// Finalize over the production landing wiring, the seam that records a landing, and the parent's push and push state.

package loomcli

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// linkGuardTest is the test file of a guard test that fails while docs/a.md links to missing.md.
const linkGuardTest = `package links

import (
	"os"
	"strings"
	"testing"
)

//lym:guard
func TestLinks(t *testing.T) {
	text, err := os.ReadFile("../docs/a.md")
	if err == nil && strings.Contains(string(text), "missing.md") {
		t.Fatal("docs/a.md links to missing.md")
	}
}
`

// atFinalize puts the run slug at its Finalize row, with a status file and a change description.
func (f *parentFixture) atFinalize(slug string) *lymcwd.Location {
	f.t.Helper()
	pair := f.location(slug)
	status := shedengine.Status{State: shedengine.StateRunning, CurrentProducer: "Finalize"}
	if err := state.WriteJSON(shedrun.StatusFile(pair, shedrun.SelfRunID), shedrun.StatusLock(pair, shedrun.SelfRunID), status); err != nil {
		f.t.Fatalf("write the run status: %v", err)
	}
	description := summaryparser.Path(loomengine.LandingDir(pair))
	if err := os.MkdirAll(filepath.Dir(description), 0o755); err != nil {
		f.t.Fatalf("create the landing directory: %v", err)
	}
	if err := os.WriteFile(description, []byte("# Land "+slug+"\n\nThe work of "+slug+".\n"), 0o644); err != nil {
		f.t.Fatalf("write the change description: %v", err)
	}
	return pair
}

// work commits the task's own file on the pair of slug.
func (f *parentFixture) work(slug string) {
	f.t.Helper()
	gitkit.CommitFile(f.t, f.h.PairCodeWorktree(slug), slug+".txt", slug+"\n", "the work of "+slug)
}

// finalize builds Finalize over the production landing wiring of the run slug.
// The verify gate and the engine ledger are left unwired, since no session runs here.
func (f *parentFixture) finalize(slug string, squash bool) (*landingshed.Finalize, landingshed.Deps) {
	f.t.Helper()
	pair := f.atFinalize(slug)
	cfg := landingshed.Config{Squash: squash, Conflict: "claude:test-model", ConflictTimeoutMin: 1}
	statusFile, statusLock := shedrun.StatusFile(pair, shedrun.SelfRunID), shedrun.StatusLock(pair, shedrun.SelfRunID)
	deps := landingDeps(pair, shedrun.RecipeTapestry, weaverengine.Geometry{StencilsDir: f.t.TempDir()}, f.branches[slug], f.branch,
		false, modelspec.Registry{}, &shuttleengine.Runner{}, cfg, "", nil, nil, planVerifySource(pair), parentLockDeps(pair, shedrun.SelfRunID, statusFile, statusLock))
	deps.GateKey = "finalize"
	deps.VerifyCommand = nil
	deps.EnginesRun = nil
	fz, err := landingshed.NewFinalize(deps)
	if err != nil {
		f.t.Fatalf("NewFinalize() error = %v", err)
	}
	return fz, deps
}

// requireLands runs Finalize of the run slug and fails unless it is Done.
func (f *parentFixture) requireLands(slug string, squash bool) landingshed.Deps {
	f.t.Helper()
	fz, deps := f.finalize(slug, squash)
	outcome, pointer, err := fz.Call(context.Background())
	if err != nil || outcome != shedengine.Done {
		f.t.Fatalf("Call() = %q, %+v, %v; want Done", outcome, pointer, err)
	}
	return deps
}

// primeHead returns the head of the prime worktree.
func (f *parentFixture) primeHead() string {
	f.t.Helper()
	return f.headOf(f.h.PrimeWorktree())
}

// recordsHead returns the head of the records worktree of the run slug.
func (f *parentFixture) recordsHead(slug string) string {
	f.t.Helper()
	return f.headOf(f.h.PairRecordsSibling(slug))
}

// headOf returns the commit HEAD names in the worktree at dir.
func (f *parentFixture) headOf(dir string) string {
	f.t.Helper()
	return gitkit.RevParse(f.t, dir, "HEAD")
}

// requireTrailerMerge fails unless the prime's head is a merge commit carrying the landing trailer of slug.
func (f *parentFixture) requireTrailerMerge(slug string) {
	f.t.Helper()
	parents := strings.Fields(gitkit.Git(f.t, f.h.PrimeWorktree(), "log", "-1", "--format=%P"))
	message := gitkit.Git(f.t, f.h.PrimeWorktree(), "log", "-1", "--format=%B")
	if trailer := fabriclayout.LandingTrailerKey + ": " + slug; len(parents) != 2 || !strings.Contains(message, trailer) {
		f.t.Errorf("prime head has %d parents and message %q; want a merge commit carrying %q", len(parents), message, trailer)
	}
}

// landingOf returns the standing landing of the run slug on the prime's ledger entry.
func (f *parentFixture) landingOf(slug string) pushledger.Landing {
	f.t.Helper()
	for _, landing := range f.entry(pushledger.LandingKey).Landings {
		if landing.Run == slug {
			return landing
		}
	}
	f.t.Fatalf("landings = %+v; want one of run %s", f.entry(pushledger.LandingKey).Landings, slug)
	return pushledger.Landing{}
}

func TestLocalLanding_FlowOverOneHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f := newRunsFixture(t, "one", "two", "three", "fourth")
	target := runpusher.LandingTarget(f.h.Location)
	tips, records := map[string]string{}, map[string]string{}
	// The steps share the hub and run in order, so they are not parallel.
	step := func(name string, body func(t *testing.T)) {
		t.Helper()
		if !t.Run(name, func(t *testing.T) {
			f.t = t
			body(t)
		}) {
			t.FailNow()
		}
	}

	step("TheTaskHeadReadsTheBranchWhileDetached", func(t *testing.T) {
		_, deps := f.finalize("fourth", true)
		worktree := f.h.PairCodeWorktree("fourth")
		tip := f.headOf(worktree)
		gitkit.Git(t, worktree, "checkout", "-q", "--detach", tip+"^1")

		if got, err := deps.TaskHead(); err != nil || got != tip {
			t.Errorf("TaskHead() = %q, %v; want the branch tip %s", got, err, tip)
		}
		gitkit.Git(t, worktree, "checkout", "-q", f.branches["fourth"])
	})

	step("ADetachedTaskWorktreeIsRestoredOrNamedInItsRefusal", func(t *testing.T) {
		pair := f.atFinalize("fourth")
		head := f.headOf(pair.WorktreePath())
		gitkit.Git(t, pair.WorktreePath(), "checkout", "-q", "--detach")
		seedStencilCopies(t, fabriclayout.StencilsDir(pair.HubPath))
		stray := filepath.Join(pair.WorktreePath(), "stray.txt")
		shedAt := func(row string) *shedengine.Shed {
			t.Helper()
			status := shedengine.Status{State: shedengine.StateRunning, CurrentProducer: row}
			if err := state.WriteJSON(shedrun.StatusFile(pair, shedrun.SelfRunID), shedrun.StatusLock(pair, shedrun.SelfRunID), status); err != nil {
				t.Fatalf("write the run status: %v", err)
			}
			c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeTapestry}
			if err := c.wire(pair, pair.AnchorPath()); err != nil {
				t.Fatalf("wire() = %v; want nil", err)
			}
			c.location = pair
			if err := c.wireLanding(); err != nil {
				t.Fatalf("wireLanding() = %v; want nil", err)
			}
			shed, err := c.newShed()
			if err != nil {
				t.Fatalf("newShed() = %v; want nil", err)
			}
			return shed
		}
		requireRefusal := func(when string, err error, wants ...string) {
			t.Helper()
			if err == nil {
				t.Errorf("Restore() %s = nil; want a refusal", when)
				return
			}
			for _, want := range wants {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Restore() %s = %q; want it to hold %q", when, err, want)
				}
			}
		}

		requireRefusal("with no marker", shedAt("Drift-Verify").Restore(), head, "lym loom resume")

		if err := fabricengine.WriteDetachMarker(pair, f.branches["fourth"]); err != nil {
			t.Fatalf("WriteDetachMarker: %v", err)
		}
		if err := os.WriteFile(stray, []byte("stray\n"), 0o644); err != nil {
			t.Fatalf("write a stray file: %v", err)
		}
		requireRefusal("with a dirty worktree", shedAt("Drift-Verify").Restore(), "stray.txt", "lym loom resume")
		if err := shedAt("Finalize").Restore(); err != nil {
			t.Errorf("Restore() at Finalize with a dirty worktree = %v; want it left to the row", err)
		}

		if err := os.Remove(stray); err != nil {
			t.Fatalf("remove the stray file: %v", err)
		}
		if err := shedAt("Drift-Verify").Restore(); err != nil {
			t.Fatalf("Restore() of a clean marked worktree = %v; want nil", err)
		}
		if got := gitkit.CurrentBranch(t, pair.WorktreePath()); got != f.branches["fourth"] {
			t.Errorf("branch = %q; want %q", got, f.branches["fourth"])
		}
		if got := f.headOf(pair.WorktreePath()); got != head {
			t.Errorf("task branch = %s; want it unchanged at %s", got, head)
		}
		if _, stands, err := fabricengine.ReadDetachMarker(pair); err != nil || stands {
			t.Errorf("detach marker stands = %v, %v; want it gone", stands, err)
		}
	})

	step("AFirstLandingWithoutSquashIsATrailerMergeAndPushesNothing", func(t *testing.T) {
		originCode := f.originTip(f.branch)
		originRecords := gitkit.Git(t, f.h.RecordsBare, "for-each-ref", "refs/heads")

		deps := f.requireLands("one", false)

		// The task branch holds all of the parent, so a plain merge of it would fast-forward and commit nothing.
		f.requireTrailerMerge("one")
		tips["one"] = f.primeHead()
		records["one"] = f.recordsHead("one")
		entry := f.entry(pushledger.LandingKey)
		if len(entry.Landings) != 1 || entry.Landings[0].Run != "one" || entry.Landings[0].Tip != tips["one"] ||
			entry.Landings[0].RecordsCommit != records["one"] || entry.Landings[0].ParentBranch != f.branch {
			t.Errorf("landings = %+v; want one of run one at %s holding %s", entry.Landings, tips["one"], records["one"])
		}
		if !entry.PushNow {
			t.Error("landing key is not marked to push now; want the recorded landing to wake the pusher")
		}
		if got := f.originTip(f.branch); got != originCode {
			t.Errorf("origin parent branch = %s; want it unchanged at %s", got, originCode)
		}
		if got := gitkit.Git(t, f.h.RecordsBare, "for-each-ref", "refs/heads"); got != originRecords {
			t.Errorf("origin records branches = %q; want them unchanged: %q", got, originRecords)
		}
		if f.done("one") {
			t.Error("the board entry is done; want the mark left to the parent's pusher")
		}
		if got, err := deps.ParentPushState(); err != nil || got != (landingshed.ParentPush{Owed: true}) {
			t.Errorf("ParentPushState() = %+v, %v; want owed and not refused", got, err)
		}
		if got, err := deps.ParentAheadByOwed(); err != nil || !got {
			t.Errorf("ParentAheadByOwed() = %v, %v; want true with the landing's tip owed", got, err)
		}
	})

	step("AnUnreachableOriginIsATransientStopAndTheLandingLandsOnceOriginAnswers", func(t *testing.T) {
		fz, _ := f.finalize("two", true)
		before := f.primeHead()
		repos := []string{f.h.PrimeWorktree(), f.h.PrimeRecords()}
		urls := make([]string, len(repos))
		for i, repo := range repos {
			urls[i] = strings.TrimSpace(gitkit.Git(t, repo, "config", "--get", "remote.origin.url"))
			// A refused connection reads as unreachable, where a missing directory reads as a broken remote.
			gitkit.AllowHTTPTransport(t, repo)
			gitkit.Git(t, repo, "remote", "set-url", "origin", "http://127.0.0.1:1/x.git")
		}

		outcome, _, err := fz.Call(context.Background())

		if outcome != "" || shedengine.TransientOf(err) != shedengine.TransientGitTransport {
			t.Fatalf("Call() = %q, %v; want a git-transport transient stop", outcome, err)
		}
		if f.primeHead() != before || len(f.entry(pushledger.LandingKey).Landings) != 1 {
			t.Errorf("prime head = %s, landings = %+v; want nothing merged or recorded", f.primeHead(), f.entry(pushledger.LandingKey).Landings)
		}
		for i, repo := range repos {
			gitkit.Git(t, repo, "remote", "set-url", "origin", urls[i])
		}
		// With the parent ahead by the first landing's owed tip, the second lands on it.
		if outcome, pointer, err := fz.Call(context.Background()); err != nil || outcome != shedengine.Done {
			t.Fatalf("Call() with origin back = %q, %+v, %v; want Done", outcome, pointer, err)
		}
		tips["two"] = f.primeHead()
		records["two"] = f.recordsHead("two")
		if landings := f.entry(pushledger.LandingKey).Landings; len(landings) != 2 || landings[1].Run != "two" || landings[1].Tip != tips["two"] {
			t.Errorf("landings = %+v; want one and then two at %s", landings, tips["two"])
		}
	})

	step("AResumeOverAParentHoldingTheWorkRecordsItsHead", func(t *testing.T) {
		tips["three"] = f.merge("three", f.h.PrimeWorktree())

		f.requireLands("three", true)

		records["three"] = f.recordsHead("three")
		if landing := f.landingOf("three"); landing.Tip != tips["three"] || f.primeHead() != tips["three"] {
			t.Errorf("landing = %+v, prime head = %s; want one at %s with nothing new merged", landing, f.primeHead(), tips["three"])
		}
	})

	step("ALandLocallyCallWaitsForThePairPushLockAndKeepsTheHeldRecords", func(t *testing.T) {
		pair := f.location("three")
		recordsDir := f.h.PairRecordsSibling("three")
		// A status that differs from the committed one gives the call a records commit to make.
		status := shedengine.Status{State: shedengine.StatePaused, CurrentProducer: "Finalize"}
		if err := state.WriteJSON(shedrun.StatusFile(pair, shedrun.SelfRunID), shedrun.StatusLock(pair, shedrun.SelfRunID), status); err != nil {
			t.Fatalf("write the run status: %v", err)
		}
		before := f.headOf(recordsDir)

		release, err := fabricengine.HoldPairPushLock(pair)
		if err != nil {
			t.Fatalf("HoldPairPushLock: %v", err)
		}
		landed := make(chan error, 1)
		go func() { landed <- landLocally(pair, "three")(tips["three"]) }()
		// Nothing signals a blocked lock wait, so a short wait gives a call that ignores the lock time to commit.
		select {
		case err := <-landed:
			release()
			t.Fatalf("landLocally() returned %v with the push lock held; want it to wait", err)
		case <-time.After(300 * time.Millisecond):
		}
		if got := f.headOf(recordsDir); got != before {
			t.Errorf("records head = %s with the push lock held; want no commit past %s", got, before)
		}
		release()
		if err := <-landed; err != nil {
			t.Fatalf("landLocally() = %v; want nil", err)
		}

		if got := gitkit.Git(t, recordsDir, "log", "-1", "--format=%s"); got != "loom: status checkpoint for three" {
			t.Errorf("records head subject = %q; want the status checkpoint", got)
		}
		if landing := f.landingOf("three"); landing.Tip != tips["three"] || landing.RecordsCommit != records["three"] {
			t.Errorf("landing = %+v; want the landing at %s still holding %s", landing, tips["three"], records["three"])
		}
		if got := f.pairEntry("three"); !got.PushNow || got.Slug != "three" || got.Worktree != pair.WorktreePath() {
			t.Errorf("pair entry = %+v; want it marked to push now, naming the pair", got)
		}

		if _, err := pairteardown.PushRun(f.h.Location, pair, "three", pairteardown.RunPush{LockWait: fabriclayout.StatusPushLockWait, InsidePair: true}); err != nil {
			t.Fatalf("PushRun() = %v; want nil", err)
		}
		recordsRef := "refs/heads/" + fabriclayout.RecordsBranchName(f.branches["three"])
		if got, want := gitkit.RevParse(t, f.h.RecordsBare, recordsRef), gitkit.RevParse(t, recordsDir, records["three"]+"~1"); got != want {
			t.Errorf("origin records tip = %s; want %s, short of the held records commit", got, want)
		}

		// The prime records no parent pair, so a landing recorded from it has nowhere to go.
		if err := landLocally(f.h.Location, "none")(tips["three"]); err == nil || !strings.Contains(err.Error(), "way forward:") {
			t.Errorf("landLocally() from the prime = %v; want a refusal naming a way forward", err)
		}
	})

	step("ARefusedPushOfTheParentReadsAsRefusedWithItsWayForward", func(t *testing.T) {
		_, deps := f.finalize("fourth", true)
		refusal := fabriclayout.FailedPush{Repo: fabriclayout.RepoCode, RepoPath: f.h.PrimeWorktree(), Branch: f.branch, Prime: true, Class: fabriclayout.PushFailureHeldBack, WayForward: "run the recorded step"}
		if err := fabricengine.RecordPushFailure(f.h.Path, refusal, time.Now()); err != nil {
			t.Fatalf("RecordPushFailure: %v", err)
		}

		want := landingshed.ParentPush{Owed: true, Refused: true, WayForward: "run the recorded step"}
		if got, err := deps.ParentPushState(); err != nil || got != want {
			t.Errorf("ParentPushState() = %+v, %v; want %+v", got, err, want)
		}
		// The record would hold back the push of the next step.
		if err := fabricengine.ClearPushFailure(f.h.Path, fabriclayout.RepoCode, f.branch); err != nil {
			t.Fatalf("ClearPushFailure: %v", err)
		}
	})

	step("AChainOfOwnTipsReadsAsOwedUntilTheParentPushes", func(t *testing.T) {
		pairTwo := f.location("two")
		for _, slug := range []string{"one", "two", "three"} {
			landing := f.landingOf(slug)
			if landing.Tip != tips[slug] || landing.RecordsCommit != records[slug] || landing.ParentBranch != f.branch {
				t.Errorf("landing = %+v; want run %s at its own tip %s holding %s on %s", landing, slug, tips[slug], records[slug], f.branch)
			}
		}
		if got, err := parentAheadByOwed(f.location("one"))(); err != nil || !got {
			t.Errorf("parentAheadByOwed() with every landing commit recorded = %v, %v; want true", got, err)
		}

		// A records commit of run two past the one its landing holds is not sent while the landing stands.
		if _, err := pairteardown.PushRun(f.h.Location, pairTwo, "two", pairteardown.RunPush{LockWait: fabriclayout.StatusPushLockWait, InsidePair: true}); err != nil {
			t.Fatalf("PushRun(two) = %v; want nil", err)
		}
		gitkit.CommitFile(t, f.h.PairRecordsSibling("two"), "later.txt", "later\n", "records after the held one")
		if ahead, err := fabricengine.RunCommitsAhead(pairTwo); err != nil || ahead {
			t.Errorf("RunCommitsAhead(two) with its landing standing = %v, %v; want false", ahead, err)
		}

		f.pass(target)
		if left := f.entry(pushledger.LandingKey).Landings; len(left) != 0 {
			t.Fatalf("landings after the parent's push = %+v; want none", left)
		}
		if ahead, err := fabricengine.RunCommitsAhead(pairTwo); err != nil || !ahead {
			t.Errorf("RunCommitsAhead(two) after the parent's push = %v, %v; want true", ahead, err)
		}
	})

}

func TestLocalLanding_ADarnRunOfDocumentsStopsOnABrokenLink(t *testing.T) {
	tiergate.Require(t, 1)
	// The test is not parallel: the gate's calls need the built `lym` first on `PATH`, which the whole process shares.
	lymbin.PutFirstOnPath(t)

	f := newRunsFixture(t, "second")
	// A tier2 run fails, so the landing of the mended link also shows that none ran.
	writeConfigFile(t, boardConfigFile(f.h.Path, "gate"), strings.NewReplacer(
		"\ntiers: {}", `
tiers:
  tier0: {command: "go test -json {targets} {args}", all_targets: ./..., timeout_min: 5, counter: go-json}
  tier2: {command: "exit 7", timeout_min: 5, counter: exit-code}`,
		"\nlanguages: {}", "\nlanguages: {go: {}}",
		"  finalize: {tiers: [0], scope: all}", "  finalize: {tiers: [0, 2], scope: all}",
	).Replace(gateslot.ConfigTemplate()))
	// The run's template commit holds second.txt, which counts as a document here.
	writeConfigFile(t, boardConfigFile(f.h.Path, "darn"), darnConfig("3", "tree_scope: {}", `tree_scope: {"docs": "", "second.txt": "", "tools": "./tools/..."}`))
	prime, worktree := f.h.PrimeWorktree(), f.h.PairCodeWorktree("second")
	const toolsTest, parentToolsTest = "tools/tools_test.go", "package tools\n"
	filekit.WriteTree(t, prime, map[string]string{
		"go.mod":              "module example.com/documented\n\ngo 1.21\n",
		"links/links.go":      "package links\n",
		"links/links_test.go": linkGuardTest,
		toolsTest:             parentToolsTest,
	})
	for _, args := range [][]string{
		{"add", "go.mod", "links", "tools"},
		{"commit", "-q", "-m", "a module whose guard test reads the documents"},
		{"push", "-q"},
	} {
		gitkit.Git(t, prime, args...)
	}
	commit := func(rel, content, message string) {
		t.Helper()
		gitkit.CommitFile(t, worktree, rel, content, message)
	}
	pair := f.location("second")
	land := func() (shedengine.Outcome, shedengine.OutputPointer) {
		t.Helper()
		_, deps := f.finalize("second", true)
		deps.TraceFailure = nil
		deps.VerifyCommand = darnVerifySource(pair, recipeTrees(pair, shedrun.RecipeDarn)).command
		fz, err := landingshed.NewFinalize(deps)
		if err != nil {
			t.Fatalf("NewFinalize() error = %v", err)
		}
		outcome, pointer, err := fz.Call(context.Background())
		if err != nil {
			t.Fatalf("Call() error = %v; want nil", err)
		}
		return outcome, pointer
	}
	requireLinkStop := func(when string) {
		t.Helper()
		before := f.primeHead()
		outcome, pointer := land()
		if outcome != shedengine.Stuck || !strings.HasPrefix(pointer.Reason, landingshed.LandingStopPrefix) {
			t.Fatalf("Call() over %s = %q, %+v; want a landing stop", when, outcome, pointer)
		}
		_, rest, _ := strings.Cut(pointer.Reason, "log: ")
		logPath, _, _ := strings.Cut(rest, ";")
		log, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatalf("read the gate log the stop over %s names: %v", when, err)
		}
		if want := []gateslot.FailedTest{{Tier: 0, Package: "example.com/documented/links", Test: "TestLinks"}}; !slices.Equal(gateslot.NamedFailedTests(string(log)), want) {
			t.Errorf("failed tests of the gate over %s = %+v; want %+v", when, gateslot.NamedFailedTests(string(log)), want)
		}
		if got := f.primeHead(); got != before {
			t.Errorf("prime head = %s after the stop over %s; want it unmoved at %s", got, when, before)
		}
	}
	commit("docs/a.md", "[b](missing.md)\n", "a document with a broken link")
	requireLinkStop("a broken link")

	// The first landing merged the parent's module in, so the run can change its tools.
	commit(toolsTest, "package tools\n\nimport \"testing\"\n\nfunc TestTools(t *testing.T) {}\n", "a test of the tools")
	requireLinkStop("a broken link beside a change of the tools")

	// With the parent's tools back, the diff holds documents alone again.
	commit(toolsTest, parentToolsTest, "take the test of the tools out")
	commit("docs/a.md", "[b](b.md)\n", "mend the link")
	if outcome, pointer := land(); outcome != shedengine.Done {
		t.Fatalf("Call() over the mended link = %q, %+v; want Done", outcome, pointer)
	}
	if got := gitkit.Git(t, prime, "show", "HEAD:docs/a.md"); !strings.Contains(got, "(b.md)") {
		t.Errorf("docs/a.md on the parent = %q; want the mended link", got)
	}
}
