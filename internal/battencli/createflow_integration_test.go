// createflow_integration_test.go walks one hub through what `lym batten run` refuses before it writes anything.
// It then walks the whole run of one task: the create row, its Claude account, the seeded child and the teardown.
// It ends with dobby's admission of a task start, which reserves a session of the account the flow set up.

package battencli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/testkit/accountkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestBattenRun_RefusesWhatItMustThenCreatesSeedsRunsLandsAndTearsDownATask walks one hub through a batten run.
// A verb over a stale build stamp reconciles the hub base.
// The run refuses, before it writes anything, a task another machine owns and an arras entry with no stored record.
// It also refuses the four verbs from the records prime, a dirty prime, a leftover branch and a half-made pair.
// A create whose account cannot be resolved is refused too.
// The same hub then runs one task, whose create row resumes after the half-made pair's remedy and picks no account.
// The run reconciles the pair, seeds the child from the task's own entry, runs the rows, lands and tears the pair down.
// The last step reserves the first session of a task start, which overwrites the board.
//
// It is not parallel: it installs the process-wide worktree seam, and it sets HOME and XDG_STATE_HOME.
// The account directories and the machine's session registry live under those two.
func TestBattenRun_RefusesWhatItMustThenCreatesSeedsRunsLandsAndTearsDownATask(t *testing.T) {
	tiergate.Require(t, 1)

	h := copyHub(t, hubforge.Shape{Anchor: "."})
	ctx := context.Background()
	// A failed step ends the flow: each step starts from what the one before it left.
	step := func(name string, run func(t *testing.T)) {
		t.Helper()
		if !t.Run(name, run) {
			t.FailNow()
		}
	}

	// A fresh copy's build stamp is stale, so this step runs first.
	step("StaleStampReconcilesTheHubBase", func(t *testing.T) {
		gitkit.CommitFile(t, h.BoardDir(), configengine.ConfigFileRel("loom"), "code_max_bounces: 2\n", "fixture: old loom key")

		// The status verb names no run here, which arm may refuse; the reconcile comes first.
		_, _ = (&battenCLI{}).arm(h.PrimeWorktree(), "status", nil)

		base, err := os.ReadFile(configengine.ConfigFile(h.BoardDir(), "loom"))
		if err != nil {
			t.Fatalf("read the hub base loom.yaml: %v", err)
		}
		if got := string(base); !strings.Contains(got, "max_bounces: 2") || strings.Contains(got, "code_max_bounces") {
			t.Errorf("hub base loom.yaml = %q; want the old key nested", got)
		}
	})

	step("NotifyWritesNothingWithoutAnOrchStrand", func(t *testing.T) {
		c := wireForHub(t, h, "a-slug", nil)
		orchDir := orchcli.PrimePaths(h.Location).Dir

		if posted, err := c.env.InnerRun.Notify(ctx, "batten a-slug: child left running"); err != nil || posted {
			t.Fatalf("Notify() = %v, %v; want the notice reported not posted, without an error", posted, err)
		}

		// Reading the orch state leaves its lock file; nothing else may appear.
		entries, err := os.ReadDir(orchDir)
		if err != nil && !os.IsNotExist(err) {
			t.Fatalf("read %s: %v", orchDir, err)
		}
		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name(), ".lock") {
				t.Errorf("%s holds %s; want only lock files", orchDir, entry.Name())
			}
		}
	})

	step("FirstRunOfATaskAnotherMachineOwnsWritesNoSeed", func(t *testing.T) {
		const slug = "owned-elsewhere"
		owners := boardengine.Owners{Prime: "there", Entries: map[string]boardengine.OwnerEntry{slug: {IsTask: true}}}
		fake := &fakeOwners{machine: "here", owners: owners}
		c := &battenCLI{owner: fake.seams()}
		run := &cobra.Command{Use: "run", PersistentPreRunE: c.resolvePersistentPreRun, RunE: func(*cobra.Command, []string) error { return nil }}

		var out bytes.Buffer
		exitCode := clihelp.ExecuteIn(run, h.Location.WorktreePath(), &out, []string{slug})

		if exitCode != dobbyengine.PassExitOwnedElsewhere {
			t.Errorf("run exit code = %d; want %d", exitCode, dobbyengine.PassExitOwnedElsewhere)
		}
		for _, want := range []string{"there", "`lym adopt root`"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("run output = %q; want it to carry %q", out.String(), want)
			}
		}
		if _, found, readErr := shedrun.ReadSeed(h.Location, slug); readErr != nil || found {
			t.Errorf("ReadSeed(%q) = (found %v, err %v); want no seed after the refusal", slug, found, readErr)
		}
	})

	step("ArrasEntryWithNoStoredRecordRefusesBeforeAnyWrite", func(t *testing.T) {
		const slug = "arras-task"
		board := openHubBoard(t, h)
		if _, err := board.UpsertTask(map[string]any{"slug": slug, "title": slug, "kind": "task", "labels": []string{"bug"}}); err != nil {
			t.Fatalf("seed board entry %s: %v", slug, err)
		}
		// A new task is a draft, which a fresh run refuses before this check.
		if err := board.SetStatus(slug, nil); err != nil {
			t.Fatalf("release board task %s: %v", slug, err)
		}
		// The board refuses to release an arras task with no stored record, so the recipe is set after the release.
		if _, err := board.UpsertTask(map[string]any{"slug": slug, "recipe": shedrun.RecipeArras}); err != nil {
			t.Fatalf("set the arras recipe of %s: %v", slug, err)
		}
		fake := &fakeOwners{machine: "here", owners: boardengine.Owners{Prime: "here", Entries: map[string]boardengine.OwnerEntry{}}}
		c := &battenCLI{owner: fake.seams()}

		_, err := c.armAt(h.Location, slug, true, "run")

		if err == nil {
			t.Fatal("armAt(run) of an arras entry with no stored record = nil; want a refusal")
		}
		for _, want := range []string{loomrecipe.NoStoredRecordRefusal(slug), `lym board upsert '{"slug":"` + slug + `","recipe":"motif"}'`} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("armAt(run) error = %q; want it to carry %q", err.Error(), want)
			}
		}
		if fake.pulls != 0 || len(fake.sets) != 0 {
			t.Errorf("owner seams saw %d pulls and writes %v; want none", fake.pulls, fake.sets)
		}
		assertNoRunWritten(t, h.Location, slug)
		if _, err := os.Stat(h.PairCodeWorktree(slug)); !os.IsNotExist(err) {
			t.Errorf("task worktree after the refused run: stat err %v; want none made", err)
		}
	})

	step("TheFourVerbsRefuseFromTheRecordsPrimeAndSeedNothingThere", func(t *testing.T) {
		recordsPrimeCwd := h.PrimeRecords()

		for _, verb := range []string{"run", "step", "status", "pause"} {
			t.Run(verb, func(t *testing.T) {
				var out bytes.Buffer
				exitCode := clihelp.ExecuteIn(Command(), recordsPrimeCwd, &out, []string{verb, "some-slug"})

				if exitCode != 1 {
					t.Fatalf("ExecuteIn(%s) from the records prime exit code = %d; want 1; output: %s", verb, exitCode, out.String())
				}
				if !strings.Contains(out.String(), "records sibling") {
					t.Errorf("%s refusal = %q; want it to name the records sibling", verb, out.String())
				}
				if !strings.Contains(out.String(), "this verb runs from the hub's prime worktree or a beam") {
					t.Errorf("%s refusal = %q; want the prime-or-beam wording", verb, out.String())
				}
			})
		}

		if pathExists(filepath.Join(recordsPrimeCwd, "_lym", "shed", "some-slug")) {
			t.Errorf("a run directory was seeded under the records prime; the refusal must land before the auto-seed")
		}
	})

	step("DirtyPrimeBlocksTheCreateRowBeforeAnythingIsCreated", func(t *testing.T) {
		const slug = "batten-dirty-prime"
		readmePath := filepath.Join(h.PrimeWorktree(), "README")
		clean, err := os.ReadFile(readmePath)
		if err != nil {
			t.Fatalf("read the prime README: %v", err)
		}
		if err := os.WriteFile(readmePath, []byte("dirtied for the test\n"), 0o644); err != nil {
			t.Fatalf("dirty prime README: %v", err)
		}
		// The later steps need a clean prime.
		t.Cleanup(func() {
			if err := os.WriteFile(readmePath, clean, 0o644); err != nil {
				t.Errorf("restore the prime README: %v", err)
			}
		})

		c := wireForHub(t, h, slug, func(statusPath, statusLockPath string) (shedengine.Status, bool, error) {
			t.Fatal("ReadStatus must not be called: the create row must block before the poll row ever runs")
			return shedengine.Status{}, false, nil
		})
		seedEntryStatus(t, c, battenrecipe.NameWorktreeCreate, shedengine.StateRunning, nil)
		shed, err := battenrecipe.New(c.env, c.shedPaths)
		if err != nil {
			t.Fatalf("battenrecipe.New: %v", err)
		}

		result, err := shed.Run(ctx)
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if result.Outcome != shedengine.RunBlocked {
			t.Errorf("Outcome = %q; want %q", result.Outcome, shedengine.RunBlocked)
		}
		if result.HaltedProducer != battenrecipe.NameWorktreeCreate {
			t.Errorf("HaltedProducer = %q; want %q", result.HaltedProducer, battenrecipe.NameWorktreeCreate)
		}
		if pathExists(h.PairCodeWorktree(slug)) {
			t.Errorf("pair exists even though the create row blocked before creating anything: %s", h.PairCodeWorktree(slug))
		}
	})

	step("LeftoverBranchIsRewordedForPrimeAndResolvesNoAccount", func(t *testing.T) {
		const slug = "batten-leftover-branch"
		gitkit.MustRun(t, h.PrimeWorktree(), "git", "branch", slug)
		seedBoardTask(t, h, slug, "tapestry")

		c := wireForHub(t, h, slug, func(statusPath, statusLockPath string) (shedengine.Status, bool, error) {
			t.Fatal("ReadStatus must not be called: the create row must fail before the poll row ever runs")
			return shedengine.Status{}, false, nil
		})
		c.owner = hubOwnerSeams(h.Location, context.Background)
		recorder := &accountResolutionRecorder{}
		recorder.wrap(c)

		err := c.env.CreateWorktree(ctx, holdNothing)
		if err == nil {
			t.Fatal("CreateWorktree() error = nil; want the leftover-branch refusal")
		}
		// The claim written before the pair is created stays on the refused row.
		board, openErr := boardengine.OpenHub(h.Location.HubPath)
		if openErr != nil {
			t.Fatalf("OpenHub: %v", openErr)
		}
		task, found, getErr := board.GetTask(slug)
		if getErr != nil || !found || task.Status == nil || *task.Status != "starting · Worktree-Create" {
			t.Errorf("board entry after the refused row = %+v, found %v, err %v; want status %q", task, found, getErr, "starting · Worktree-Create")
		}
		var precondition *battenshed.PreconditionError
		if !errors.As(err, &precondition) {
			t.Errorf("CreateWorktree() error = %v; want a *battenshed.PreconditionError", err)
		}
		if strings.Contains(err.Error(), "lym fabric checkout") {
			t.Errorf("CreateWorktree() error = %q; want it to never name \"lym fabric checkout\" from prime", err.Error())
		}
		for _, want := range []string{slug, "lym batten cancel " + slug + " --remove"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("CreateWorktree() error = %q; want it to contain %q", err.Error(), want)
			}
		}
		if len(recorder.resolutions) != 0 {
			t.Errorf("account resolutions after a failed add = %v; want none", recorder.resolutions)
		}

		gitkit.MustRun(t, h.PrimeWorktree(), "git", "branch", "-D", slug)
	})

	step("IncompletePairRefusesRatherThanSkippingAdd", func(t *testing.T) {
		const slug = "batten-incomplete-pair"
		target := h.PairCodeWorktree(slug)
		gitkit.MustRun(t, h.PrimeWorktree(), "git", "worktree", "add", "-b", slug, target)

		c := wireForHub(t, h, slug, func(statusPath, statusLockPath string) (shedengine.Status, bool, error) {
			t.Fatal("ReadStatus must not be called: the create row must refuse before the poll row ever runs")
			return shedengine.Status{}, false, nil
		})

		err := c.env.CreateWorktree(ctx, holdNothing)
		if err == nil {
			t.Fatal("CreateWorktree() error = nil; want a refusal naming the incomplete pair, not silent success")
		}
		for _, want := range []string{slug, "not fully created", "lym fabric remove --force " + slug, "git branch -D " + slug} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("CreateWorktree() error = %q; want it to contain %q", err.Error(), want)
			}
		}
		// The refusal is read-only: it makes no repair attempt and leaves no partial Add further along than where it started.
		if pathExists(h.PairRecordsSibling(slug)) {
			t.Errorf("the pair's other-side worktree exists after the refusal; want CreateWorktree to have made no repair attempt")
		}

		mustRunGit(t, h.PrimeWorktree(), "worktree", "remove", "--force", target)
		mustRunGit(t, h.PrimeWorktree(), "branch", "-D", slug)
	})

	// The account steps read the account directories under HOME and the registry under XDG_STATE_HOME.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	keeper, ok := shuttleengines.AccountKeeper(configengine.Dirs{}, shuttleengine.Worktree{})
	if !ok {
		t.Fatal("AccountKeeper() found none")
	}
	if err := keeper.RegisterAccount(1); err != nil {
		t.Fatalf("RegisterAccount(1) = %v; want nil", err)
	}
	writeTestFile(t, configengine.LocalFile(h.Location.AnchorPath(), "beam"), "account: 1\n")
	accountDir := filepath.Join(home, accountkit.AccountDirName)

	step("AccountCheckRefusesEarlyNamingTheLoginOrTheWayToRegister", func(t *testing.T) {
		create := func(slug string) error {
			return wireForHub(t, h, slug, nil).env.CreateWorktree(ctx, holdNothing)
		}

		const noLogin = "acct-no-login"
		if err := create(noLogin); err == nil || !strings.Contains(err.Error(), accountDir) {
			t.Errorf("CreateWorktree(%s) with no login = %v; want a refusal naming %s", noLogin, err, accountDir)
		}

		writeTestFile(t, filepath.Join(accountDir, accountkit.CredentialsFileName), "{}")
		const unregistered = "acct-unregistered"
		if _, err := openHubBoard(t, h).UpsertTask(map[string]any{
			"slug": unregistered, "title": "T", "kind": "task", "labels": []string{"bug"}, "account": "3",
		}); err != nil {
			t.Fatalf("seed the board entry of %s naming account 3: %v", unregistered, err)
		}
		if err := create(unregistered); err == nil || !strings.Contains(err.Error(), "lym claude account register 3") {
			t.Errorf("CreateWorktree(%s) naming account 3 = %v; want a refusal naming `lym claude account register 3`", unregistered, err)
		}
	})

	const slug = "batten-flow"
	const otherSlug = "batten-flow-other"
	branch := "r4/" + slug

	step("IncompletePairRemedyWorksVerbatimOnAPrefixedHub", func(t *testing.T) {
		// A branch prefix seeded into the fabric config changes every pair created after it.
		hubforge.SeedFabricConfig(t, h, "branch_prefix: r4/\npathspec: \"\"\n")
		target := h.PairCodeWorktree(slug)
		gitkit.MustRun(t, h.PrimeWorktree(), "git", "worktree", "add", "-b", branch, target)

		// Stands in for Add's later step, which creates the other side's worktree.
		// It runs directly rather than through Add, so the junctions this step needs stay missing.
		recordsRepoRoot, err := fabricengine.RecordsRepoRoot(h.Location)
		if err != nil {
			t.Fatalf("resolve records repo root: %v", err)
		}
		gitkit.MustRun(t, recordsRepoRoot, "git", "worktree", "add", "-b", fabriclayout.RecordsBranchName(branch), h.PairRecordsSibling(slug))

		c := wireForHub(t, h, slug, func(statusPath, statusLockPath string) (shedengine.Status, bool, error) {
			t.Fatal("ReadStatus must not be called by the create row")
			return shedengine.Status{}, false, nil
		})

		err = c.env.CreateWorktree(ctx, holdNothing)
		if err == nil {
			t.Fatal("CreateWorktree() error = nil; want the incomplete-pair refusal")
		}
		removeCommand := "lym fabric remove --force " + slug
		branchCommand := "git branch -D " + branch
		for _, want := range []string{removeCommand, branchCommand} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("CreateWorktree() error = %q; want it to contain %q", err.Error(), want)
			}
		}

		// The remedy, verbatim: the fabric verb's own engine call with --force, then the branch, only if it survived the removal.
		cfg, err := fabricengine.LoadConfig(configengine.Dirs{Board: fabriclayout.BoardDir(h.Location.HubPath)})
		if err != nil {
			t.Fatalf("load fabric config: %v", err)
		}
		if _, err := fabricengine.NewTopology(cfg).Remove(h.Location, slug, true, false, ""); err != nil {
			t.Fatalf("%s: %v", removeCommand, err)
		}
		branchStands := func() bool {
			return exec.Command("git", "-C", h.PrimeWorktree(), "rev-parse", "--verify", "--quiet", "refs/heads/"+branch).Run() == nil
		}
		if branchStands() {
			gitkit.MustRun(t, h.PrimeWorktree(), "git", "branch", "-D", branch)
		}
		if branchStands() {
			t.Fatalf("%q still present after the remedy; want it gone", branch)
		}
	})

	// The main run of slug: a fresh stamp, so the reconcile is a no-op until the arm step removes it.
	stampPath := writeFreshReconcileStamp(t, h)
	seam := &madeRecorder{}
	t.Cleanup(fabricengine.InstallWorktreeSeam(seam))
	seedBoardTask(t, h, slug, shedrun.RecipeTapestry)
	// The run settings name a darn key the tapestry recipe closes, so Seed-Child stands stuck until they are replaced.
	setRunSettings(t, h, slug, map[string]any{"darn": map[string]any{"verify": "x"}})
	commitPrimeBattenRecords(t, h, slug, otherSlug)
	// A row that survived an earlier worktree of the slug, which a create drops and picks no new one over.
	writeTestFile(t, filepath.Join(fabriclayout.ClaudeAccountsDir(h.Location.HubPath), lymdirs.ClaudeAccountsFileName),
		`{"rows":{"`+slug+`":{"value":"A","letter":"A","account":"1","pinned":true}}}`)

	c := &battenCLI{location: h.Location}
	if err := c.wire(h.Location, slug); err != nil {
		t.Fatalf("wire(%s): %v", slug, err)
	}
	recorder := &accountResolutionRecorder{}
	recorder.wrap(c)
	holds := &countingHold{}
	pair := h.PairCodeWorktree(slug)

	step("ResumedCreateMakesThePairAndPicksNoAccount", func(t *testing.T) {
		if err := c.env.CreateWorktree(ctx, holds.hold); err != nil {
			t.Fatalf("CreateWorktree after the remedy: %v", err)
		}
		if !pathExists(h.PairRecordsSibling(slug)) {
			t.Errorf("the pair's other side is missing after the resumed create: %s", h.PairRecordsSibling(slug))
		}
		// The hold reached Add and was released; a slug outside a beam takes none for a held member's removal.
		if holds.takes != 1 || holds.releases != 1 {
			t.Errorf("prime lock takes/releases after the create = %d/%d; want 1/1", holds.takes, holds.releases)
		}
		if want := []accountResolution{{slug, false}}; !reflect.DeepEqual(recorder.resolutions, want) {
			t.Errorf("resolutions after a create = %v; want %v", recorder.resolutions, want)
		}
		if row, held := accountRowOf(t, h, slug); held {
			t.Errorf("row of %s over a surviving row = %v; want it dropped, since a creation picks nothing", slug, row)
		}
		// The create row spawns the new pair's push once, and a row re-entered on the complete pair spawns none.
		if got := pairPushCounts.count(pair); got != 1 {
			t.Errorf("pair pushes spawned for %s = %d; want 1", pair, got)
		}
		if status := gitkit.GitStatusPorcelain(t, h.PairRecordsSibling(slug)); status != "" {
			t.Errorf("new pair's records worktree is dirty after the create row:\n%s", status)
		}
	})

	step("RowReenteredOverTheCompletePairKeepsTheRowAndReconcilesThePair", func(t *testing.T) {
		recorder.resolutions = nil
		if err := c.env.CreateWorktree(ctx, holds.hold); err != nil {
			t.Fatalf("CreateWorktree re-entered on the complete pair: %v", err)
		}
		if holds.takes != 1 {
			t.Errorf("prime lock takes after the re-entry over the complete pair = %d; want no further take", holds.takes)
		}
		if want := []accountResolution{{slug, true}}; !reflect.DeepEqual(recorder.resolutions, want) {
			t.Errorf("resolutions after a row re-entered over the complete pair = %v; want %v", recorder.resolutions, want)
		}
		if got := pairPushCounts.count(pair); got != 1 {
			t.Errorf("pair pushes spawned for %s after the re-entry = %d; want 1", pair, got)
		}
		if got := seam.madeCount(pair); got < 2 {
			t.Errorf("worktree-made notifications for the new pair = %d; want the create row's and the pair reconcile's", got)
		}
	})

	step("RefusedAccountResolutionFailsTheCreate", func(t *testing.T) {
		recorder.refusal = errors.New("planted refusal")
		t.Cleanup(func() { recorder.refusal = nil })
		if err := c.env.CreateWorktree(ctx, holds.hold); !errors.Is(err, recorder.refusal) {
			t.Errorf("CreateWorktree(%s) with a refused resolution = %v; want the refusal", slug, err)
		}
	})

	step("ArmFromThePairReconcilesTheHubAheadOfItsRefusal", func(t *testing.T) {
		const armedSlug = "batten-arm-from-pair"
		if err := os.Remove(stampPath); err != nil {
			t.Fatalf("remove stamp: %v", err)
		}
		_, err := (&battenCLI{}).arm(pair, "run", []string{armedSlug})
		if err == nil {
			t.Fatal("arm for run from a pair error = nil; want the non-prime refusal")
		}
		if _, statErr := os.Stat(stampPath); statErr != nil {
			t.Errorf("stamp after arm for run: %v; want the reconcile to have run ahead of armAt's refusal", statErr)
		}
		for name, location := range map[string]*lymcwd.Location{"prime": h.Location, "pair": resolvePair(t, h, slug)} {
			if _, found, err := shedrun.ReadSeed(location, armedSlug); err != nil || found {
				t.Errorf("%s holds a seed for %q (found %v, err %v); want none before the refusal", name, armedSlug, found, err)
			}
		}
	})

	step("SeedChildStandsStuckOnARunSettingTheLocalLayerCloses", func(t *testing.T) {
		seedEntryStatus(t, c, battenrecipe.NameWorktreeCreate, shedengine.StateRunning, nil)
		shed, err := battenrecipe.New(c.env, c.shedPaths)
		if err != nil {
			t.Fatalf("battenrecipe.New: %v", err)
		}
		created, err := shed.Step(ctx)
		if err != nil || created.Producer != battenrecipe.NameWorktreeCreate || created.Outcome != shedengine.Done {
			t.Fatalf("Step (Worktree-Create) = producer %q outcome %q reason %q, %v; want %q Done over the complete pair",
				created.Producer, created.Outcome, created.Reason, err, battenrecipe.NameWorktreeCreate)
		}
		result, err := shed.Step(ctx)
		if err != nil {
			t.Fatalf("Step (Seed-Child): %v", err)
		}
		if result.Outcome != shedengine.Stuck {
			t.Fatalf("Seed-Child outcome = %q; want stuck", result.Outcome)
		}
		for _, want := range []string{"darn", "verify", "lym board upsert", "lym batten run " + slug} {
			if !strings.Contains(result.Reason, want) {
				t.Errorf("stuck reason %q lacks %q", result.Reason, want)
			}
		}
		childLocation, err := taskWorktreeLocation(h.Location, slug)
		if err != nil {
			t.Fatalf("resolve child location: %v", err)
		}
		if pathExists(configengine.LocalFile(childLocation.AnchorPath(), "darn")) {
			t.Error("a darn local file was written despite the refusal")
		}
		if _, found, err := shedrun.ReadSeed(childLocation, shedrun.SelfRunID); err != nil || found {
			t.Errorf("child seed found = %v, err %v; want none written", found, err)
		}
	})

	// Seed-Child drives the InnerRun seams unstubbed here: the real status read of the fresh pair is asserted below.
	step("SeedChildSeedsTheChildFromItsOwnEntryOverPrimesBattenRecords", func(t *testing.T) {
		// The entry's run settings are replaced as a whole, so the closed darn key is gone.
		setRunSettings(t, h, slug, map[string]any{"loom": map[string]any{"review": map[string]any{"max_bounces": 2}}})
		seedEntryStatus(t, c, battenrecipe.NameSeedChild, shedengine.StateRunning, []shedengine.HistoryEntry{{
			Producer: battenrecipe.NameWorktreeCreate,
			Outcome:  shedengine.Done,
			At:       "2026-01-01T00:00:00Z",
		}})
		shed, err := battenrecipe.New(c.env, c.shedPaths)
		if err != nil {
			t.Fatalf("battenrecipe.New: %v", err)
		}
		seeded, err := shed.Step(ctx)
		if err != nil || seeded.Producer != battenrecipe.NameSeedChild || seeded.Outcome != shedengine.Done {
			t.Fatalf("Step (Seed-Child) = producer %q outcome %q reason %q, %v; want %q Done",
				seeded.Producer, seeded.Outcome, seeded.Reason, err, battenrecipe.NameSeedChild)
		}

		childLocation, err := taskWorktreeLocation(h.Location, slug)
		if err != nil {
			t.Fatalf("resolve child location: %v", err)
		}
		origin, originFound, err := fabricengine.ReadOrigin(childLocation)
		if err != nil {
			t.Fatalf("read child origin: %v", err)
		}
		if !originFound || origin.ParentBranch == "" {
			t.Fatalf("child pair has no recorded parent branch; Worktree-Create is expected to record one")
		}
		if origin.ParentWorktree != h.Location.WorktreeName {
			t.Errorf("child origin ParentWorktree = %q; want the prime %q", origin.ParentWorktree, h.Location.WorktreeName)
		}

		seed, seedFound, err := shedrun.ReadSeed(childLocation, shedrun.SelfRunID)
		if err != nil {
			t.Fatalf("read child seed: %v", err)
		}
		if !seedFound {
			t.Fatalf("Seed-Child wrote no child seed")
		}
		if seed.Recipe != shedrun.RecipeTapestry {
			t.Errorf("child seed recipe = %q; want the task's own %q", seed.Recipe, shedrun.RecipeTapestry)
		}
		if got := seed.Params["parent"]; got != origin.ParentBranch {
			t.Errorf("child seed params[parent] = %q; want the recorded parent branch %q", got, origin.ParentBranch)
		}
		// Batten's own run directory keeps the recipe the child was seeded with, which a done run needs once the pair is gone.
		if got, err := shedrun.ReadChildRecipe(h.Location, slug); err != nil || got != seed.Recipe {
			t.Errorf("batten's child-recipe record = %q, %v; want the child seed's recipe %q and nil", got, err, seed.Recipe)
		}
		// This seed is byte-for-byte what loom's own bootstrap writes on its first "lym loom start" in that worktree.
		// Writing it must be a no-op, never a refusal.
		bootstrapSeed := shedrun.Seed{
			Recipe: seed.Recipe,
			Driver: seed.Driver,
			Params: map[string]string{"parent": origin.ParentBranch},
		}
		if err := shedrun.WriteSeed(childLocation, shedrun.SelfRunID, bootstrapSeed); err != nil {
			t.Errorf("the child's own bootstrap seed was refused against Seed-Child's seed: %v", err)
		}
		if pathExists(shedrun.RunDir(childLocation, otherSlug)) {
			t.Errorf("child carries prime's run directory for %q", otherSlug)
		}

		// The seed is committed on the child's records pair, not merely written:
		// an uncommitted seed is as lost to a fresh clone as one never written.
		seedData, err := os.ReadFile(shedrun.SeedFile(childLocation, shedrun.SelfRunID))
		if err != nil {
			t.Fatalf("read the child seed file: %v", err)
		}
		seedRel := filepath.ToSlash(shedrun.SeedRel(childLocation, shedrun.SelfRunID))
		if committed := gitShow(t, h.PairRecordsSibling(slug), "HEAD:"+seedRel); !bytes.Equal(committed, seedData) {
			t.Errorf("committed seed at HEAD:%s = %q; want it to match the working-tree seed %q", seedRel, committed, seedData)
		}

		// The real status read of the fresh pair reports its status absent with a nil error.
		// That result tells the run-shed producer to spawn.
		statusPath, statusLockPath, err := c.env.InnerRun.ResolveStatus()
		if err != nil {
			t.Fatalf("ResolveStatus on the fresh pair: %v", err)
		}
		if !pathExists(filepath.Dir(statusLockPath)) {
			t.Errorf("ResolveStatus left the child's status-lock directory %s absent; the read that follows it needs one", filepath.Dir(statusLockPath))
		}
		st, found, err := c.env.InnerRun.ReadStatus(statusPath, statusLockPath)
		if err != nil {
			t.Errorf("ReadStatus on the fresh pair = %v; want a nil error reporting the status file absent", err)
		}
		if found {
			t.Errorf("ReadStatus on the fresh pair reported found = true (state %q); want false, whatever prime committed for the slug", st.State)
		}

		// The run setting lands in the pair's untracked local loom layer, which the loom loader resolves,
		// so the per-worktree config files show no change since the fork point.
		local, err := os.ReadFile(configengine.LocalFile(childLocation.AnchorPath(), "loom"))
		if err != nil || !strings.Contains(string(local), "max_bounces: 2") {
			t.Fatalf("pair loom.local.yaml = %q, %v; want review.max_bounces: 2", local, err)
		}
		loomConfig, err := loomengine.LoadConfig(fabricengine.ConfigDirs(childLocation), "loom")
		if err != nil {
			t.Fatalf("load the pair's loom config: %v", err)
		}
		if loomConfig.Review.MaxBounces != 2 {
			t.Errorf("resolved review.max_bounces = %d; want 2", loomConfig.Review.MaxBounces)
		}
		pairFabric, err := fabricengine.Open(childLocation)
		if err != nil {
			t.Fatalf("open the pair: %v", err)
		}
		taskBranch, err := pairFabric.CurrentBranch()
		if err != nil {
			t.Fatalf("task branch: %v", err)
		}
		var rels []string
		for _, module := range configreg.Modules() {
			if !module.HubWide {
				rels = append(rels, configengine.ConfigFileRel(module.Name))
			}
		}
		changes, err := fabricengine.ReadConfigChanges(childLocation, taskBranch, origin.ParentBranch, rels)
		if err != nil {
			t.Fatalf("read config changes: %v", err)
		}
		if len(changes.Files) != 0 {
			t.Errorf("per-worktree config changes = %v; want none, the local layer is untracked", changes.Files)
		}
	})

	step("RowsAfterSeedChildRunLandAndTearTheTaskDown", func(t *testing.T) {
		// battenrecipe.New takes the Env by value, so the shed is built after the child is stubbed.
		writeBoardBattenCommands(t, h, nil)
		stubInnerRun(t, c, childDone)
		shed, err := battenrecipe.New(c.env, c.shedPaths)
		if err != nil {
			t.Fatalf("battenrecipe.New: %v", err)
		}

		for _, row := range []string{battenrecipe.NameOpenWindow, battenrecipe.NameSeedIDE} {
			result, err := shed.Step(ctx)
			if err != nil || result.Producer != row || result.Outcome != shedengine.Done {
				t.Fatalf("Step (%s) = producer %q outcome %q, %v; want %q Done", row, result.Producer, result.Outcome, err, row)
			}
		}

		// batten.open_ide is off by default, so the Open-IDE entry gate skips that row and the same step runs Run-Shed.
		runShedStep, err := shed.Step(ctx)
		if err != nil || runShedStep.Producer != battenrecipe.NameRunShed {
			t.Fatalf("Step (Open-IDE gated off) = producer %q, %v; want %q", runShedStep.Producer, err, battenrecipe.NameRunShed)
		}
		if skipped := slices.IndexFunc(runShedStep.History, func(entry shedengine.HistoryEntry) bool {
			return entry.Producer == battenrecipe.NameOpenIDE && entry.Outcome == shedengine.OutcomeSkipped
		}); skipped < 0 {
			t.Errorf("history after the gated-off Open-IDE = %+v; want a skipped %s entry", runShedStep.History, battenrecipe.NameOpenIDE)
		}
		if !pathExists(pair) {
			t.Fatalf("pair does not exist after Run-Shed: %s", pair)
		}

		// The entry stands at a run status, as a run holds it.
		// Only the teardown request's landed flag can turn it done:
		// the stubbed child status holds no Finalize Done, and batten's own run is still running.
		board := openHubBoard(t, h)
		runStatus := boardengine.RunStatus("running", "Run-Shed")
		if err := board.SetStatus(slug, &runStatus); err != nil {
			t.Fatalf("hold the board entry at a run status: %v", err)
		}

		// batten.close_window is on by default, so Close-Window runs between Run-Shed and Land.
		closeStep, err := shed.Step(ctx)
		if err != nil || closeStep.Producer != battenrecipe.NameCloseWindow || closeStep.Outcome != shedengine.Done {
			t.Fatalf("Step (%s) = producer %q outcome %q, %v; want %q Done",
				battenrecipe.NameCloseWindow, closeStep.Producer, closeStep.Outcome, err, battenrecipe.NameCloseWindow)
		}

		// Land runs over a prime at its remote head with an empty landing deploy command, and leaves the pair for the teardown.
		landStep, err := shed.Step(ctx)
		if err != nil {
			t.Fatalf("Step (Land): %v", err)
		}
		if landStep.Producer != battenrecipe.NameLand || landStep.Outcome != shedengine.Done {
			t.Fatalf("Land step = producer %q outcome %q reason %q; want %q Done", landStep.Producer, landStep.Outcome, landStep.Reason, battenrecipe.NameLand)
		}
		if !pathExists(pair) {
			t.Fatalf("pair does not exist after Land: %s", pair)
		}

		if _, err := shed.Step(ctx); err != nil {
			t.Fatalf("Step (Worktree-Teardown): %v", err)
		}
		if pathExists(pair) {
			t.Errorf("pair still exists after Worktree-Teardown: %s", pair)
		}
		if task, found, err := board.GetTask(slug); err != nil || !found || task.Status == nil || *task.Status != "done" {
			t.Errorf("board entry after Worktree-Teardown = (%+v, %v, %v); want status done", task, found, err)
		}

		// Teardown's own top.Remove call passes remote: true.
		// A batten-driven teardown is the task's final removal, and nothing will ever re-adopt its records branch.
		// The remote copy must therefore not linger.
		recordsBranch := fabriclayout.RecordsBranchName(branch)
		if remoteBranchExists(h.RecordsBare, recordsBranch) {
			t.Errorf("records branch %q still present on the remote after teardown; want it deleted alongside the local copy", recordsBranch)
		}
	})

	// It runs last: it overwrites the board.
	step("AdmitTaskStartReservesTheFirstSessionsKindAndModel", func(t *testing.T) {
		// The prime's own local file, which no task worktree reads.
		writeTestFile(t, configengine.LocalFile(h.Location.AnchorPath(), "darn"), "writer: haiku\n")
		stateDir, err := standalonestate.UserStateDir()
		if err != nil {
			t.Fatalf("UserStateDir() error: %v", err)
		}
		ledgerPath := filepath.Join(stateDir, lymdirs.ClaudeRegistryDirName, lymdirs.ClaudeLedgerFileName)

		tests := []struct {
			slug   string
			fields string
			kind   string
			model  string
		}{
			{"acct-darn", `"recipe":"darn"`, "Darn-Write", "opus"},
			{"acct-settings", `"recipe":"darn","run_settings":{"darn":{"writer":"sonnet"}}`, "Darn-Write", "sonnet"},
			{"acct-alias", `"recipe":"darn","run_settings":{"models":{"opus":{"engine":"claude","model":"fable"}}}`, "Darn-Write", "fable"},
			{"acct-no-writer", `"recipe":"darn","run_settings":{"darn":{"writer":""}}`, "", ""},
			{"acct-codex", `"recipe":"darn","run_settings":{"darn":{"writer":"sol"}}`, "", ""},
			{"acct-llm-driver", `"recipe":"darn","run_settings":{"shed":{"driver_kind":"llm"}}`, "", ""},
			{"acct-unreadable", `"recipe":"darn","run_settings":{"nonesuch":{"key":1}}`, "", ""},
			{"acct-no-record", `"recipe":"tapestry","discussed":true`, "Discussion-Write", "opus"},
			{"acct-dependent", `"recipe":"arras","depends_on":["acct-darn"]`, "", ""},
		}
		entries := make([]string, len(tests))
		for i, tt := range tests {
			entries[i] = fmt.Sprintf(`{"id":%d,"slug":%q,"title":"T","kind":"task","labels":["bug"],%s}`, i, tt.slug, tt.fields)
		}
		writeHubBoard(t, h, `{"version":1,"entries":[`+strings.Join(entries, ",")+`]}`)

		// The subtests are not parallel, since they share one machine's session ledger.
		for _, tt := range tests {
			t.Run(tt.slug, func(t *testing.T) {
				// An account with no measured rate holds only a few reservations, so each start gets an empty ledger.
				if err := os.Remove(ledgerPath); err != nil && !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("remove the session ledger: %v", err)
				}
				admission, err := AdmitTaskStart(h.Location, tt.slug)
				if err != nil {
					t.Fatalf("AdmitTaskStart(%s) error: %v", tt.slug, err)
				}
				if !admission.Admitted {
					t.Fatalf("AdmitTaskStart(%s) = %+v; want admitted", tt.slug, admission)
				}
				data, err := os.ReadFile(ledgerPath)
				if err != nil {
					t.Fatalf("read the session ledger: %v", err)
				}
				type reservation struct {
					Kind     string `json:"kind"`
					Model    string `json:"model"`
					Worktree string `json:"worktree"`
				}
				var ledger struct {
					Reservations map[string]reservation `json:"reservations"`
				}
				if err := json.Unmarshal(data, &ledger); err != nil {
					t.Fatalf("decode the session ledger: %v", err)
				}
				var held []reservation
				for _, r := range ledger.Reservations {
					held = append(held, r)
				}
				if want := []reservation{{tt.kind, tt.model, tt.slug}}; !reflect.DeepEqual(held, want) {
					t.Errorf("ledger reservations after %s = %+v; want %+v", tt.slug, held, want)
				}
			})
		}
	})
}

// writeFreshReconcileStamp writes the hub's build stamp for the running build and returns its path,
// so a batten verb's hub reconcile finds nothing to do.
func writeFreshReconcileStamp(t *testing.T, h *hubforge.Hub) string {
	t.Helper()
	stampPath := hubreconcile.Geometry{BoardDir: h.BoardDir()}.StampPath()
	stamp, err := json.Marshal(map[string]string{"build_key": hubreconcile.BuildKey(buildvcs.Running(), configreg.Fingerprint())})
	if err != nil {
		t.Fatalf("marshal stamp: %v", err)
	}
	writeTestFile(t, stampPath, string(stamp))
	return stampPath
}

// accountResolution is one call of a create row's account resolution.
type accountResolution struct {
	slug    string
	keepRow bool
}

// accountResolutionRecorder records the account resolutions a wired battenCLI makes and passes each on to the real one.
// A set refusal replaces the real resolution with that error.
type accountResolutionRecorder struct {
	resolutions []accountResolution
	refusal     error
}

// wrap replaces c's account resolution with the recording one.
func (r *accountResolutionRecorder) wrap(c *battenCLI) {
	resolve := c.resolveAccount
	c.resolveAccount = func(prime *lymcwd.Location, slug string, keepRow bool) error {
		r.resolutions = append(r.resolutions, accountResolution{slug, keepRow})
		if r.refusal != nil {
			return r.refusal
		}
		return resolve(prime, slug, keepRow)
	}
}

// accountRowOf reads the row the hub's account file holds for worktree, and whether it holds one.
// An absent account file holds no row.
func accountRowOf(t *testing.T, h *hubforge.Hub, worktree string) (map[string]any, bool) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(fabriclayout.ClaudeAccountsDir(h.Location.HubPath), lymdirs.ClaudeAccountsFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, false
	}
	if err != nil {
		t.Fatalf("read the account file: %v", err)
	}
	var file struct {
		Rows map[string]map[string]any `json:"rows"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("decode the account file: %v", err)
	}
	row, held := file.Rows[worktree]
	return row, held
}

// madeRecorder is a worktree seam that records the roots of the worktrees it was told were made.
type madeRecorder struct {
	mu    sync.Mutex
	roots []string
}

// Made records event's root.
func (r *madeRecorder) Made(event fabriclayout.WorktreeEvent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.roots = append(r.roots, event.Root)
	return nil
}

// TookIn records nothing.
func (r *madeRecorder) TookIn(fabriclayout.WorktreeEvent) error { return nil }

// madeCount returns how many times the seam was told the worktree at root was made.
func (r *madeRecorder) madeCount(root string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	for _, got := range r.roots {
		if filepath.Clean(got) == filepath.Clean(root) {
			count++
		}
	}
	return count
}

// commitPrimeBattenRecords commits, on prime's pair, a batten seed and status for slug and a seed for otherSlug.
// That is the state a finished or running prime-side batten run leaves.
func commitPrimeBattenRecords(t *testing.T, h *hubforge.Hub, slug, otherSlug string) {
	t.Helper()
	seed := shedrun.Seed{Recipe: shedrun.RecipeBatten, Driver: shedrun.DriverGo}
	for _, id := range []string{slug, otherSlug} {
		if err := shedrun.WriteSeed(h.Location, id, seed); err != nil {
			t.Fatalf("write prime batten seed %q: %v", id, err)
		}
	}
	statusRel := shedrun.StatusRel(h.Location, slug)
	body, err := json.Marshal(shedengine.Status{
		CurrentProducer: battenrecipe.NameRunShed,
		State:           shedengine.StateRunning,
		History:         []shedengine.HistoryEntry{},
	})
	if err != nil {
		t.Fatalf("marshal prime status: %v", err)
	}
	statusPath := filepath.Join(h.Location.AnchorPath(), statusRel)
	if err := os.MkdirAll(filepath.Dir(statusPath), 0o755); err != nil {
		t.Fatalf("mkdir prime status dir: %v", err)
	}
	if err := os.WriteFile(statusPath, body, 0o644); err != nil {
		t.Fatalf("write prime status: %v", err)
	}
	rels := []string{
		shedrun.SeedRel(h.Location, slug),
		shedrun.SeedRel(h.Location, otherSlug),
		statusRel,
	}
	_, committed, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), h.Location,
		rels, "test: prime batten records", fabricengine.EnvSyncOptions())
	if err != nil {
		t.Fatalf("commit prime batten records: %v", err)
	}
	if !committed {
		t.Fatalf("the prime batten records were not committed")
	}
}

// setRunSettings sets the run settings of h's board entry slug, written past `lym board upsert`'s own checks.
func setRunSettings(t *testing.T, h *hubforge.Hub, slug string, settings map[string]any) {
	t.Helper()
	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
	if err != nil {
		t.Fatalf("load board config: %v", err)
	}
	cfg.Path = h.BoardDir()
	if _, err := boardengine.New(cfg).UpsertTask(map[string]any{"slug": slug, "run_settings": settings}); err != nil {
		t.Fatalf("set run settings of %q: %v", slug, err)
	}
}
