// recipe_test.go tests the batten recipe's rows, the Shed that New assembles from them, and a pause during Land.
// It also tests the engine names reported for the recipe:
// a silently empty report would disable the cross-consumer coverage guard rather than fail it.

package battenrecipe

import (
	"context"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/contracts/recipes"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/shedcheckkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestNew_RowNamesMatchTheDurableIdentityConstants(t *testing.T) {
	tiergate.Require(t, 0)
	// The status file persists the row name, not the engine name:
	// renaming the row to match its InnerRun engine would break resume for an in-flight run.
	if NameRunShed != "Run-Shed" {
		t.Errorf("NameRunShed = %q; want the durable value %q", NameRunShed, "Run-Shed")
	}

	env, paths := testEnv(t)
	shed, err := New(env, paths)
	if err != nil {
		t.Fatalf("New() error = %v, want nil", err)
	}

	wantNames := []string{NameWorktreeCreate, NameSeedChild, NameOpenWindow, NameSeedIDE, NameOpenIDE, NameRunShed, NameCloseWindow, NameLand, NameWorktreeTeardown}
	if len(shed.Producers) != len(wantNames) {
		t.Fatalf("New() row count = %d, want %d", len(shed.Producers), len(wantNames))
	}
	for i, want := range wantNames {
		if got := shed.Producers[i].Name; got != want {
			t.Errorf("row %d name = %q; want %q", i, got, want)
		}
	}
}

func TestNew_OnDoneChainAndLoadBearingEdges(t *testing.T) {
	tiergate.Require(t, 0)
	env, paths := testEnv(t)
	shed, err := New(env, paths)
	if err != nil {
		t.Fatalf("New() error = %v, want nil", err)
	}

	byName := make(map[string]int, len(shed.Producers))
	for i, p := range shed.Producers {
		byName[p.Name] = i
	}

	create := shed.Producers[byName[NameWorktreeCreate]]
	if create.OnDone != NameSeedChild {
		t.Errorf("Worktree-Create OnDone = %q; want %q", create.OnDone, NameSeedChild)
	}

	for row, wantOnDone := range map[string]string{
		NameSeedChild:   NameOpenWindow,
		NameOpenWindow:  NameSeedIDE,
		NameSeedIDE:     NameOpenIDE,
		NameOpenIDE:     NameRunShed,
		NameCloseWindow: NameLand,
	} {
		if got := shed.Producers[byName[row]].OnDone; got != wantOnDone {
			t.Errorf("%s OnDone = %q; want %q", row, got, wantOnDone)
		}
	}

	runShed := shed.Producers[byName[NameRunShed]]
	if runShed.OnDone != NameCloseWindow {
		t.Errorf("Run-Shed OnDone = %q; want %q", runShed.OnDone, NameCloseWindow)
	}
	if runShed.OnStuck != NameRunShed {
		t.Errorf("Run-Shed OnStuck = %q; want %q -- a static self-route, not the empty escalate-to-human edge", runShed.OnStuck, NameRunShed)
	}

	land := shed.Producers[byName[NameLand]]
	if land.OnDone != NameWorktreeTeardown {
		t.Errorf("Land OnDone = %q; want %q", land.OnDone, NameWorktreeTeardown)
	}
	if land.OnStuck != "" {
		t.Errorf("Land OnStuck = %q; want empty -- a failed step halts batten blocked at Land", land.OnStuck)
	}

	teardown := shed.Producers[byName[NameWorktreeTeardown]]
	if teardown.OnDone != "" {
		t.Errorf("Worktree-Teardown OnDone = %q; want empty -- this is what ends the run quietly", teardown.OnDone)
	}

	for _, p := range shed.Producers {
		if p.Segment != "" {
			t.Errorf("row %q Segment = %q; want empty", p.Name, p.Segment)
		}
	}

	for row, setting := range map[string]string{
		NameOpenWindow:  "open_window",
		NameSeedIDE:     "seed_ide",
		NameOpenIDE:     "open_ide",
		NameCloseWindow: "close_window",
	} {
		for _, answer := range []bool{false, true} {
			gatedEnv := env
			gatedEnv.Setting = func(module, key string) (any, error) {
				if module != "batten" || key != setting {
					t.Errorf("%s gate read %s.%s; want batten.%s", row, module, key, setting)
				}
				return answer, nil
			}
			gated, err := New(gatedEnv, paths)
			if err != nil {
				t.Fatalf("New() with %s answering %v error = %v, want nil", setting, answer, err)
			}
			def := gated.Producers[byName[row]]
			if def.EntryGate == nil {
				t.Fatalf("%s EntryGate = nil; want a gate on batten.%s", row, setting)
			}
			if holds, _, err := def.EntryGate(); err != nil || holds != answer {
				t.Errorf("%s EntryGate() with batten.%s = %v is (%v, %v); want (%v, nil)", row, setting, answer, holds, err, answer)
			}
		}
	}
}

func TestNew_RunShedWaitsInCallWithoutACountedBudget(t *testing.T) {
	tiergate.Require(t, 0)
	recipe, err := shedbuild.Parse(recipes.BattenRecipe)
	if err != nil {
		t.Fatalf("Parse() error = %v, want nil", err)
	}
	var row shedbuild.Row
	for _, r := range recipe.Producers {
		if r.Name == NameRunShed {
			row = r
		}
	}

	// Every Stuck the row returns is budget-exempt, so a counted budget would only be a limit nothing spends;
	// a recipe that reintroduced one would read as a time limit on a running child, and the producer enforces none.
	if row.MaxBounces != 0 {
		t.Errorf("Run-Shed max_bounces = %d; want it absent", row.MaxBounces)
	}
	for key, want := range map[string]int{"poll_interval_s": 2, "notice_probe_s": 30} {
		if got := row.Config[key]; got != want {
			t.Errorf("Run-Shed config %s = %v; want %d", key, got, want)
		}
	}
}

func TestNew_CarriesShedPathsVerbatim(t *testing.T) {
	tiergate.Require(t, 0)
	env, paths := testEnv(t)
	shed, err := New(env, paths)
	if err != nil {
		t.Fatalf("New() error = %v, want nil", err)
	}

	if shed.StatusPath != paths.StatusPath {
		t.Errorf("StatusPath = %q; want %q", shed.StatusPath, paths.StatusPath)
	}
	if shed.LockPath != paths.LockPath {
		t.Errorf("LockPath = %q; want %q", shed.LockPath, paths.LockPath)
	}
	if shed.StatusLockPath != paths.StatusLockPath {
		t.Errorf("StatusLockPath = %q; want %q", shed.StatusLockPath, paths.StatusLockPath)
	}
	if shed.MaxBounces != paths.MaxBounces {
		t.Errorf("MaxBounces = %d; want %d", shed.MaxBounces, paths.MaxBounces)
	}
}

func TestRecipeEngines_ReportsEveryEngineNameSortedOnce(t *testing.T) {
	tiergate.Require(t, 0)
	got := shedcheckkit.RecipeEngines(recipes.BattenRecipe)
	var want []string
	for _, engine := range battenRowEngines {
		want = append(want, engine)
	}
	sort.Strings(want)
	want = slices.Compact(want)

	if len(got) != len(want) {
		t.Fatalf("RecipeEngines() = %v, want %v", got, want)
	}
	for i, w := range want {
		if got[i] != w {
			t.Errorf("RecipeEngines()[%d] = %q; want %q", i, got[i], w)
		}
	}
}

func TestNew_PauseDuringLandReentersTheRowThroughGotoThenRun(t *testing.T) {
	tiergate.Require(t, 0)
	env, paths := testEnv(t)
	lockPolls := 0
	env.Land.LandLock.Acquire = func() (func() error, bool, error) {
		lockPolls++
		if lockPolls > 1 {
			return func() error { return nil }, true, nil
		}
		err := state.UpdateJSON(paths.StatusPath, paths.StatusLockPath, func(cur shedengine.Status, found bool) (shedengine.Status, error) {
			cur.PauseRequested = true
			return cur, nil
		})
		return nil, false, err
	}
	env.Land.PauseRequested = func() (bool, error) {
		status, _, err := state.ReadJSON[shedengine.Status](paths.StatusPath, paths.StatusLockPath)
		return status.PauseRequested, err
	}
	env.Land.Sleep = func(context.Context, time.Duration) {}
	shed, err := New(env, paths)
	if err != nil {
		t.Fatalf("New() error = %v, want nil", err)
	}
	seed := shedengine.Status{CurrentProducer: NameLand, State: shedengine.StateRunning, History: []shedengine.HistoryEntry{}}
	if err := state.WriteJSON(paths.StatusPath, paths.StatusLockPath, seed); err != nil {
		t.Fatalf("seed status: %v", err)
	}

	step, err := shed.Step(context.Background())
	if err != nil {
		t.Fatalf("first Step() error = %v, want nil", err)
	}
	if step.Producer != NameLand || step.Outcome != shedengine.Stuck || step.State != shedengine.StateBlocked || step.Next != NameLand {
		t.Fatalf("first Step() = %+v; want Land Stuck, halting blocked at Land", step)
	}
	blocked, _, _ := state.ReadJSON[shedengine.Status](paths.StatusPath, paths.StatusLockPath)
	if !blocked.PauseRequested {
		t.Error("pause_requested after the blocked halt = false; want it still set")
	}

	if _, err := shedengine.Goto(shedengine.GotoRequest{
		StatusPath:     paths.StatusPath,
		LockPath:       paths.LockPath,
		StatusLockPath: paths.StatusLockPath,
		Producers:      shed.Producers,
		Target:         NameLand,
	}); err != nil {
		t.Fatalf("Goto() error = %v, want nil", err)
	}
	paused, _, _ := state.ReadJSON[shedengine.Status](paths.StatusPath, paths.StatusLockPath)
	if paused.State != shedengine.StatePaused || paused.CurrentProducer != NameLand || paused.PauseRequested {
		t.Fatalf("status after Goto = %+v; want paused at Land with the flag cleared", paused)
	}

	step, err = shed.Step(context.Background())
	if err != nil {
		t.Fatalf("second Step() error = %v, want nil", err)
	}
	if step.Producer != NameLand || step.Outcome != shedengine.Done {
		t.Errorf("second Step() = %+v; want Land Done", step)
	}
}
