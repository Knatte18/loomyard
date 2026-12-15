// reopen_window_test.go asserts when battenPreRun reopens the terminal window of a resumed run.
// It does so only when no client is attached, --no-reopen is not set and the window is not closed for good.
// It also asserts that a root-driven beam's own run opens no window, at the Open-Window row or at a resume.

package battencli

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/contracts/recipes"
	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestWire_OpensNoWindowForARootDrivenBeam pins the Open-Window row's gate and a resume's reopening over a wired run.
// The run's worktree is absent, so a run that reads the switch from its own layers is refused naming the slug.
// A root-driven beam's run is off before that read, so its gate does not hold and its resume runs no command.
func TestWire_OpensNoWindowForARootDrivenBeam(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	recipe, err := shedbuild.Parse(recipes.BattenRecipe)
	if err != nil {
		t.Fatalf("shedbuild.Parse(BattenRecipe) = %v; want nil", err)
	}
	index := slices.IndexFunc(recipe.Producers, func(row shedbuild.Row) bool { return row.Name == battenrecipe.NameOpenWindow })
	if index < 0 {
		t.Fatalf("the batten recipe holds no %s row", battenrecipe.NameOpenWindow)
	}

	tests := []struct {
		name            string
		entry           string
		wantReadsLayers bool
	}{
		{"RootDrivenBeam", `{"id":1,"slug":"a-slug","title":"A","kind":"project","labels":["bug"],"beam":true,"root_driven":true}`, false},
		{"SelfDrivenBeam", `{"id":1,"slug":"a-slug","title":"A","kind":"project","labels":["bug"],"beam":true}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, location := wiredPrime(t)
			boardkit.WriteBoard(t, fabriclayout.BoardDir(location.HubPath), tt.entry)
			c.clientAttached = func() (bool, error) { return false, nil }
			commands := 0
			c.env.Command.Run = func(context.Context, string, string, string, time.Duration) (shedadapters.CommandResult, error) {
				commands++
				return shedadapters.CommandResult{}, nil
			}
			checkErr := func(call string, err error) {
				t.Helper()
				if tt.wantReadsLayers {
					if err == nil || !strings.Contains(err.Error(), "a-slug") {
						t.Errorf("%s error = %v; want the absent-worktree refusal naming the slug", call, err)
					}
				} else if err != nil {
					t.Errorf("%s error = %v; want nil", call, err)
				}
			}

			gate, err := shedbuild.RowEntryGate(recipe.Producers[index], c.env)
			if err != nil {
				t.Fatalf("RowEntryGate(%s) = %v; want nil", battenrecipe.NameOpenWindow, err)
			}
			holds, _, err := gate()
			checkErr("Open-Window gate", err)
			if holds {
				t.Error("Open-Window gate holds; want it not to hold")
			}

			checkErr("reopenWindow()", c.reopenWindow(context.Background(), shedengine.Status{
				CurrentProducer: battenrecipe.NameRunShed,
				State:           shedengine.StateRunning,
				History:         []shedengine.HistoryEntry{{Producer: battenrecipe.NameOpenWindow, Outcome: shedengine.Done}},
			}))
			if commands != 0 {
				t.Errorf("reopenWindow() ran %d commands; want 0", commands)
			}
		})
	}
}

// TestBattenPreRun_ReopensTheWindowWithNoClientAttached runs the pre-run over a fake receiver.
// Its command runner records each command.
// The test covers every status, client answer and setting that decides whether the Open-Window command runs.
// A run at Close-Window or a later row opens no window while batten.close_window is on, but does with it off.
// A goto back to Run-Shed opens one again whatever its history holds.
// A teardown resume whose task worktree is gone, so that no setting reads, opens none and does not fail.
// --no-reopen skips the command and nothing else, so the resume's reconcile still runs.
func TestBattenPreRun_ReopensTheWindowWithNoClientAttached(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	status := func(current string, rows ...string) *shedengine.Status {
		history := []shedengine.HistoryEntry{}
		for _, row := range rows {
			history = append(history, shedengine.HistoryEntry{Producer: row, Outcome: shedengine.Done})
		}
		return &shedengine.Status{CurrentProducer: current, State: shedengine.StateRunning, History: history}
	}
	pastOpenWindow := status(battenrecipe.NameRunShed, battenrecipe.NameOpenWindow)
	atOpenWindow := status(battenrecipe.NameOpenWindow, battenrecipe.NameOpenWindow)
	atCloseWindow := status(battenrecipe.NameCloseWindow, battenrecipe.NameOpenWindow, battenrecipe.NameRunShed)
	pastCloseWindow := status(battenrecipe.NameLand, battenrecipe.NameOpenWindow, battenrecipe.NameRunShed, battenrecipe.NameCloseWindow)
	backAtRunShed := status(battenrecipe.NameRunShed, battenrecipe.NameOpenWindow, battenrecipe.NameRunShed, battenrecipe.NameCloseWindow)
	atTeardown := status(battenrecipe.NameWorktreeTeardown, battenrecipe.NameOpenWindow, battenrecipe.NameRunShed, battenrecipe.NameCloseWindow)
	attached := func(value bool, err error) func() (bool, error) {
		return func() (bool, error) { return value, err }
	}

	tests := []struct {
		name           string
		status         *shedengine.Status
		clientAttached func() (bool, error)
		settingErr     error
		openWindowOn   bool
		closeWindowOn  bool
		noReopen       bool
		wantCommands   int
		wantReconciles int
	}{
		{"PastOpenWindowWithNoClient", pastOpenWindow, attached(false, nil), nil, true, true, false, 1, 1},
		{"ClientAttached", pastOpenWindow, attached(true, nil), nil, true, true, false, 0, 1},
		{"SwitchOff", pastOpenWindow, attached(false, nil), nil, false, true, false, 0, 1},
		{"ClientCheckErrorOpensNone", pastOpenWindow, attached(false, errors.New("tmux unreachable")), nil, true, true, false, 0, 1},
		{"StillAtOpenWindow", atOpenWindow, attached(false, nil), nil, true, true, false, 0, 1},
		{"AtCloseWindowOpensNone", atCloseWindow, attached(false, nil), nil, true, true, false, 0, 1},
		{"PastCloseWindowOpensNone", pastCloseWindow, attached(false, nil), nil, true, true, false, 0, 1},
		{"PastCloseWindowWithCloseWindowOffOpens", pastCloseWindow, attached(false, nil), nil, true, false, false, 1, 1},
		{"GotoBackToRunShedOpensAgain", backAtRunShed, attached(false, nil), nil, true, true, false, 1, 1},
		// A teardown resume with its task worktree gone takes no reconcile.
		{"TeardownWithTaskWorktreeGone", atTeardown, attached(false, errors.New("task worktree gone")), errors.New("task worktree gone"), true, true, false, 0, 0},
		{"FreshStart", nil, attached(false, nil), nil, true, true, false, 0, 0},
		{"NoReopenRunsTheReconcileAndOpensNoWindow", pastOpenWindow, attached(false, nil), nil, true, true, true, 0, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := newFakeReceiver(t, nil)
			var commands []string
			c.env.Setting = func(module, key string) (any, error) {
				if tt.settingErr != nil {
					return nil, tt.settingErr
				}
				if key == "close_window" {
					return tt.closeWindowOn, nil
				}
				return tt.openWindowOn, nil
			}
			c.env.ExecutableSetting = func(module, key string) (any, error) { return "open-window {slug}", nil }
			c.env.Command = shedadapters.CommandDeps{
				Slug:    c.slug,
				Dir:     t.TempDir(),
				LogPath: func(row string) string { return row + ".log" },
				Run: func(ctx context.Context, dir, command, logPath string, timeout time.Duration) (shedadapters.CommandResult, error) {
					commands = append(commands, command)
					return shedadapters.CommandResult{}, nil
				},
				GOOS: "linux",
			}
			c.clientAttached = tt.clientAttached
			c.noReopen = tt.noReopen
			reconciles := 0
			c.reconcile = func(string) (fabriclayout.OriginReport, error) {
				reconciles++
				return fabriclayout.OriginReport{}, nil
			}
			if tt.status != nil {
				writeStatus(t, c, *tt.status)
			}

			if err := c.battenPreRun(context.Background()); err != nil {
				t.Fatalf("battenPreRun() = %v; want nil", err)
			}
			if len(commands) != tt.wantCommands {
				t.Errorf("battenPreRun() ran commands %q; want %d", commands, tt.wantCommands)
			}
			if reconciles != tt.wantReconciles {
				t.Errorf("battenPreRun() ran the reconcile %d times; want %d", reconciles, tt.wantReconciles)
			}
		})
	}
}
