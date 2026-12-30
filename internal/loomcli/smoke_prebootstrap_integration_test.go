// smoke_prebootstrap_integration_test.go drives loom's verbs over one real hub pair whose reed config is bad,
// so none reaches a tmux server. It covers the states before a run bootstraps, the first start's stored-record check,
// the Record-Seed Stuck recoveries, reed Up refusals, and a bootstrap's untracked origin record and first stencil pins.
// It also covers which untracked files set-aside moves around a run's start, and which files undo puts back.

package loomcli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/contracts/stencils"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/preflight"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// executeLoom runs the loom command tree in process with worktree as its working directory.
// It returns the combined output and the exit code.
func executeLoom(t *testing.T, worktree string, args ...string) (string, int) {
	t.Helper()
	var out bytes.Buffer
	code := clihelp.ExecuteIn(Command(), worktree, &out, args)
	return out.String(), code
}

// lastLine returns the last line of out, which is the envelope a verb ends on.
// A warning may precede it.
func lastLine(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	return lines[len(lines)-1]
}

// requireSetAsideMovesOnlyLaterFiles runs the set-aside verb in worktree around two starts of its run.
// The run has no record of a start yet, and start runs a start verb that gets past the bootstrap.
// The verb moves the files that came after the first start, whatever their names, and leaves the earlier ones.
func requireSetAsideMovesOnlyLaterFiles(t *testing.T, worktree string, start func(*testing.T)) {
	t.Helper()
	write := func(rel string) {
		t.Helper()
		file := filepath.Join(worktree, rel)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(rel), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	setAside := func(ids ...string) envelope.Envelope {
		t.Helper()
		out, code := executeLoom(t, worktree, append([]string{"set-aside"}, ids...)...)
		if code != 0 {
			t.Fatalf("lym loom set-aside %q exit = %d; want 0; output: %s", ids, code, out)
		}
		return envelope.Decode(t, lastLine(out))
	}
	listed := func(env envelope.Envelope) (ids, paths []string) {
		entries, _ := env.Raw["untracked"].([]any)
		for _, entry := range entries {
			fields := entry.(map[string]any)
			ids = append(ids, fields["id"].(string))
			paths = append(paths, fields["path"].(string))
		}
		return ids, paths
	}

	write("before")
	write("mixed/before")
	env := setAside()
	if _, paths := listed(env); len(paths) != 0 || env.Raw["note"] == nil {
		t.Errorf("set-aside with no recorded start listed %q, note %v; want none offered and a note", paths, env.Raw["note"])
	}
	start(t)
	write(" ")
	write("mixed/after")
	if err := os.Mkdir(filepath.Join(worktree, "odd\x01"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A later start keeps the record of the first.
	start(t)

	ids, paths := listed(setAside())
	if want := []string{" ", "mixed/after", "odd\x01/"}; !reflect.DeepEqual(paths, want) {
		t.Fatalf("set-aside listed %q; want %q", paths, want)
	}
	moved, _ := setAside(ids...).Raw["moved"].([]any)
	if len(moved) != len(ids) {
		t.Fatalf("set-aside of every id moved %v; want each moved", moved)
	}
	blank := filepath.Join(moved[0].(map[string]any)["moved_to"].(string), " ")
	if content, err := os.ReadFile(blank); err != nil || string(content) != " " {
		t.Errorf("moved file %q = %q, %v; want its content kept", blank, content, err)
	}
	for rel, want := range map[string]bool{"before": true, "mixed/before": true, " ": false, "mixed/after": false, "odd\x01": false} {
		if _, err := os.Lstat(filepath.Join(worktree, rel)); (err == nil) != want {
			t.Errorf("%q present = %v; want %v", rel, err == nil, want)
		}
	}
	for _, rel := range []string{"before", "mixed"} {
		if err := os.RemoveAll(filepath.Join(worktree, rel)); err != nil {
			t.Fatal(err)
		}
	}
}

// requireUndoPutsBackOnlyTrackedFiles runs the undo verb in worktree over a changed tracked file and a new one.
// The refused call names both, so it must leave the tracked file's change too.
func requireUndoPutsBackOnlyTrackedFiles(t *testing.T, worktree string) {
	t.Helper()
	tracked, err := gitrepo.New(worktree).Files(gitrepo.FileQuery{Tracked: true})
	if err != nil || len(tracked) == 0 {
		t.Fatalf("tracked files of %s = %q, %v; want at least one", worktree, tracked, err)
	}
	rel := tracked[0]
	file, added := filepath.Join(worktree, filepath.FromSlash(rel)), filepath.Join(worktree, "added")
	committed, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{file, added} {
		if err := os.WriteFile(path, []byte("uncommitted"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	requireContent := func(path, want string) {
		t.Helper()
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", path, got, err, want)
		}
	}

	out, code := executeLoom(t, worktree, "undo", rel, "added")
	if env := envelope.Decode(t, lastLine(out)); code != 1 || !strings.Contains(env.Error, `"added"`) || !strings.Contains(env.Error, "way forward: ") {
		t.Errorf("lym loom undo of a new file = %d, %s; want 1 and a refusal naming it with a way forward", code, out)
	}
	requireContent(file, "uncommitted")

	out, code = executeLoom(t, worktree, "undo", rel)
	if env := envelope.Decode(t, lastLine(out)); code != 0 || !reflect.DeepEqual(env.Raw["restored"], []any{rel}) {
		t.Errorf("lym loom undo %s = %d, %s; want 0 and the file restored", rel, code, out)
	}
	requireContent(file, string(committed))
	requireContent(added, "uncommitted")
	if err := os.Remove(added); err != nil {
		t.Fatal(err)
	}
}

func TestLoomVerbsOverABadReedPair(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	exe := lymbin.Build(t)
	loc, worktree := newBadReedUpFixture(t, deleteBoardLensesDefault)
	recordsDir := fabricengine.RecordsWorktree(loc)
	slug := badReedUpSlug
	statusFile := shedrun.StatusFile(loc, shedrun.SelfRunID)
	boardPath := filepath.Join(fabriclayout.BoardDir(loc.HubPath), "board.json")
	refusal := loomrecipe.NoStoredRecordRefusal(slug)

	reseed := func(t *testing.T, recipe string) string {
		t.Helper()
		if err := os.Remove(shedrun.SeedFile(loc, shedrun.SelfRunID)); err != nil && !os.IsNotExist(err) {
			t.Fatalf("remove the pair's seed: %v", err)
		}
		return seedGoRun(t, loc, recipe)
	}
	dropStatus := func(t *testing.T) {
		t.Helper()
		if err := os.Remove(statusFile); err != nil && !os.IsNotExist(err) {
			t.Fatalf("remove the pair's status file: %v", err)
		}
	}
	requireNothingSpawned := func(t *testing.T) {
		t.Helper()
		if pids := findWatchdogPIDs(loc.HubPath); len(pids) != 0 {
			t.Errorf("watchdog pids after a refusal at reed Up = %v; want none", pids)
		}
		if pids := findDriverPIDs(worktree); len(pids) != 0 {
			t.Errorf("driver pids after a refusal at reed Up = %v; want none", pids)
		}
	}
	requireAtDiscussionWrite := func(t *testing.T) {
		t.Helper()
		if got := readRunStatus(t, loc).CurrentProducer; got != loomshed.NameDiscussionWrite {
			t.Errorf("current row = %q; want %q", got, loomshed.NameDiscussionWrite)
		}
	}
	// A start that passes its bootstrap refuses at reed Up, after the hub's config is reconciled and the status file seeded.
	requireStartRefusedAtReedUp := func(t *testing.T) {
		t.Helper()
		// A missing stamp is stale, so start must reconcile the hub and write it again.
		if err := os.Remove(hubStampPath(loc)); err != nil && !os.IsNotExist(err) {
			t.Fatalf("remove the hub build stamp: %v", err)
		}
		out, code := executeLoom(t, worktree, "start")
		if code != 1 {
			t.Fatalf("lym loom start exit = %d; want 1 at reed Up; output: %s", code, out)
		}
		if !strings.Contains(out, `"ok":false`) || !strings.Contains(out, "not-a-mouse-value") {
			t.Errorf("start did not refuse naming the reed config's invalid mouse value; output: %s", out)
		}
		if strings.Contains(out, refusal) {
			t.Errorf("lym loom start refused for a missing stored record; want the check passed; output: %s", out)
		}
		requireNothingSpawned(t)
		if _, err := os.Stat(hubStampPath(loc)); err != nil {
			t.Errorf("hub build stamp after a start refused at reed Up: %v; want it written before reed came up", err)
		}
		if _, err := os.Stat(statusFile); err != nil {
			t.Errorf("status file after a start past the check: %v; want it seeded", err)
		}
	}

	// The subtests are not parallel: they share one pair, and each builds on the state the one before left.
	t.Run("the bare group reconciles nothing", func(t *testing.T) {
		if out, code := executeLoom(t, worktree); code != 0 {
			t.Fatalf("bare loom exit = %d; want 0; output: %s", code, out)
		}
		if _, err := os.Stat(boardLensesDefault(loc)); !os.IsNotExist(err) {
			t.Fatalf("bare loom reseeded the board's lenses.yaml (stat err %v); want it left deleted", err)
		}
		if _, err := os.Stat(hubStampPath(loc)); err == nil {
			t.Fatalf("bare loom wrote the build stamp; it loads no config and reconciles nothing")
		}
	})

	// This is the one real subprocess: only a process's own output shows the reconcile warning ahead of the refusal.
	t.Run("resume warns about a failed reconcile and refuses on a broken loom.yaml", func(t *testing.T) {
		gitkit.CommitFile(t, recordsDir, configengine.ConfigFileRel("loom"), "a: [unclosed\n", "fixture: broken loom.yaml")
		out, exit, err := runLoomCLIWithEnvNoFatal(exe, worktree, skipWalkPush, 60*time.Second, "loom", "resume")
		if err != nil {
			t.Fatalf("loom resume on a broken loom.yaml: %v; output: %s", err, out)
		}
		if exit != 1 {
			t.Errorf("loom resume on a broken loom.yaml exit = %d; want 1; output: %s", exit, out)
		}
		// The Warn precedes the loom config load's refusal of the same broken file.
		// That order shows a failed reconcile does not stop the verb.
		warnAt := strings.Index(out, "run a start verb to retry it")
		loadAt := strings.LastIndex(out, configengine.ConfigFile(worktree, "loom"))
		if warnAt < 0 || loadAt < warnAt {
			t.Errorf("loom resume output has the reconcile Warn at %d and the loom config load's refusal of loom.yaml at %d; want the Warn first, then the refusal; output: %s", warnAt, loadAt, out)
		}
		if _, err := os.Stat(hubStampPath(loc)); err == nil {
			t.Fatalf("loom resume wrote the build stamp after a failed reconcile")
		}
	})

	t.Run("resume after the fix reconciles the hub config, then refuses at reed Up", func(t *testing.T) {
		loom, _ := configreg.Lookup("loom")
		gitkit.CommitFile(t, recordsDir, configengine.ConfigFileRel("loom"), loom.Template(), "fixture: fixed loom.yaml")

		out, code := executeLoom(t, worktree, "resume")

		if code != 1 {
			t.Errorf("loom resume exit = %d; want 1 at reed Up; output: %s", code, out)
		}
		if _, err := os.Stat(boardLensesDefault(loc)); err != nil {
			t.Errorf("board lenses.yaml after loom resume: %v; want the reconcile to have reseeded it", err)
		}
		if clean, reason, err := fabricengine.Clean(loc); err != nil || !clean {
			t.Errorf("records worktree after loom resume: clean %v, reason %q, err %v; want the reconcile committed", clean, reason, err)
		}
		if _, err := os.Stat(hubStampPath(loc)); err != nil {
			t.Fatalf("hub build stamp after loom resume: %v; want it written", err)
		}
		requireNothingSpawned(t)
	})

	t.Run("step on a never-seeded pair refuses and writes nothing", func(t *testing.T) {
		beforeCount := gitkit.RevListCount(t, recordsDir, "HEAD")

		out, code := executeLoom(t, worktree, "step")

		if code != 1 {
			t.Fatalf("loom step on a never-seeded pair = %d; want 1; output: %s", code, out)
		}
		envelope.RequireErr(t, lastLine(out), "loom start")
		if _, err := os.Stat(loomengine.LoomDriverLog(loc)); !os.IsNotExist(err) {
			t.Errorf("driver log exists after a never-seeded refusal (stat err=%v); want none written", err)
		}
		if clean, reason, err := fabricengine.Clean(loc); err != nil || !clean {
			t.Errorf("fabricengine.Clean() = (%v, %q, %v); want the records worktree left clean after the refusal", clean, reason, err)
		}
		if afterCount := gitkit.RevListCount(t, recordsDir, "HEAD"); afterCount != beforeCount {
			t.Errorf("records commit count changed from %d to %d; want unchanged on a pre-flight refusal", beforeCount, afterCount)
		}
	})

	// The full bootstrap is not run here: a running driver rewrites the status file without committing it,
	// which would dirty the records worktree for a reason unrelated to the ordering this step pins.
	t.Run("seed commit leaves the records worktree clean and touches only the status file", func(t *testing.T) {
		beforeCount := gitkit.RevListCount(t, recordsDir, "HEAD")

		seedAndCommitStatus(t, loc, slug)

		if clean, reason, err := fabricengine.Clean(loc); err != nil || !clean {
			t.Errorf("fabricengine.Clean() = (%v, %q, %v); want clean immediately after the seed commit", clean, reason, err)
		}
		if afterCount := gitkit.RevListCount(t, recordsDir, "HEAD"); afterCount != beforeCount+1 {
			t.Errorf("records commit count = %d; want exactly %d (the single seed commit)", afterCount, beforeCount+1)
		}
		wantFiles := []string{smokeStatusRel(loc)}
		if changed := recordsHeadChangedFiles(t, recordsDir); !slices.Equal(changed, wantFiles) {
			t.Errorf("records HEAD changed files = %v; want exactly %v", changed, wantFiles)
		}

		report, _, err := preflight.Check(worktree)
		if err != nil {
			t.Fatalf("preflight.Check: %v", err)
		}
		if slices.ContainsFunc(report.Failures, func(f preflight.Failure) bool { return f.Check == preflight.CheckWorktreeClean }) {
			t.Errorf("Check report still carries CheckWorktreeClean after the seed commit; the bootstrap must reach past the first precondition row rather than block on it")
		}
	})

	// Keep the seed: without it, both verbs refuse before they check for an absent status file,
	// and the step never reaches the lock parent directory case it guards.
	t.Run("status and pause on a seeded pair with no status file name the remedy", func(t *testing.T) {
		dropStatus(t)
		reseed(t, shedrun.RecipeTapestry)

		for _, verb := range []string{"status", "pause"} {
			out, code := executeLoom(t, worktree, verb)
			if code != 1 {
				t.Fatalf("loom %s on a never-bootstrapped pair exit = %d; want 1; output: %s", verb, code, out)
			}
			env := envelope.Decode(t, lastLine(out))
			if env.OK {
				t.Fatalf("loom %s refusal envelope ok = true; want false: %s", verb, out)
			}
			for _, want := range []string{"no status file", "loom start"} {
				if !strings.Contains(env.Error, want) {
					t.Errorf("loom %s error = %q; want it to contain %q", verb, env.Error, want)
				}
			}
			if strings.Contains(env.Error, ".lock") {
				t.Errorf("loom %s error = %q; want no internal lock path leaked to the operator", verb, env.Error)
			}
		}
	})

	t.Run("a first start of an arras entry with no stored record is refused", func(t *testing.T) {
		parent := reseed(t, shedrun.RecipeArras)

		out, code := executeLoom(t, worktree, "start")

		if code != 1 {
			t.Fatalf("lym loom start exit = %d; want 1; output: %s", code, out)
		}
		// The commands are quoted in the message, so they are matched after the envelope's JSON escaping is decoded.
		message := envelope.RequireErr(t, lastLine(out), refusal).Error
		for _, want := range []string{
			`"lym batten cancel ` + slug + ` --remove"`,
			`"rm '` + shedrun.SeedFile(loc, shedrun.SelfRunID) + `'"`,
			`"lym shed seed self --recipe motif --driver go --param parent=` + parent + `"`,
		} {
			if !strings.Contains(message, want) {
				t.Errorf("lym loom start error lacks %q; error: %s", want, message)
			}
		}
		if _, err := os.Stat(statusFile); !os.IsNotExist(err) {
			t.Errorf("status file after the refused start: stat err %v; want none written", err)
		}
	})

	t.Run("a first start with an unreadable board is refused naming the way forward", func(t *testing.T) {
		original, readErr := os.ReadFile(boardPath)
		t.Cleanup(func() {
			if readErr == nil {
				_ = os.WriteFile(boardPath, original, 0o644)
				return
			}
			_ = os.Remove(boardPath)
		})
		if err := os.WriteFile(boardPath, []byte("{not json"), 0o644); err != nil {
			t.Fatalf("write the unparsable board: %v", err)
		}

		out, code := executeLoom(t, worktree, "start")

		if code != 1 {
			t.Fatalf("lym loom start exit = %d; want 1; output: %s", code, out)
		}
		message := envelope.RequireErr(t, lastLine(out), "loom: read the entry's stored decision record: ").Error
		if want := "; way forward: fix the cause it names, then run the verb again"; !strings.HasSuffix(message, want) {
			t.Errorf("lym loom start error does not end in %q; error: %s", want, message)
		}
		if _, err := os.Stat(statusFile); !os.IsNotExist(err) {
			t.Errorf("status file after the refused start: stat err %v; want none written", err)
		}
	})

	// The undiscussed tapestry entry's pass is a row of the stored-record gate's table in internal/loomcore.
	t.Run("a stored record, then an existing status file, pass the check and refuse at reed Up", func(t *testing.T) {
		upsertBoardEntry(t, loc, slug, loomshed.BoardRecord("The approved goal."))

		requireSetAsideMovesOnlyLaterFiles(t, worktree, requireStartRefusedAtReedUp)
		requireUndoPutsBackOnlyTrackedFiles(t, worktree)
	})

	t.Run("a run Stuck at Record-Seed moves onto Discussion-Write with goto", func(t *testing.T) {
		parent := reseed(t, shedrun.RecipeTapestry)
		dropStatus(t)
		plantStuckAtRecordSeed(t, loc, slug, parent)

		out, code := executeLoom(t, worktree, "goto", "--to", loomshed.NameDiscussionWrite)

		if code != 0 {
			t.Fatalf("lym loom goto --to %s exit = %d; want 0; output: %s", loomshed.NameDiscussionWrite, code, out)
		}
		requireAtDiscussionWrite(t)
	})

	// The arras seed was committed by the start above, so the committed seed changing to tapestry shows the re-seed.
	t.Run("a re-seeded arras run moves onto Discussion-Write and its next start commits the new seed", func(t *testing.T) {
		parent := reseed(t, shedrun.RecipeArras)
		dropStatus(t)
		plantStuckAtRecordSeed(t, loc, slug, parent)
		reseed(t, shedrun.RecipeTapestry)

		out, code := executeLoom(t, worktree, "goto", "--to", loomshed.NameDiscussionWrite)
		if code != 0 {
			t.Fatalf("lym loom goto --to %s exit = %d; want 0; output: %s", loomshed.NameDiscussionWrite, code, out)
		}
		out, code = executeLoom(t, worktree, "start")

		if code != 1 {
			t.Fatalf("lym loom start exit = %d; want 1 at reed Up; output: %s", code, out)
		}
		committed, found, err := fabricengine.CommittedAnchoredFile(loc, shedrun.SeedRel(loc, shedrun.SelfRunID))
		if err != nil || !found {
			t.Fatalf("read the committed seed: found=%v err=%v", found, err)
		}
		var seed shedrun.Seed
		if err := json.Unmarshal(committed, &seed); err != nil {
			t.Fatalf("decode the committed seed %q: %v", committed, err)
		}
		if seed.Recipe != shedrun.RecipeTapestry {
			t.Errorf("committed seed recipe = %q; want %q", seed.Recipe, shedrun.RecipeTapestry)
		}
		requireAtDiscussionWrite(t)
	})

	t.Run("step refuses with the bootstrap kind at reed Up", func(t *testing.T) {
		out, code := executeLoom(t, worktree, "step")

		if code != 1 {
			t.Fatalf("lym loom step exit = %d; want 1; output: %s", code, out)
		}
		if kind := envelope.Decode(t, lastLine(out)).Raw["kind"]; kind != "bootstrap" {
			t.Errorf("envelope kind = %v; want \"bootstrap\"; output: %s", kind, out)
		}
		requireNothingSpawned(t)
	})

	t.Run("step commits an origin record a crash left untracked", func(t *testing.T) {
		recorded, found, err := fabricengine.ReadOrigin(loc)
		if err != nil || !found {
			t.Fatalf("ReadOrigin: found=%v err=%v", found, err)
		}
		originRel := filepath.Join(loc.AnchorRel, fabriclayout.OriginRecordRel())
		gitkit.Git(t, recordsDir, "rm", "-q", "--", originRel)
		gitkit.Git(t, recordsDir, "commit", "-q", "-m", "fixture: pair with no origin record")
		// A bootstrap that died between writing the record and committing it leaves it like this.
		origin := fabriclayout.Origin{ParentBranch: recorded.ParentBranch}
		if err := fabricengine.WriteOrigin(fabricengine.NewMutations(loc.HubPath), loc, slug, origin); err != nil {
			t.Fatalf("WriteOrigin: %v", err)
		}
		if status := recordsPathspecStatus(t, recordsDir, originRel); status == "" {
			t.Fatalf("origin record status before the step = clean; want it uncommitted")
		}

		out, code := executeLoom(t, worktree, "step")

		if code != 1 {
			t.Fatalf("lym loom step exit = %d; want 1 at reed Up; output: %s", code, out)
		}
		if status := recordsPathspecStatus(t, recordsDir, originRel); status != "" {
			t.Errorf("origin record status after the step = %q; want it committed", status)
		}
	})

	t.Run("step pins the stencils on a run's first seed only", func(t *testing.T) {
		reseed(t, shedrun.RecipeTapestry)
		stencilsDir := fabriclayout.StencilsDir(loc.HubPath)
		seedStencilCopies(t, stencilsDir)
		dropStatus(t)
		if err := os.Remove(shedrun.StencilPinsFile(loc, shedrun.SelfRunID)); err != nil && !os.IsNotExist(err) {
			t.Fatalf("remove the run's stencil pins: %v", err)
		}
		requirePins := func(t *testing.T, want map[string]string) {
			t.Helper()
			got, found, err := shedrun.ReadStencilPins(loc, shedrun.SelfRunID)
			if err != nil || !found {
				t.Fatalf("ReadStencilPins() = found %v, err %v; want the first seed's pins", found, err)
			}
			if !reflect.DeepEqual(got.Stencils, want) {
				t.Errorf("stencil pins = %v; want %v", got.Stencils, want)
			}
		}

		if out, code := executeLoom(t, worktree, "step"); code != 1 {
			t.Fatalf("lym loom step exit = %d; want 1 at reed Up; output: %s", code, out)
		}
		firstPins, err := stencilstore.Pins(stencilsDir, stencils.Registry())
		if err != nil {
			t.Fatalf("Pins: %v", err)
		}
		requirePins(t, firstPins)

		editInstalledStencil(t, stencilsDir, stencils.Registry().Names()[0])
		if out, code := executeLoom(t, worktree, "step"); code != 1 {
			t.Fatalf("lym loom step after the edit exit = %d; want 1 at reed Up; output: %s", code, out)
		}
		requirePins(t, firstPins)
	})

	t.Run("step refuses a seed of the wrong parent with the unseeded kind and a way forward", func(t *testing.T) {
		recorded, found, err := fabricengine.ReadOrigin(loc)
		if err != nil || !found {
			t.Fatalf("ReadOrigin: found=%v err=%v", found, err)
		}
		if err := os.Remove(shedrun.SeedFile(loc, shedrun.SelfRunID)); err != nil {
			t.Fatalf("remove the pair's seed: %v", err)
		}
		wrongParent := shedrun.Seed{Recipe: shedrun.RecipeTapestry, Driver: shedrun.DriverGo, Params: map[string]string{"parent": "wrong-branch"}}
		if err := shedrun.WriteSeed(loc, shedrun.SelfRunID, wrongParent); err != nil {
			t.Fatalf("WriteSeed(wrong-parent seed): %v", err)
		}

		out, code := executeLoom(t, worktree, "step")

		if code != 1 {
			t.Fatalf("lym loom step exit = %d; want 1; output: %s", code, out)
		}
		env := envelope.Decode(t, lastLine(out))
		if env.Raw["kind"] != "unseeded" {
			t.Errorf("envelope kind = %v; want \"unseeded\"; output: %s", env.Raw["kind"], out)
		}
		for _, want := range []string{
			"rm '" + shedrun.SeedFile(loc, shedrun.SelfRunID) + "'",
			"lym shed seed self --recipe tapestry --driver go --param parent=" + recorded.ParentBranch,
		} {
			if !strings.Contains(env.Error, want) {
				t.Errorf("step error lacks %q; got: %s", want, env.Error)
			}
		}
		if strings.Contains(env.Error, "keep the existing seed") {
			t.Errorf("step error still offers to keep the existing seed; got: %s", env.Error)
		}
	})
}
