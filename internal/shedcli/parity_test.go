// parity_test.go asserts byte-identical envelopes from the same fixture across the two invocation paths.
// The paths are "lym <module> <verb> [<run-id>]" and "lym shed <verb> [<run-id>]", for every verb/recipe pair.
// It also holds the lightweight-wiring proof, the config reconcile a shed verb runs before its recipe arms,
// and the hub event each "lym shed goto" records.
//
// Every case here is tier 2.
// clihelp.ExecuteIn reaches each module's PersistentPreRunE and therefore lymcwd.Resolve.
// That spawns git through internal/gitexec.
// The Test Tier Purity Invariant bans gitexec.Run outside tier-tagged files.
// Loom's own run additionally calls c.reed.Up() and fabricengine.Open.
// internal/loomcli/parity_test.go is the precedent for the comparison shape but not for the tier.
// Its own header states no test there calls clihelp.ExecuteIn, so it stays tier 1.
//
// Every run-id a case drives through "lym shed" carries its own seed, written via shedrun.WriteSeed:
// shedcli's own pre-run reads a seed before it can resolve which recipe arms the invocation,
// and both module paths (loomcli's own resolveRunID, battencli's own armSeed) apply their own seed-presence check too,
// so a missing seed would refuse before either side ever reaches the fixture behaviour a case means to compare.
//
// The comparison itself is a plain byte-for-byte equality of the two captured stdout buffers, rather than loomcli's own three-way producer-vs-CLI verdict mapping: this suite compares two already- materialized CLI outputs against each other, not a producer's own outcome against a CLI's envelope, so there is no second vocabulary to map onto a shared verdict type -- byte equality is the direct and correct check, and it is what "byte-identical" means to a supervisor parsing the line.
//
// Every fixture below is pinned to an arm that refuses or completes strictly above the substrate:
// no parity case here may reach reed, tmux, an LLM producer, or shed.Run/shed.Step's own producer call. run's arm is a hub with no loom status file, refusing at the very first statement in loom's PreRun;
// step's arm is a hub whose run lock is already held, refusing at the early run-lock probe above seedAndCommitBootstrap and reed Up;
// status and pause are read-only and never reach the substrate on any path, so they are driven against a seeded status file to exercise the success envelope; and batten's run is driven against a slug whose persisted status is StateDone, which refuses inside batten's own PreRun before BuildShed is ever called.
// That bound is what keeps this suite in the integration tier rather than pushing it to tmux, and it is also why it proves what it needs to: the two paths' divergence risk lives entirely in arming and pre-run resolution, which every one of these arms exercises in full.

package shedcli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomcli"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// parityPair is the slug of the one task pair every loom-side step of the scenario drives.
const parityPair = "parity"

// parityFixture is the hub and task pair the scenario's steps share, built once.
type parityFixture struct {
	hub *hubforge.Hub
	// cwd is the task pair's code worktree root, holding a tapestry seed at shedrun.SelfRunID.
	cwd string
	// location is cwd resolved as a worktree.
	location *lymcwd.Location
}

// lymcwdResolveWorktreeForTest resolves cwd, a pair's code worktree root, into a *lymcwd.Location.
// It applies no cwd gate, since cwd is a worktree root and not an acting cwd.
func lymcwdResolveWorktreeForTest(t *testing.T, cwd string) (*lymcwd.Location, error) {
	t.Helper()
	return lymcwd.ResolveWorktree(cwd)
}

// seedRunForTest writes runID's seed under the pair rooted at cwd, naming recipe.
func seedRunForTest(t *testing.T, cwd, runID, recipe string) {
	t.Helper()
	location, err := lymcwdResolveWorktreeForTest(t, cwd)
	if err != nil {
		t.Fatalf("resolve worktree %s: %v", cwd, err)
	}
	if err := shedrun.WriteSeed(location, runID, shedrun.Seed{Recipe: recipe, Driver: shedrun.DriverGo}); err != nil {
		t.Fatalf("seed run %q (recipe %q): %v", runID, recipe, err)
	}
}

// seedLoomStatus writes st as loom's own status file at location, addressed at shedrun.SelfRunID.
func seedLoomStatus(t *testing.T, location *lymcwd.Location, st shedengine.Status) {
	t.Helper()
	lockPath := shedrun.StatusLock(location, shedrun.SelfRunID)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", filepath.Dir(lockPath), err)
	}
	if err := state.WriteJSON(shedrun.StatusFile(location, shedrun.SelfRunID), lockPath, st); err != nil {
		t.Fatalf("seed loom status: %v", err)
	}
}

// holdRunLock acquires the write lock at lockPath until the calling step ends.
func holdRunLock(t *testing.T, lockPath string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", filepath.Dir(lockPath), err)
	}
	held, err := lock.AcquireWriteLock(lockPath)
	if err != nil {
		t.Fatalf("AcquireWriteLock(%s): %v", lockPath, err)
	}
	t.Cleanup(func() { _ = held.Release() })
}

// runBoth asserts that moduleFn and shedFn return byte-identical stdout and equal exit codes.
// moduleFn runs a verb through its module's own command and shedFn the same verb through "lym shed",
// both with the identical cwd and equivalent arguments.
func runBoth(t *testing.T, label string, moduleFn, shedFn func() (exitCode int, out string)) {
	t.Helper()

	moduleExit, moduleOut := moduleFn()
	shedExit, shedOut := shedFn()

	if moduleExit != shedExit {
		t.Errorf("%s: exit code mismatch: module path = %d, shed path = %d; module output: %q; shed output: %q", label, moduleExit, shedExit, moduleOut, shedOut)
	}
	if moduleOut != shedOut {
		t.Errorf("%s: envelope mismatch:\nmodule path: %q\nshed path:   %q", label, moduleOut, shedOut)
	}
}

// parityLoomRunNoStatusFile drives "lym loom run" and "lym shed run" over the pair with no loom status file.
// That refuses in loom's pre-run, before the substrate.
func parityLoomRunNoStatusFile(t *testing.T, f *parityFixture) {
	runBoth(t, "tapestry run (no status file)",
		func() (int, string) {
			var out bytes.Buffer
			code := clihelp.ExecuteIn(loomcli.Command(), f.cwd, &out, []string{"run"})
			return code, out.String()
		},
		func() (int, string) {
			var out bytes.Buffer
			code := clihelp.ExecuteIn(Command(), f.cwd, &out, []string{"run"})
			return code, out.String()
		},
	)
}

// readRecordedEnvelope decodes the full step envelope at the printed short envelope's envelope_path.
func readRecordedEnvelope(t *testing.T, label string, printed map[string]any) map[string]any {
	t.Helper()
	path, _ := printed["envelope_path"].(string)
	if path == "" {
		t.Fatalf("%s: envelope_path is empty; envelope: %v", label, printed)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: read recorded envelope: %v", label, err)
	}
	return envelope.Decode(t, string(data)).Raw
}

// parityLoomStepRunLockBusy drives "lym loom step" and "lym shed step" over the pair while its run lock is held.
// That refuses with kind: busy, before any bootstrap seed or commit and before the substrate.
func parityLoomStepRunLockBusy(t *testing.T, f *parityFixture) {
	holdRunLock(t, shedrun.RunLock(f.location, shedrun.SelfRunID))

	traceDir := t.TempDir()
	logger.SetDurableSinkDir(traceDir)
	t.Cleanup(func() { logger.SetDurableSinkDir("") })

	var moduleOut, shedOut string
	runBoth(t, "loom step (run lock busy)",
		func() (int, string) {
			var out bytes.Buffer
			code := clihelp.ExecuteIn(loomcli.Command(), f.cwd, &out, []string{"step"})
			moduleOut = out.String()
			return code, moduleOut
		},
		func() (int, string) {
			var out bytes.Buffer
			code := clihelp.ExecuteIn(Command(), f.cwd, &out, []string{"step"})
			shedOut = out.String()
			return code, shedOut
		},
	)

	for label, out := range map[string]string{"module path": moduleOut, "shed path": shedOut} {
		env := envelope.Decode(t, out)
		if env.Raw["kind"] != "busy" {
			t.Errorf("%s: kind = %v; want busy", label, env.Raw["kind"])
		}
		recorded := readRecordedEnvelope(t, label, env.Raw)
		if want := shedrun.ScratchDir(f.location, shedrun.SelfRunID); recorded["scratch_dir"] != want {
			t.Errorf("%s: recorded scratch_dir = %v; want %q", label, recorded["scratch_dir"], want)
		}
		traceFile, _ := env.Raw["trace_file"].(string)
		if traceFile == "" {
			t.Errorf("%s: trace_file is empty; envelope: %v", label, env)
			continue
		}
		if filepath.Dir(traceFile) != filepath.Clean(traceDir) {
			t.Errorf("%s: trace_file %q is not inside %q", label, traceFile, traceDir)
		}
		content, err := os.ReadFile(traceFile)
		if err != nil {
			t.Errorf("%s: read trace_file: %v", label, err)
			continue
		}
		if !strings.Contains(string(content), `msg="shed: step"`) {
			t.Errorf("%s: trace lacks msg=\"shed: step\":\n%s", label, content)
		}
		refused := false
		for _, line := range strings.Split(string(content), "\n") {
			if strings.Contains(line, `msg="shed: step refused"`) && strings.Contains(line, "kind=busy") {
				refused = true
			}
		}
		if !refused {
			t.Errorf("%s: trace lacks a \"shed: step refused\" line with kind=busy:\n%s", label, content)
		}
	}
}

// staleStampReconcilesBeforeALoomRecipeArms asserts "lym shed step" rewrites a moved key before loom arms.
// The moved key sits in the hub base loom.yaml.
// The held run lock refuses the step after loom's strict config load and before the substrate.
func staleStampReconcilesBeforeALoomRecipeArms(t *testing.T, f *parityFixture) {
	gitkit.CommitFile(t, f.hub.BoardDir(), configengine.ConfigFileRel("loom"), "code_max_bounces: 2\n", "fixture: old loom key")
	holdRunLock(t, shedrun.RunLock(f.location, shedrun.SelfRunID))

	var out bytes.Buffer
	code := clihelp.ExecuteIn(Command(), f.cwd, &out, []string{"step"})
	if kind := envelope.Decode(t, out.String()).Raw["kind"]; code != 1 || kind != "busy" || strings.Contains(out.String(), "was moved") {
		t.Errorf("shed step = %d, %s; want 1 and the busy refusal", code, out.String())
	}
	base, err := os.ReadFile(configengine.ConfigFile(f.hub.BoardDir(), "loom"))
	if err != nil {
		t.Fatalf("read the hub base loom.yaml: %v", err)
	}
	if got := string(base); !strings.Contains(got, "code:\n") || !strings.Contains(got, "max_bounces: 2") || strings.Contains(got, "code_max_bounces:") {
		t.Errorf("hub base loom.yaml = %q; want code.max_bounces: 2 and no old key", got)
	}
}

// parityBattenStepRunLockBusy drives "lym batten step <slug>" and "lym shed step <slug>" over a batten-seeded slug.
// The slug's run lock is held, which refuses with kind: busy.
// It asserts the envelope names the slug's scratch_dir and no friction_dir.
func parityBattenStepRunLockBusy(t *testing.T, f *parityFixture) {
	h := f.hub
	cwd := h.PrimeWorktree()
	const slug = "parity-batten-step-busy"
	seedRunForTest(t, cwd, slug, shedrun.RecipeBatten)
	holdRunLock(t, battencli.RunLock(h.Location, slug))

	var moduleOut, shedOut string
	runBoth(t, "batten step (run lock busy)",
		func() (int, string) {
			var out bytes.Buffer
			code := clihelp.ExecuteIn(battencli.Command(), cwd, &out, []string{"step", slug})
			moduleOut = out.String()
			return code, moduleOut
		},
		func() (int, string) {
			var out bytes.Buffer
			code := clihelp.ExecuteIn(Command(), cwd, &out, []string{"step", slug})
			shedOut = out.String()
			return code, shedOut
		},
	)

	for label, out := range map[string]string{"module path": moduleOut, "shed path": shedOut} {
		env := envelope.Decode(t, out)
		if env.Raw["kind"] != "busy" {
			t.Errorf("%s: kind = %v; want busy", label, env.Raw["kind"])
		}
		recorded := readRecordedEnvelope(t, label, env.Raw)
		if want := shedrun.ScratchDir(h.Location, slug); recorded["scratch_dir"] != want {
			t.Errorf("%s: recorded scratch_dir = %v; want %q", label, recorded["scratch_dir"], want)
		}
		if got, _ := recorded["friction_dir"].(string); got != "" {
			t.Errorf("%s: recorded friction_dir = %q; want empty", label, got)
		}
	}
}

// parityLoomStatusSeeded drives "lym loom status" and "lym shed status" over the pair with a seeded status file.
// It exercises the success envelope.
// Status is read-only and never reaches the substrate on any path.
func parityLoomStatusSeeded(t *testing.T, f *parityFixture) {
	seedLoomStatus(t, f.location, shedengine.Status{
		CurrentProducer: "Discussion-Write",
		State:           shedengine.StateRunning,
		History:         []shedengine.HistoryEntry{},
	})

	runBoth(t, "loom status (seeded)",
		func() (int, string) {
			var out bytes.Buffer
			code := clihelp.ExecuteIn(loomcli.Command(), f.cwd, &out, []string{"status"})
			return code, out.String()
		},
		func() (int, string) {
			var out bytes.Buffer
			code := clihelp.ExecuteIn(Command(), f.cwd, &out, []string{"status"})
			return code, out.String()
		},
	)
}

// parityLoomPauseSeeded drives "lym loom pause --after" and "lym shed pause --after" over the pair.
// A freshly seeded status file lets both exercise the success envelope.
func parityLoomPauseSeeded(t *testing.T, f *parityFixture) {
	seedLoomStatus(t, f.location, shedengine.Status{
		CurrentProducer: "Discussion-Write",
		State:           shedengine.StateRunning,
		History:         []shedengine.HistoryEntry{},
	})

	runBoth(t, "loom pause (seeded)",
		func() (int, string) {
			var out bytes.Buffer
			code := clihelp.ExecuteIn(loomcli.Command(), f.cwd, &out, []string{"pause", "--after", "Discussion-Write"})
			return code, out.String()
		},
		func() (int, string) {
			// The loom call recorded the condition;
			// clearing it first keeps this call from answering replaced_after.
			var cleared bytes.Buffer
			if code := clihelp.ExecuteIn(Command(), f.cwd, &cleared, []string{"pause", "--clear"}); code != 0 {
				t.Fatalf("shed pause --clear exit code = %d; output: %s", code, cleared.String())
			}
			var out bytes.Buffer
			code := clihelp.ExecuteIn(Command(), f.cwd, &out, []string{"pause", "--after", "Discussion-Write"})
			return code, out.String()
		},
	)
}

// shedGotoRecordsAnEventPerMove moves a halted loom run and a halted batten run with "lym shed goto".
// Each move must append one settle event to the hub's event record:
// the loom move with the reason it was given, the batten move with an empty one.
func shedGotoRecordsAnEventPerMove(t *testing.T, f *parityFixture) {
	const battenSlug = "shed-goto-batten"
	prime := f.hub.PrimeWorktree()
	seedRunForTest(t, prime, battenSlug, shedrun.RecipeBatten)

	runs := []struct {
		recipe   string
		cwd      string
		location *lymcwd.Location
		runID    string
		haltedAt string
		target   string
		whyArgs  []string
		wantSlug string
		wantWhy  string
	}{
		{shedrun.RecipeTapestry, f.cwd, f.location, shedrun.SelfRunID, loomshed.NamePlanWrite, loomshed.NameDiscussionWrite,
			[]string{"--why", "the row must run again"}, parityPair, "the row must run again"},
		{shedrun.RecipeBatten, prime, f.hub.Location, battenSlug, battenrecipe.NameRunShed, battenrecipe.NameRunShed,
			nil, battenSlug, ""},
	}
	for _, run := range runs {
		statusLockPath := shedrun.StatusLock(run.location, run.runID)
		if err := os.MkdirAll(filepath.Dir(statusLockPath), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", filepath.Dir(statusLockPath), err)
		}
		if err := state.WriteJSON(shedrun.StatusFile(run.location, run.runID), statusLockPath, shedengine.Status{
			CurrentProducer: run.haltedAt,
			State:           shedengine.StateBlocked,
			History:         []shedengine.HistoryEntry{},
		}); err != nil {
			t.Fatalf("seed %s status: %v", run.recipe, err)
		}

		before := len(readHubEvents(t, f.hub))
		args := append([]string{"goto", run.runID, "--to", run.target}, run.whyArgs...)
		var out bytes.Buffer
		if code := clihelp.ExecuteIn(Command(), run.cwd, &out, args); code != 0 {
			t.Errorf("%s: shed %q exit code = %d; want 0; output: %s", run.recipe, args, code, out.String())
			continue
		}

		added := readHubEvents(t, f.hub)[before:]
		if len(added) != 1 {
			t.Errorf("%s: shed %q recorded %d events; want 1: %+v", run.recipe, args, len(added), added)
			continue
		}
		got := added[0]
		if got.Kind != hubevents.KindSettle || got.Entry.Slug != run.wantSlug || got.What != "goto "+run.target || got.Why != run.wantWhy {
			t.Errorf("%s: event = kind %q slug %q what %q why %q; want kind %q slug %q what %q why %q", run.recipe,
				got.Kind, got.Entry.Slug, got.What, got.Why, hubevents.KindSettle, run.wantSlug, "goto "+run.target, run.wantWhy)
		}
	}
}

// readHubEvents returns every event in h's event record, in time order.
func readHubEvents(t *testing.T, h *hubforge.Hub) []hubevents.Event {
	t.Helper()
	span, err := hubevents.ReadSpan(h.BoardDir(), time.Time{})
	if err != nil {
		t.Fatalf("read the hub's event record: %v", err)
	}
	return span.Events
}

// parityBattenRunStateDone drives "lym batten run <slug>" and "lym shed run <slug>" over a batten-seeded slug.
// The slug's persisted status is StateDone, which refuses in batten's pre-run, before the substrate.
func parityBattenRunStateDone(t *testing.T, f *parityFixture) {
	h := f.hub
	cwd := h.PrimeWorktree()
	const slug = "parity-batten-done"
	seedRunForTest(t, cwd, slug, shedrun.RecipeBatten)

	// The status lock's parent directory is under the ephemeral .lym tree, not the durable _lym one the seed is in,
	// and neither the seed write nor the status write creates it.
	statusLockPath := battencli.StatusLock(h.Location, slug)
	if err := os.MkdirAll(filepath.Dir(statusLockPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", filepath.Dir(statusLockPath), err)
	}
	if err := state.WriteJSON(battencli.StatusFile(h.Location, slug), statusLockPath, shedengine.Status{
		CurrentProducer: "WorktreeTeardown",
		State:           shedengine.StateDone,
	}); err != nil {
		t.Fatalf("seed batten status: %v", err)
	}

	runBoth(t, "batten run (state done)",
		func() (int, string) {
			var out bytes.Buffer
			code := clihelp.ExecuteIn(battencli.Command(), cwd, &out, []string{"run", slug})
			return code, out.String()
		},
		func() (int, string) {
			var out bytes.Buffer
			code := clihelp.ExecuteIn(Command(), cwd, &out, []string{"run", slug})
			return code, out.String()
		},
	)
}

// parityLightweightWiringStatusSucceedsWhenRunRefuses proves "lym shed status" reaches loom's lightweight wiring.
// The pair holds a seeded status file and a loom module config broken so that "lym shed run" refuses.
// "lym shed status" must still succeed there, which the full wiring would not.
// A verb-blind arming would reintroduce, on this path only, the hazard the lightweight wiring exists to avoid.
// The broken config stays in the pair, so this step must run last.
func parityLightweightWiringStatusSucceedsWhenRunRefuses(t *testing.T, f *parityFixture) {
	seedLoomStatus(t, f.location, shedengine.Status{
		CurrentProducer: "Discussion-Write",
		State:           shedengine.StateRunning,
		History:         []shedengine.HistoryEntry{},
	})

	// Break loom's own config with an unparseable model-spec value: LoadConfig's own
	// modelspec.Parse(cfg.Discussion) call fails on it, which is enough to fail the full wire()
	// without touching YAML syntax. wireLightweight never loads this file at all, so status must
	// still succeed.
	cfgPath := filepath.Join(f.location.AnchorPath(), "_lym", "config", "loom.yaml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatalf("create the pair's config dir: %v", err)
	}
	if err := os.WriteFile(cfgPath, []byte("driver: \"::not-a-valid-modelspec::\"\n"), 0o644); err != nil {
		t.Fatalf("write broken loom.yaml: %v", err)
	}

	var runOut bytes.Buffer
	runCode := clihelp.ExecuteIn(Command(), f.cwd, &runOut, []string{"run"})
	if runCode == 0 {
		t.Fatalf("ExecuteIn(shed run) over a broken loom.yaml exit code = 0; want non-zero (the config must refuse). output: %s", runOut.String())
	}

	var statusOut bytes.Buffer
	statusCode := clihelp.ExecuteIn(Command(), f.cwd, &statusOut, []string{"status"})
	if statusCode != 0 {
		t.Fatalf("ExecuteIn(shed status) over a broken loom.yaml exit code = %d; want 0 (status must reach the lightweight wiring, not the full wire()). output: %s", statusCode, statusOut.String())
	}
}

func TestParity_Scenario(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, h, parityPair)
	cwd := h.PairCodeWorktree(parityPair)
	location, err := lymcwdResolveWorktreeForTest(t, cwd)
	if err != nil {
		t.Fatalf("resolve worktree %s: %v", cwd, err)
	}
	if err := shedrun.WriteSeed(location, shedrun.SelfRunID, shedrun.Seed{Recipe: shedrun.RecipeTapestry, Driver: shedrun.DriverGo}); err != nil {
		t.Fatalf("seed run %q: %v", shedrun.SelfRunID, err)
	}
	f := &parityFixture{hub: h, cwd: cwd, location: location}

	// No step runs in parallel: the steps share the hub fixture and the process-global durable sink dir the busy step sets.
	// Each step puts in place the state it asserts on, such as a status file or a held run lock.
	// The order matters where a step leaves state a later step would see:
	// the stale-stamp step runs first, since the first verb over the hub stamps it with the running build,
	// and a stamped hub skips the reconcile;
	// the run step needs the pair before any status file exists;
	// the lightweight-wiring step breaks the pair's loom config, so it runs last.
	steps := []struct {
		name string
		run  func(t *testing.T, f *parityFixture)
	}{
		{"stale stamp reconciles before a loom recipe arms", staleStampReconcilesBeforeALoomRecipeArms},
		{"tapestry run without a status file", parityLoomRunNoStatusFile},
		{"loom step with the run lock busy", parityLoomStepRunLockBusy},
		{"batten step with the run lock busy", parityBattenStepRunLockBusy},
		{"loom status seeded", parityLoomStatusSeeded},
		{"loom pause seeded", parityLoomPauseSeeded},
		{"shed goto records an event per move", shedGotoRecordsAnEventPerMove},
		{"batten run in state done", parityBattenRunStateDone},
		{"batten seed is refused outside prime", seedBattenRefusedOutsidePrime},
		{"lightweight wiring lets status succeed when run refuses", parityLightweightWiringStatusSucceedsWhenRunRefuses},
	}
	for _, step := range steps {
		if !t.Run(step.name, func(t *testing.T) { step.run(t, f) }) {
			return
		}
	}
}
