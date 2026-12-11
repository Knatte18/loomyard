// wiringfamily_pairhub_test.go holds the wiring family's broad test over a hub holding one pair.
// The steps drive seams that read the hub's config and records.
// They cover the landing and describe seams wire fills, the circling pre-run and the pair slug read.
// They also cover the owner verdict and the arm of the worktree-file verbs.
// The hardener, plan-review and risk-budget steps sit in wiringfamily_pairbudget_test.go.

package loomcli

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/darnengine"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/samplerengine"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// wiringPairHub returns a copy of the one-pair hub and the location of its pair.
func wiringPairHub(t *testing.T) (*hubforge.Hub, *lymcwd.Location) {
	t.Helper()
	hub := hubforge.CopyHub(t, pairHubShape)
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

// TestWiring_SeamsReadConfigAndRecordsOverAPairHub proves the seams loomcli wires carry the hub's config and records.
// Its hub shape is the one-pair hub.
// The steps on the first copy run in order, each after the ones whose writes it must not see:
// the read-only circling refusals first, then the landing, pusher, drift verdict, describe and Go driver seams.
// The circling accept steps come last, since they write the beam config and a run status.
// The landing, drift verdict and Go driver steps write config or commit on the shared copy.
// They run in an order no later step on that copy is hurt by.
// The detached, arm, owner verdict, hardener, plan-review, risk budget and webster steps each take a hub of their own.
// No step is parallel: the steps share the repository and run in order.
func TestWiring_SeamsReadConfigAndRecordsOverAPairHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hub, location := wiringPairHub(t)
	const slug = hubforge.TemplatePairSlug

	t.Run("PairSlugOfAnswersEachWorktree", func(t *testing.T) {
		for _, tt := range []struct{ name, worktree, want string }{
			{"PairWorktreeAnswersItsSlug", hub.PairCodeWorktree(slug), slug},
			{"PrimeAnswersNone", hub.PrimeWorktree(), ""},
		} {
			t.Run(tt.name, func(t *testing.T) {
				resolved, err := lymcwd.ResolveWorktree(tt.worktree)
				if err != nil {
					t.Fatalf("ResolveWorktree(%q) error = %v; want nil", tt.worktree, err)
				}
				got, err := pairSlugOf(resolved)
				if err != nil {
					t.Fatalf("pairSlugOf() error = %v; want nil", err)
				}
				if got != tt.want {
					t.Errorf("pairSlugOf() = %q; want %q", got, tt.want)
				}
			})
		}
	})

	t.Run("CirclingPreRunResolvesTheTarget", func(t *testing.T) {
		for _, tt := range []struct {
			name, cwd, want string
			args            []string
		}{
			{"TaskWorktreeWithoutASlug", hub.PairCodeWorktree(slug), "loom: circling accept: the run has no status file", []string{"circling", "accept"}},
			{"SlugFromThePrime", hub.PrimeWorktree(), "loom: circling continue: the run has no status file", []string{"circling", "continue", slug}},
			{"SlugRequiredFromThePrime", hub.PrimeWorktree(), "loom: circling accept: slug required from the prime", []string{"circling", "accept"}},
			{"UnknownSlug", hub.PrimeWorktree(), `loom: circling accept: unknown slug "nope"`, []string{"circling", "accept", "nope"}},
		} {
			t.Run(tt.name, func(t *testing.T) {
				code, out := wiringRunCLI(t, tt.cwd, tt.args...)
				if code != 1 {
					t.Fatalf("exit = %d, out %s; want 1", code, out)
				}
				envelope.RequireErr(t, out, tt.want)
			})
		}
	})

	t.Run("LandingSeamsFillPerRecipe", func(t *testing.T) {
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

		for _, tt := range []struct {
			name    string
			recipe  string
			wantSet bool
		}{
			{"ASamplerSeedFillsTheSessionSeams", shedrun.RecipeSampler, true},
			{"ADarnSeedLeavesThemNil", shedrun.RecipeDarn, false},
		} {
			t.Run(tt.name, func(t *testing.T) {
				c := &loomCLI{runID: shedrun.SelfRunID, recipe: tt.recipe}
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
				set := sampler.Sessions != nil && sampler.SessionLive != nil && sampler.RegisterSession != nil && sampler.Watch != nil
				unset := sampler.Sessions == nil && sampler.SessionLive == nil && sampler.RegisterSession == nil && sampler.Watch == nil
				if tt.wantSet && !set || !tt.wantSet && !unset {
					t.Errorf("after wireLanding of a %s seed: Sessions nil = %v, SessionLive nil = %v, RegisterSession nil = %v, Watch nil = %v; want them set = %v", tt.recipe, sampler.Sessions == nil, sampler.SessionLive == nil, sampler.RegisterSession == nil, sampler.Watch == nil, tt.wantSet)
				}
			})
		}
	})

	t.Run("DetachedPairsReadTheTaskBranch", func(t *testing.T) {
		detached, pair := wiringPairHub(t)
		branch := gitkit.CurrentBranch(t, pair.WorktreePath())
		gitkit.Git(t, detached.PairCodeWorktree(slug), "checkout", "-q", "--detach")

		for _, tt := range []struct {
			name   string
			marked bool
		}{
			{"WithNoMarker", false},
			{"WithTheMarker", true},
		} {
			t.Run(tt.name, func(t *testing.T) {
				if tt.marked {
					if err := fabricengine.WriteDetachMarker(pair, branch); err != nil {
						t.Fatalf("WriteDetachMarker: %v", err)
					}
				}
				c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeTapestry}
				if err := c.wire(pair, pair.AnchorPath()); err != nil {
					t.Fatalf("wire() = %v; want nil", err)
				}
				if err := c.wireLanding(); err != nil {
					t.Fatalf("wireLanding() = %v; want nil", err)
				}
				if got := c.env.Landing.TaskBranch; got != branch {
					t.Errorf("env.Landing.TaskBranch = %q; want %q", got, branch)
				}
			})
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
		deps := landingDeps(location, shedrun.RecipeTapestry, websterengine.Geometry{}, "task", "main",
			true, modelspec.Registry{}, &shuttleengine.Runner{}, landingshed.Config{}, "", nil, nil, nil, planVerifySource(location), parentLockDeps(location, shedrun.SelfRunID, "", ""))

		if got, err := deps.DriftVerdict(); err != nil || got != "" {
			t.Fatalf("DriftVerdict() with no scope record = %q, %v; want an empty section and nil", got, err)
		}

		records := driftRecordsDeps(location)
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

	t.Run("DescribeTableCarriesTheDriftVerdict", func(t *testing.T) {
		seedStencilCopies(t, fabriclayout.StencilsDir(location.HubPath))
		err := driftengine.UpdateScope(driftengine.NewPaths(location.AnchorPath()), func(driftengine.ScopeRecord, bool) (driftengine.ScopeRecord, error) {
			return driftengine.ScopeRecord{Scope: driftengine.ScopeFull}, nil
		})
		if err != nil {
			t.Fatalf("UpdateScope() error = %v; want nil", err)
		}

		c := &loomCLI{runID: shedrun.SelfRunID}
		if err := c.wire(location, location.AnchorPath()); err != nil {
			t.Fatalf("wire() = %v; want nil", err)
		}
		table, err := c.env.DescribeTable()
		if err != nil {
			t.Fatalf("DescribeTable() error = %v; want nil", err)
		}

		const want = "## Regression check\n\n- Scope: full.\n- Check: not run."
		if got := table.Values["drift_verdict"]; got != want {
			t.Errorf("DescribeTable() drift_verdict = %q; want %q", got, want)
		}
	})

	t.Run("GoDriverDepsCarryTheConfiguredNetworkWait", func(t *testing.T) {
		writeConfigFile(t, configengine.ConfigFile(hub.BoardDir(), "fabric"),
			strings.Replace(fabricengine.ConfigTemplate(), "push_ceiling_s: 300", "push_ceiling_s: 77", 1))
		writeHubGateConfig(t, hub.Path, strings.Replace(gateConfigWithTwoTiers(), "scoper: none", "scoper: python", 1))
		c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeTapestry}
		if err := c.wire(location, location.AnchorPath()); err != nil {
			t.Fatalf("wire() = %v; want nil", err)
		}
		if c.env.HubLanguage != "python" {
			t.Errorf("wire() Env.HubLanguage = %q; want %q, the hub's gate.yaml scoper", c.env.HubLanguage, "python")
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
	})

	t.Run("CirclingAcceptRefusesOverAnUnreadInput", func(t *testing.T) {
		statusLock := shedrun.StatusLock(location, shedrun.SelfRunID)
		runDir := filepath.Join(loomengine.LoomReviewsDir(location), "code")
		beamConfig := configengine.ConfigFile(location.AnchorPath(), "beam")
		for _, dir := range []string{filepath.Dir(statusLock), runDir, filepath.Dir(beamConfig)} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatalf("MkdirAll(%q) = %v; want nil", dir, err)
			}
		}
		awaiting := shedengine.Status{State: shedengine.StateAwaiting, CurrentProducer: loomshed.NameCodeBouncer}
		if err := state.WriteJSON(shedrun.StatusFile(location, shedrun.SelfRunID), statusLock, awaiting); err != nil {
			t.Fatalf("seed the run status: %v", err)
		}
		// The round holds no ledger, so its facts name an unread input.
		files := map[string]string{
			beamConfig: "autonomy: maybe\n",
			filepath.Join(runDir, "round-1-review.md"):     "review\n",
			filepath.Join(runDir, "round-1-escalation.md"): "---\nround: 1\ncause: budget\nunreadable: false\nlive_red: false\n---\n",
		}
		for path, content := range files {
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
			}
		}

		code, out := wiringRunCLI(t, location.WorktreePath(), "circling", "accept")

		if code != 1 || !strings.Contains(out, "could not be read") || !strings.Contains(out, "fixes the beam.autonomy value the cause names") {
			t.Errorf("circling accept = %d, %s; want 1 and the refusal naming the unread input and the fix of the beam.autonomy value", code, out)
		}
	})

	// The steps below reuse the run, the round files and the pair's beam.yaml the step above wrote.
	// Each rewrites the two beam.yaml files it varies, and the last restores the Bolt file.
	writeBeamFiles := func(t *testing.T, pairBeam, boltSuffix string) {
		t.Helper()
		pairPath := configengine.ConfigFile(location.AnchorPath(), "beam")
		boltPath := configengine.ConfigFile(hub.BoardDir(), "beam")
		boltOriginal, err := os.ReadFile(boltPath)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("ReadFile(%q) = %v; want nil or a missing file", boltPath, err)
		}
		if err := os.MkdirAll(filepath.Dir(boltPath), 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(boltPath), err)
		}
		t.Cleanup(func() {
			if err == nil {
				_ = os.WriteFile(boltPath, boltOriginal, 0o644)
				return
			}
			_ = os.Remove(boltPath)
		})
		for path, content := range map[string]string{pairPath: pairBeam, boltPath: string(boltOriginal) + boltSuffix} {
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
			}
		}
	}

	t.Run("CirclingAcceptRefusesOverAnOverrideInTheBoltFile", func(t *testing.T) {
		writeBeamFiles(t, "autonomy: full\n", "autonomy_cells:\n  accept-held@full: held\n")

		code, out := wiringRunCLI(t, location.WorktreePath(), "circling", "accept")

		for _, want := range []string{"beam.autonomy_cells.accept-held@full", "--layer default", "from the prime worktree"} {
			if code != 1 || !strings.Contains(out, want) {
				t.Errorf("circling accept = %d, %s; want 1 and a refusal containing %q", code, out, want)
			}
		}
	})

	t.Run("CirclingAcceptRefusesOverABoltFileThatDoesNotParse", func(t *testing.T) {
		writeBeamFiles(t, "autonomy: full\n", "autonomy_cells: [unclosed\n")

		code, out := wiringRunCLI(t, location.WorktreePath(), "circling", "accept")

		for _, want := range []string{configengine.ConfigFile(hub.BoardDir(), "beam"), "did not read", "narrowest verdict"} {
			if code != 1 || !strings.Contains(out, want) {
				t.Errorf("circling accept = %d, %s; want 1 and a refusal containing %q", code, out, want)
			}
		}
	})

	t.Run("CirclingAcceptPassesOverAnOpenBlockingFindingAtFull", func(t *testing.T) {
		writeBeamFiles(t, "autonomy: full\n", "")
		runDir := filepath.Join(loomengine.LoomReviewsDir(location), "code")
		const ledger = "---\nround: 1\nledger:\n  - key: alpha\n    status: open\n    rounds: [1]\n    class: design\n    severity: BLOCKING\n---\nprose\n"
		if err := os.WriteFile(filepath.Join(runDir, "round-1-bouncer-ledger.md"), []byte(ledger), 0o644); err != nil {
			t.Fatalf("seed the round's ledger: %v", err)
		}

		code, out := wiringRunCLI(t, location.WorktreePath(), "circling", "accept")

		if code != 0 {
			t.Fatalf("circling accept = %d, %s; want 0", code, out)
		}
		facts, found, err := shedadapters.ReadEscalationFacts(runDir)
		if err != nil || !found || facts.Decision != shedadapters.CirclingAccept {
			t.Errorf("ReadEscalationFacts() = %+v, %v, %v; want the recorded accept decision", facts, found, err)
		}
	})

	t.Run("ArmedWorktreeFileVerbsActFromTheRecordsSibling", wiringArmWorktreeFileVerbs)
	t.Run("RunOwnerVerdictReadsTheOwnersRecorded", wiringRunOwnerVerdict)
	t.Run("HardenerRecipeWiresItsSettingsAndTreeScope", wiringHardenerRecipe)
	t.Run("PlanReviewSkipFollowsTheGenerationClass", wiringPlanReviewSkip)
	t.Run("RiskBudgetFollowsTheTaskChange", wiringRiskBudgetFollowsTheChange)
	t.Run("RiskBudgetRanksAMovedFileByBothPaths", wiringRiskBudgetRanksAMovedFile)
	t.Run("RiskBudgetReachesEveryReader", wiringRiskBudgetReachesEveryReader)
	t.Run("WebsterParentBranchReadsThePairsOriginRecord", wiringWebsterParentBranch)
}

// wiringWebsterParentBranch pins that the wired RunDeps.ParentBranch refuses without an origin record.
// Once the pair has one, it returns the parent branch the record names.
// It runs over a temp-dir location whose records sibling is a repository of its own.
// The origin read seeds that repository's exclude file.
func wiringWebsterParentBranch(t *testing.T) {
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

// wiringArmWorktreeFileVerbs arms fmt and lint-comments with the cwd at a worktree's records sibling.
// Both act on the code checkout beside it, over a pair hub copy of their own.
// fmt rewrites a checkout file named by its absolute path, and lint-comments names the checkout as its worktree.
// Armed below the anchor, fmt reads a relative path from the caller's directory.
// The steps commit and write files, so they run in order over the copy.
func wiringArmWorktreeFileVerbs(t *testing.T) {
	hub, _ := wiringPairHub(t)
	root := hub.PairCodeWorktree(hubforge.TemplatePairSlug)
	sibling := hub.PairRecordsSibling(hubforge.TemplatePairSlug)
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", path, err)
		}
	}
	write(filepath.Join(root, "clean.go"), formattedGo)
	gitkit.Git(t, root, "add", "-A")
	gitkit.Git(t, root, "commit", "-q", "-m", "clean")
	misformatted := filepath.Join(root, "b.go")
	write(misformatted, misformattedGo)

	execute := func(t *testing.T, cwd, verb string, args ...string) (int, envelope.Envelope) {
		t.Helper()
		c := newLoomCLI()
		if _, err := c.arm(cwd, verb, args); err != nil {
			t.Fatalf("arm(%s, %q) = %v; want nil", cwd, verb, err)
		}
		cmd := c.fmtCmd()
		if verb == "lint-comments" {
			cmd = c.lintCommentsCmd()
		}
		var out bytes.Buffer
		exitCode := clihelp.Execute(cmd, &out, args)
		return exitCode, envelope.Decode(t, out.String())
	}

	t.Run("FmtRewritesAFileOfTheCheckout", func(t *testing.T) {
		exitCode, env := execute(t, sibling, "fmt", misformatted)

		if exitCode != 0 || !env.OK {
			t.Fatalf("exit code = %d, ok = %v, error = %q; want 0, true", exitCode, env.OK, env.Error)
		}
		got, err := os.ReadFile(misformatted)
		if err != nil {
			t.Fatalf("ReadFile(%s): %v", misformatted, err)
		}
		if string(got) != formattedGo {
			t.Errorf("b.go = %q; want %q", got, formattedGo)
		}
	})

	t.Run("FmtReadsARelativePathFromTheCallersDirectory", func(t *testing.T) {
		sub := filepath.Join(root, "sub")
		if err := os.Mkdir(sub, 0o755); err != nil {
			t.Fatalf("Mkdir(%s): %v", sub, err)
		}
		below := filepath.Join(sub, "a.go")
		atAnchor := filepath.Join(root, "a.go")
		write(below, misformattedGo)
		write(atAnchor, misformattedGo)

		exitCode, env := execute(t, sub, "fmt", "a.go")

		if exitCode != 0 || !env.OK {
			t.Fatalf("exit code = %d, ok = %v, error = %q; want 0, true", exitCode, env.OK, env.Error)
		}
		for path, want := range map[string]string{below: formattedGo, atAnchor: misformattedGo} {
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("ReadFile(%s): %v", path, err)
			}
			if string(got) != want {
				t.Errorf("%s = %q; want %q", path, got, want)
			}
		}
	})

	t.Run("LintCommentsLintsTheCheckout", func(t *testing.T) {
		exitCode, env := execute(t, sibling, "lint-comments")

		if exitCode != 0 || !env.OK {
			t.Fatalf("exit code = %d, ok = %v, error = %q; want 0, true", exitCode, env.OK, env.Error)
		}
		if got, _ := env.Raw["worktree"].(string); got != root {
			t.Errorf("worktree = %q; want %q", got, root)
		}
	})
}

// wiringRunOwnerVerdict covers the run owner verdict under a fixed machine name, one pair hub copy per row.
// The hub's Bolt origin records the owners.
// The run's pair has a batten status file at the prime, so the reconcile judges it.
// An origin's Bolt recording another machine as the prime's owner reads the run owned elsewhere with that owner;
// with both origins unreachable, the local board's owner decides.
// Each row takes a copy of its own, since it pushes the board and repoints the origins.
func wiringRunOwnerVerdict(t *testing.T) {
	boardkit.InstallReplay(t)

	const slug = hubforge.TemplatePairSlug
	const here = "here"
	tests := []struct {
		name string
		// recorder is the machine the board records as the prime's owner, whom the run's root task reads as its owner.
		recorder string
		// unreachable points both origin URLs at an address nothing answers before the verdict.
		unreachable bool
		want        ownerVerdict
	}{
		{name: "OriginRecordingAnotherOwnerReadsOwnedElsewhere", recorder: "there", want: ownerVerdict{Owner: "there", AdoptSubject: "root", Elsewhere: true}},
		{name: "UnreachableOriginReadsTheLocalBoardOwnedElsewhere", recorder: "there", unreachable: true, want: ownerVerdict{Owner: "there", AdoptSubject: "root", Elsewhere: true}},
		{name: "UnreachableOriginReadsTheLocalBoardOwnedHere", recorder: here, unreachable: true, want: ownerVerdict{Owner: here, AdoptSubject: "root"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, taskLocation := wiringPairHub(t)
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
			request := boardengine.OwnerRequest{Machine: tt.recorder, Prime: true, Takeover: true}
			if _, err := boardengine.SetOwners(h.BoardDir(), request); err != nil {
				t.Fatalf("record the owners: %v", err)
			}
			if tt.unreachable {
				for _, repo := range []string{h.PrimeWorktree(), h.PrimeRecords()} {
					gitkit.AllowHTTPTransport(t, repo)
					gitkit.Git(t, repo, "remote", "set-url", "origin", "http://127.0.0.1:1/x.git")
				}
			}

			got, err := runOwnerVerdict(taskLocation, slug, func() (machinename.Identity, error) { return machinename.Identity{Name: here}, nil })

			if err != nil {
				t.Fatalf("runOwnerVerdict() error = %v; want nil", err)
			}
			if got != tt.want {
				t.Errorf("runOwnerVerdict() = %+v; want %+v", got, tt.want)
			}
		})
	}
}
