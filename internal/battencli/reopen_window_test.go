// reopen_window_test.go asserts when battenPreRun reopens the terminal window of a resumed run.
// It does so only when no client is attached, --no-reopen is not set and the window is not closed for good.

package battencli

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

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
