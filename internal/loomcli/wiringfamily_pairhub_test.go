// wiringfamily_pairhub_test.go holds the wiring family's broad test over the pair hub.
// Its steps drive seams that read the hub's config and records; the hardener, plan-review, risk-budget
// and tree-scope steps sit in wiringfamily_pairbudget_test.go and wiringfamily_treescope_test.go.

package loomcli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/darnengine"
	"github.com/Knatte18/loomyard/internal/driftcli"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/samplerengine"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// wiringPairHub returns a copy of the pair hub and the location of its template pair.
func wiringPairHub(t *testing.T) (*hubforge.Hub, *lymcwd.Location) {
	t.Helper()
	hub := copyHubTemplate(t, pairHubRegistration)
	location, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree(hubforge.TemplatePairSlug))
	if err != nil {
		t.Fatalf("ResolveWorktree(%s) = %v; want nil", hub.PairCodeWorktree(hubforge.TemplatePairSlug), err)
	}
	return hub, location
}

// wiringRunCLI runs the loom command tree with its working directory at cwd and returns the exit code and the output.
func wiringRunCLI(t *testing.T, cwd string, args ...string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	code := clihelp.ExecuteIn(Command(), cwd, &out, args)
	return code, out.String()
}

func TestWiring_SeamsReadConfigAndRecordsOverAPairHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hub, location := wiringPairHub(t)
	const slug = hubforge.TemplatePairSlug

	// No step is parallel: the steps share the repository,
	// and each runs after the ones whose writes it must not see.
	t.Run("GateFixerActsOnAPairAndNotOnThePrime", func(t *testing.T) { wiringGateFixerNeedsAPair(t, hub, location) })

	t.Run("ArmedWorktreeFileVerbsActFromTheRecordsSibling", func(t *testing.T) { wiringArmWorktreeFileVerbs(t, hub) })

	t.Run("CirclingPreRunResolvesTheSlugFromThePrime", func(t *testing.T) {
		code, out := wiringRunCLI(t, hub.PrimeWorktree(), "circling", "continue", slug)
		if code != 1 {
			t.Fatalf("exit = %d, out %s; want 1", code, out)
		}
		envelope.RequireErr(t, out, "loom: circling continue: the run has no status file")
	})

	t.Run("LandingSeamsFillForASamplerRecipe", func(t *testing.T) {
		boardDir := fabriclayout.BoardDir(location.HubPath)
		if err := os.MkdirAll(configengine.ConfigDir(boardDir), 0o755); err != nil {
			t.Fatalf("MkdirAll error = %v; want nil", err)
		}
		for module, contents := range map[string]string{
			"language": "skills:\n  - scribe:golang-testing\n",
			"darn":     darnengine.ConfigTemplate(),
			"sampler":  samplerengine.ConfigTemplate(),
		} {
			if err := os.WriteFile(configengine.ConfigFile(boardDir, module), []byte(contents), 0o644); err != nil {
				t.Fatalf("WriteFile(%s.yaml) error = %v; want nil", module, err)
			}
		}

		c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeSampler}
		if err := c.wire(location, location.AnchorPath()); err != nil {
			t.Fatalf("wire() = %v; want nil", err)
		}
		if err := c.wireLanding(); err != nil {
			t.Fatalf("wireLanding() = %v; want nil", err)
		}

		if want := []string{"scribe:golang-testing"}; !slices.Equal(c.env.Landing.LanguageSkills, want) {
			t.Errorf("env.Landing.LanguageSkills = %v; want %v", c.env.Landing.LanguageSkills, want)
		}
		if pr := c.env.Landing.PullRequest; pr.SessionLive == nil || pr.RegisterSession == nil {
			t.Errorf("after wireLanding: PullRequest.SessionLive nil = %v, RegisterSession nil = %v; want both filled", pr.SessionLive == nil, pr.RegisterSession == nil)
		}
		sampler := c.env.Sampler
		if sampler.Sessions == nil || sampler.SessionLive == nil || sampler.RegisterSession == nil || sampler.Watch == nil {
			t.Errorf("after wireLanding of a sampler seed: Sessions nil = %v, SessionLive nil = %v, RegisterSession nil = %v, Watch nil = %v; want them all set", sampler.Sessions == nil, sampler.SessionLive == nil, sampler.RegisterSession == nil, sampler.Watch == nil)
		}

		// The Describe table reads the unrun-tests record of the worktree's verify directory.
		seedStencilCopies(t, fabriclayout.StencilsDir(location.HubPath))
		const unrun = "gate test: the change adds or edits tier2 tests in lib that this call does not run: TestLate"
		log := filepath.Join(t.TempDir(), "verify.log")
		if err := os.WriteFile(log, []byte(unrun+"\n"), 0o644); err != nil {
			t.Fatalf("WriteFile(verify.log) error = %v; want nil", err)
		}
		if err := verifytree.RecordUnrunTests(verifytree.Dir(location.AnchorPath()), log); err != nil {
			t.Fatalf("RecordUnrunTests() error = %v; want nil", err)
		}
		table, err := c.env.DescribeTable()
		if err != nil {
			t.Fatalf("DescribeTable() error = %v; want nil", err)
		}
		if got := table.Values["unrun_tests"]; got != unrun {
			t.Errorf("Values[unrun_tests] = %q; want %q", got, unrun)
		}
	})

	t.Run("StartPusherAsksForThePairsPusher", func(t *testing.T) {
		var started []string
		c := &loomCLI{runID: shedrun.SelfRunID, pusherStart: func(target runpusher.Target) (bool, error) {
			if !target.Pair {
				t.Errorf("target.Pair = false; want a pair's target")
			}
			started = append(started, target.Location.WorktreeName+"/"+target.Slug)
			return false, nil
		}}
		if err := c.wire(location, location.AnchorPath()); err != nil {
			t.Fatalf("wire() = %v; want nil", err)
		}

		c.startPusher()

		if want := []string{"pair/pair"}; !slices.Equal(started, want) {
			t.Errorf("pushers asked for = %q; want %q", started, want)
		}
	})

	t.Run("DriftVerdictRendersTheScopeRecord", func(t *testing.T) {
		deps := landingDeps(location, shedrun.RecipeTapestry, weaverengine.Geometry{}, "task", "main",
			true, modelspec.Registry{}, &shuttleengine.Runner{}, landingshed.Config{}, "", nil, nil, planVerifySource(location), parentLockDeps(location, shedrun.SelfRunID, "", ""))

		if got, err := deps.DriftVerdict(); err != nil || got != "" {
			t.Fatalf("DriftVerdict() with no scope record = %q, %v; want an empty section and nil", got, err)
		}

		records := driftcli.RecordsDeps(location)
		records.CommitWithTrailers = func(relPaths []string, trailers []fabriclayout.Trailer) error {
			_, _, err := fabricengine.CommitAnchoredPathsWithTrailers(fabricengine.NewMutations(location.HubPath), location, relPaths, "seed the drift records", trailers, fabricengine.SyncOptions{})
			return err
		}
		err := driftengine.WriteRecords(records, func(scope *driftengine.ScopeRecord, _ *driftengine.JudgedRecord) error {
			scope.Scope = driftengine.ScopeFull
			return nil
		})
		if err != nil {
			t.Fatalf("WriteRecords() error = %v; want nil", err)
		}
		const want = "## Regression check\n\n- Scope: full.\n- Check: not run."
		if got, err := deps.DriftVerdict(); err != nil || got != want {
			t.Errorf("DriftVerdict() with a records commit = %q, %v; want %q, nil", got, err, want)
		}
	})

	t.Run("GoDriverDepsCarryTheNetworkWaitAndTheHandBacks", func(t *testing.T) {
		writeConfigFile(t, configengine.ConfigFile(hub.BoardDir(), "fabric"),
			strings.Replace(fabricengine.ConfigTemplate(), "push_ceiling_s: 300", "push_ceiling_s: 77", 1))
		writeConfigFile(t, boardConfigFile(hub.Path, "gate"), gateConfigWithTwoTiers())
		c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeTapestry}
		if err := c.wire(location, location.AnchorPath()); err != nil {
			t.Fatalf("wire() = %v; want nil", err)
		}

		deps, err := c.goDriverDepsFor(func() error { return nil })

		if err != nil {
			t.Fatalf("goDriverDepsFor() = %v; want nil", err)
		}
		if want := shedrun.DriveWaitRecord(location, shedrun.SelfRunID); deps.NetworkWaitCeiling != 77*time.Second || deps.WaitRecordPath != want {
			t.Errorf("ceiling = %s, wait record = %q; want 1m17s and %q", deps.NetworkWaitCeiling, deps.WaitRecordPath, want)
		}
		if !deps.PreconditionHaltsLeaveNoEntry {
			t.Error("PreconditionHaltsLeaveNoEntry = false; want true, since loom's shed restores before any row")
		}

		// A driver that took a passing probe for another driver would leave its stop without a hand-back.
		if err := os.MkdirAll(filepath.Dir(c.shedPaths.LockPath), 0o755); err != nil {
			t.Fatalf("MkdirAll() = %v; want nil", err)
		}
		synctest.Test(t, func(t *testing.T) {
			probe, free, err := lock.TryAcquireWriteLock(c.shedPaths.LockPath)
			if err != nil || !free {
				t.Fatalf("TryAcquireWriteLock(run lock) = %v, %v; want it taken", free, err)
			}
			time.AfterFunc(lock.ProbeGrace/5, func() { _ = probe.Release() })
			if held, err := deps.RunLockHeld(); held || err != nil {
				t.Errorf("RunLockHeld() during a passing probe = %v, %v; want false, nil", held, err)
			}
		})

		// Every arbiter spawn of the run went to stops already handed to the parent,
		// and the run halts again at their key.
		// The arbiter then refuses on its spent budget, and never answers with the question of an earlier stop.
		shedConfig, err := sheddriver.LoadConfig(fabricengine.ConfigDirs(location))
		if err != nil {
			t.Fatalf("LoadConfig() = %v; want nil", err)
		}
		statusPath, statusLock := shedrun.StatusFile(location, shedrun.SelfRunID), shedrun.StatusLock(location, shedrun.SelfRunID)
		arbiterDir := shedrun.ArbiterDir(location, shedrun.SelfRunID)
		t.Cleanup(func() {
			for _, path := range []string{statusPath, deps.SettlePath, arbiterDir} {
				_ = os.RemoveAll(path)
			}
		})
		if err := os.MkdirAll(filepath.Dir(statusLock), 0o755); err != nil {
			t.Fatalf("MkdirAll() = %v; want nil", err)
		}
		halted := shedengine.Status{
			State: shedengine.StateBlocked, CurrentProducer: loomshed.NameFinalize, Error: "the fixer needs a decision",
			History: []shedengine.HistoryEntry{{Producer: loomshed.NameFinalize, Outcome: shedengine.Stuck, Repeats: 1}},
		}
		if err := state.WriteJSON(statusPath, statusLock, halted); err != nil {
			t.Fatalf("seed the run status: %v", err)
		}
		spawned := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
		key := sheddriver.StopKeyOf(halted)
		_, maxSpawns := sheddriver.ArbiterLimits(shedConfig, sheddriver.Override{})
		for number := 1; number <= maxSpawns; number++ {
			attempt := sheddriver.Attempt{Number: number, StopKey: key, SpawnedAt: spawned, Deadline: spawned}
			if err := sheddriver.WriteAttempt(shedrun.ArbiterAttemptDir(location, shedrun.SelfRunID, number), attempt); err != nil {
				t.Fatalf("WriteAttempt(%d) = %v; want nil", number, err)
			}
		}
		handBack := sheddriver.SettleRecord{StopKey: key, Settler: shedrun.SettlerParent, Action: shedrun.SettleHandBack, At: spawned.Add(time.Minute)}
		if err := sheddriver.AppendSettleRecord(deps.SettlePath, handBack); err != nil {
			t.Fatalf("AppendSettleRecord() = %v; want nil", err)
		}
		envelopePath, err := deps.SaveEnvelope([]byte("{}"))
		if err != nil {
			t.Fatalf("SaveEnvelope() = %v; want nil", err)
		}

		outcome, err := deps.Arbiter.Judge(sheddriver.ArbiterRequest{EnvelopePath: envelopePath})

		if err == nil || !strings.Contains(err.Error(), "spawn budget spent") {
			t.Errorf("Judge() at a stop key already handed back = %+v, %v; want the spent budget's refusal", outcome, err)
		}
	})

	// The round's record names a red live gate and its ledger an open BLOCKING finding, over a level that does not read.
	t.Run("CirclingAcceptPassesOverAnOpenBlockingFindingAndARedGate", func(t *testing.T) {
		statusLock := shedrun.StatusLock(location, shedrun.SelfRunID)
		runDir := filepath.Join(loomengine.LoomReviewsDir(location), "code")
		beamConfig := configengine.ConfigFile(location.AnchorPath(), "beam")
		reviewPath := filepath.Join(runDir, "round-1", "reviewer", "round-1-review.md")
		ledgerPath := filepath.Join(runDir, "round-1", "judge", "round-1-bouncer-ledger.md")
		for _, dir := range []string{filepath.Dir(statusLock), filepath.Dir(reviewPath), filepath.Dir(ledgerPath), filepath.Dir(beamConfig)} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatalf("MkdirAll(%q) = %v; want nil", dir, err)
			}
		}
		awaiting := shedengine.Status{State: shedengine.StateAwaiting, CurrentProducer: loomshed.NameCodeBouncer}
		if err := state.WriteJSON(shedrun.StatusFile(location, shedrun.SelfRunID), statusLock, awaiting); err != nil {
			t.Fatalf("seed the run status: %v", err)
		}
		files := map[string]string{
			beamConfig: "autonomy: maybe\n",
			reviewPath: "review\n",
			filepath.Join(runDir, "round-1-escalation.md"): "---\nround: 1\ncause: budget\nunreadable: false\nlive_red: true\n---\n",
			ledgerPath: "---\nround: 1\nledger:\n  - key: alpha\n    status: open\n    rounds: [1]\n    class: design\n    severity: BLOCKING\n---\nprose\n",
		}
		for path, content := range files {
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
			}
		}
		t.Cleanup(func() { _ = os.Remove(beamConfig) })

		code, out := wiringRunCLI(t, location.WorktreePath(), "circling", "accept")

		if code != 0 {
			t.Fatalf("circling accept = %d, %s; want 0", code, out)
		}
		facts, found, err := shedadapters.ReadEscalationFacts(runDir)
		if err != nil || !found || facts.Decision != shedadapters.CirclingAccept {
			t.Errorf("ReadEscalationFacts() = %+v, %v, %v; want the recorded accept decision", facts, found, err)
		}
	})

	t.Run("DarnTreeScopeFollowsTheTaskDiff", func(t *testing.T) { wiringTreeScope(t, hub, location) })
	t.Run("HardenerRecipeWiresItsSettings", func(t *testing.T) { wiringHardenerRecipe(t, hub, location) })
	t.Run("RiskBudgetReachesEveryReader", func(t *testing.T) { wiringRiskBudgetReachesEveryReader(t, hub, location) })

	// This step comes last on the shared hub, since it leaves the template pair's checkout detached.
	t.Run("DetachedPairReadsTheTaskBranchFromItsMarker", func(t *testing.T) {
		branch := gitkit.CurrentBranch(t, location.WorktreePath())
		gitkit.Git(t, hub.PairCodeWorktree(slug), "checkout", "-q", "--detach")
		if err := fabricengine.WriteDetachMarker(location, branch); err != nil {
			t.Fatalf("WriteDetachMarker: %v", err)
		}
		c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeTapestry}
		if err := c.wire(location, location.AnchorPath()); err != nil {
			t.Fatalf("wire() = %v; want nil", err)
		}
		if err := c.wireLanding(); err != nil {
			t.Fatalf("wireLanding() = %v; want nil", err)
		}
		if got := c.env.Landing.TaskBranch; got != branch {
			t.Errorf("env.Landing.TaskBranch = %q; want %q", got, branch)
		}
	})

	t.Run("WeaverParentBranchReadsThePairsOriginRecord", wiringWeaverParentBranch)
	// This step takes a hub of its own, since it commits and repoints the pair's parent.
	t.Run("RiskBudgetFollowsTheTaskChange", wiringRiskBudgetFollowsTheChange)
	t.Run("RunOwnerVerdictReadsTheOwnersRecorded", wiringRunOwnerVerdict)
}

// wiringGateFixerNeedsAPair asserts that the wired gate fixer seam acts on the pair at location, not on hub's prime.
// The request names no gate entry, which only a seam that would spawn a fixer looks up and refuses.
func wiringGateFixerNeedsAPair(t *testing.T, hub *hubforge.Hub, location *lymcwd.Location) {
	for _, tt := range []struct {
		at          *lymcwd.Location
		wantRefusal bool
	}{
		{location, true},
		{hub.Location, false},
	} {
		c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeTapestry}
		if err := c.wire(tt.at, tt.at.AnchorPath()); err != nil {
			t.Fatalf("wire(%s) = %v; want nil", tt.at.WorktreeName, err)
		}
		_, err := c.env.GateFixer(shedrecipe.GateFixerRequest{Row: "Plan-Write"})
		if refused := err != nil && strings.Contains(err.Error(), "which has no fixer body"); refused != tt.wantRefusal || (!tt.wantRefusal && err != nil) {
			t.Errorf("Env.GateFixer() on %s error = %v; want a missing-body refusal: %v", tt.at.WorktreeName, err, tt.wantRefusal)
		}
	}
}

// wiringWeaverParentBranch pins that the wired RunDeps.ParentBranch refuses without an origin record.
// Once the pair has one, it returns the parent branch the record names.
// It runs over a temp-dir location whose records sibling is a repository of its own,
// which the origin read needs for its exclude file.
func wiringWeaverParentBranch(t *testing.T) {
	loc := hubLocation(t, "pair", ".")

	c := &loomCLI{runID: shedrun.SelfRunID}
	if err := c.wire(loc, loc.AnchorPath()); err != nil {
		t.Fatalf("wire() = %v; want nil", err)
	}
	if c.runDeps.ParentBranch == nil {
		t.Fatal("runDeps.ParentBranch = nil; want the origin-record reader")
	}

	records := fabricengine.RecordsWorktree(loc)
	if err := os.MkdirAll(records, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", records, err)
	}
	gitkit.Git(t, records, "init")

	const wantAbsent = "the pair has no fabric origin record"
	if _, err := c.runDeps.ParentBranch(); err == nil || err.Error() != wantAbsent {
		t.Fatalf("runDeps.ParentBranch() with no origin record error = %v; want %q", err, wantAbsent)
	}

	recordPath := fabricengine.OriginRecordPath(loc)
	if err := os.MkdirAll(filepath.Dir(recordPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(recordPath), err)
	}
	if err := os.WriteFile(recordPath, []byte(`{"parent_branch":"parent-branch"}`), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", recordPath, err)
	}

	got, err := c.runDeps.ParentBranch()
	if err != nil {
		t.Fatalf("runDeps.ParentBranch() error = %v; want nil", err)
	}
	if got != "parent-branch" {
		t.Errorf("runDeps.ParentBranch() = %q; want %q", got, "parent-branch")
	}
}

// wiringArmWorktreeFileVerbs arms lint-comments, lint-limits and lost-checks over hub.
// It arms them from the template pair's records sibling.
// Each verb acts on the code checkout beside it and names the checkout as its worktree.
// It also arms validate-description from a folder below the checkout's root.
// From there the verb checks the same change description it checks from the root.
func wiringArmWorktreeFileVerbs(t *testing.T, hub *hubforge.Hub) {
	root := hub.PairCodeWorktree(hubforge.TemplatePairSlug)
	sibling := hub.PairRecordsSibling(hubforge.TemplatePairSlug)

	subfolder := filepath.Join(root, "nested", "deeper")
	if err := os.MkdirAll(subfolder, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s) = %v; want nil", subfolder, err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Join(root, "nested")) })
	fromSubfolder := newLoomCLI()
	if _, err := fromSubfolder.arm(subfolder, validateDescriptionVerb, nil); err != nil {
		t.Fatalf("arm(%s, %s) = %v; want nil", subfolder, validateDescriptionVerb, err)
	}
	wantDescription := filepath.Join(root, "_lym", "landing", "summary.md")
	if fromSubfolder.env.DescriptionPath != wantDescription {
		t.Errorf("DescriptionPath = %q; want %q", fromSubfolder.env.DescriptionPath, wantDescription)
	}

	c := newLoomCLI()
	for verb, build := range map[string]func() *cobra.Command{
		"lint-comments": c.lintCommentsCmd, "lint-limits": c.lintLimitsCmd, "lost-checks": c.lostChecksCmd,
	} {
		if _, err := c.arm(sibling, verb, nil); err != nil {
			t.Fatalf("arm(%s, %s) = %v; want nil", sibling, verb, err)
		}
		var out bytes.Buffer
		exitCode := clihelp.Execute(build(), &out, nil)
		env := envelope.Decode(t, out.String())

		if exitCode != 0 || !env.OK {
			t.Fatalf("%s: exit code = %d, ok = %v, error = %q; want 0, true", verb, exitCode, env.OK, env.Error)
		}
		if got, _ := env.Raw["worktree"].(string); got != root {
			t.Errorf("%s: worktree = %q; want %q", verb, got, root)
		}
	}
}

// wiringRunOwnerVerdict covers the run owner verdict over a pair hub copy of its own,
// since the step pushes the board and repoints the origins.
// An origin's Bolt recording another machine as the prime's owner reads the run owned elsewhere with that owner.
// With both origins unreachable, the local board's owner decides.
// The landing's own check reads a machine name another machine registered as that machine.
func wiringRunOwnerVerdict(t *testing.T) {
	boardkit.InstallReplay(t)

	const slug = hubforge.TemplatePairSlug
	h, taskLocation := wiringPairHub(t)
	// The run is judged because its pair has a batten status file at the prime.
	running := shedengine.Status{CurrentProducer: "Run-Shed", State: shedengine.StateRunning}
	statusPath, statusLockPath := shedrun.StatusFile(h.Location, slug), shedrun.StatusLock(h.Location, slug)
	for _, dir := range []string{filepath.Dir(statusPath), filepath.Dir(statusLockPath)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("make the prime's batten status directory %s: %v", dir, err)
		}
	}
	if err := state.WriteJSON(statusPath, statusLockPath, running); err != nil {
		t.Fatalf("write the prime's batten status of %q: %v", slug, err)
	}

	boardConfig, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
	if err != nil {
		t.Fatalf("load board config: %v", err)
	}
	boardConfig.Path = h.BoardDir()
	board := boardengine.New(boardConfig)
	if _, err := board.UpsertTask(map[string]any{"slug": slug, "title": slug, "kind": "task", "labels": []string{"bug"}}); err != nil {
		t.Fatalf("seed board task %q: %v", slug, err)
	}
	if err := board.Sync(); err != nil {
		t.Fatalf("push the seeded board: %v", err)
	}
	if _, err := boardengine.SetOwners(h.BoardDir(), boardengine.OwnerRequest{Machine: "there", Prime: true, Takeover: true}); err != nil {
		t.Fatalf("record the owners: %v", err)
	}

	got, err := newLoomCLI().ownerOf(taskLocation, slug)

	if err != nil {
		t.Fatalf("ownerOf() error = %v; want nil", err)
	}
	if want := (ownerVerdict{Owner: "there", AdoptSubject: "root", Elsewhere: true}); got != want {
		t.Errorf("ownerOf() = %+v; want %+v", got, want)
	}

	repos := []string{h.PrimeWorktree(), h.PrimeRecords()}
	urls := make([]string, len(repos))
	for i, repo := range repos {
		urls[i] = strings.TrimSpace(gitkit.Git(t, repo, "config", "--get", "remote.origin.url"))
		gitkit.AllowHTTPTransport(t, repo)
	}
	setOrigins := func(url func(i int) string) {
		t.Helper()
		for i, repo := range repos {
			gitkit.Git(t, repo, "remote", "set-url", "origin", url(i))
		}
	}
	requireUnreachableVerdict := func(want ownerVerdict) {
		t.Helper()
		setOrigins(func(int) string { return "http://127.0.0.1:1/x.git" })
		if got, err := newLoomCLI().ownerOf(taskLocation, slug); err != nil || got != want {
			t.Errorf("ownerOf() with origin unreachable and the local board naming %q = %+v, %v; want %+v, nil", want.Owner, got, err, want)
		}
		setOrigins(func(i int) string { return urls[i] })
	}
	requireUnreachableVerdict(ownerVerdict{Owner: "there", AdoptSubject: "root", Elsewhere: true})

	// An owner write needs a reachable origin, so this machine takes the prime over between the two reads.
	here, err := machinename.ReadIdentity()
	if err != nil {
		t.Fatalf("read this machine's identity: %v", err)
	}
	if _, err := boardengine.SetOwners(h.BoardDir(), boardengine.OwnerRequest{Machine: here.Name, Prime: true, Takeover: true}); err != nil {
		t.Fatalf("record this machine as the owner: %v", err)
	}
	requireUnreachableVerdict(ownerVerdict{Owner: here.Name})

	// Another machine that registers the name this machine still goes by owns what is recorded under it.
	other := boardengine.Registration{Identity: machinename.Identity{ID: "id-other", Name: here.Name}}
	if _, err := boardengine.RegisterMachine(h.BoardDir(), other); err != nil {
		t.Fatalf("register another machine as %q: %v", here.Name, err)
	}
	landing := landingDeps(taskLocation, shedrun.RecipeTapestry, weaverengine.Geometry{}, "task", "main",
		true, modelspec.Registry{}, &shuttleengine.Runner{}, landingshed.Config{}, "", nil, nil, planVerifySource(taskLocation), parentLockDeps(taskLocation, shedrun.SelfRunID, "", ""))
	owner, subject, elsewhere, err := landing.OwnedElsewhere()
	if err != nil || owner != here.Name || subject != "root" || !elsewhere {
		t.Errorf("OwnedElsewhere() under a reused machine name = %q, %q, %t, %v; want %q, %q, true, nil", owner, subject, elsewhere, err, here.Name, "root")
	}
}
