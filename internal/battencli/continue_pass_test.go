// continue_pass_test.go pins the continue pass dobby schedules into a run it already drives:
// what lets it through and what skips it, and the conditions that refuse it.

package battencli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestBattenPreRun_ContinuePass runs the pre-run under --continue-pass over a hand-populated receiver.
// It also uses a temp dobby state and a pause covering the slug, and checks these outcomes:
// a continue pass of a running Run-Shed run the state names runs no reconcile, no reopening and no pause refusal;
// a run at Land, a run blocked at Run-Shed, a run with no status, a run the state does not name;
// and a run with a full pass owed;
// each of these refuses, naming `lym batten run <slug>`, with the continue-refused exit code.
// A continue pass runs no catch-up and starts no pusher, whether it passes or refuses.
func TestBattenPreRun_ContinuePass(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const slug = "some-slug"
	runShed := func(state shedengine.State, producer string) *shedengine.Status {
		return &shedengine.Status{
			CurrentProducer: producer,
			State:           state,
			History:         []shedengine.HistoryEntry{{Producer: battenrecipe.NameOpenWindow, Outcome: shedengine.Done}},
		}
	}
	driven := map[string]dobbyengine.RunState{slug: {}}
	tests := []struct {
		name      string
		status    *shedengine.Status
		dobbyRuns map[string]dobbyengine.RunState
		// goneReads makes the receiver's re-adoption seam read the task worktree as gone.
		goneReads bool
		// goneErrors makes the receiver's re-adoption seam fail to read whether the task worktree is gone.
		goneErrors  bool
		wantRefusal string
	}{
		{name: "a running Run-Shed run the state names passes", status: runShed(shedengine.StateRunning, battenrecipe.NameRunShed), dobbyRuns: driven},
		{name: "a run at Land refuses", status: runShed(shedengine.StateRunning, battenrecipe.NameLand), dobbyRuns: driven, wantRefusal: "not running at"},
		{name: "a run blocked at Run-Shed refuses", status: runShed(shedengine.StateBlocked, battenrecipe.NameRunShed), dobbyRuns: driven, wantRefusal: "not running at"},
		{name: "a run with no status refuses", dobbyRuns: driven, wantRefusal: "no status file"},
		{name: "a run the state does not name refuses", status: runShed(shedengine.StateRunning, battenrecipe.NameRunShed), dobbyRuns: map[string]dobbyengine.RunState{"other-slug": {}}, wantRefusal: "does not name it"},
		{name: "a run with no state record refuses", status: runShed(shedengine.StateRunning, battenrecipe.NameRunShed), wantRefusal: "does not name it"},
		{name: "a run with a full pass owed refuses", status: runShed(shedengine.StateRunning, battenrecipe.NameRunShed), dobbyRuns: map[string]dobbyengine.RunState{slug: {FullPassOwed: true}}, wantRefusal: "owes it a full pass"},
		{name: "a run whose task worktree is gone refuses", status: runShed(shedengine.StateRunning, battenrecipe.NameRunShed), dobbyRuns: driven, goneReads: true, wantRefusal: "its task worktree is gone"},
		{name: "a run whose task worktree cannot be read as present refuses", status: runShed(shedengine.StateRunning, battenrecipe.NameRunShed), dobbyRuns: driven, goneErrors: true, wantRefusal: "whether its task worktree is gone does not read"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := newFakeReceiver(t, nil)
			if err := os.MkdirAll(filepath.Join(c.location.WorktreePath(), ".git"), 0o755); err != nil {
				t.Fatal(err)
			}
			c.continuePass = true
			pusherStarts := 0
			c.startPusher = func() { pusherStarts++ }
			if tt.goneReads {
				c.readopt.Gone = func(string) (bool, error) { return true, nil }
			}
			if tt.goneErrors {
				c.readopt.Gone = func(string) (bool, error) { return false, errors.New("git worktree list failed") }
			}

			geometry, err := hubgeom.DobbyGeometry(c.location, c.location.WorktreeName)
			if err != nil {
				t.Fatalf("hubgeom.DobbyGeometry: %v", err)
			}
			if tt.dobbyRuns != nil {
				if err := dobbyengine.UpdateState(geometry.StatePath, func(state *dobbyengine.State) error {
					state.Runs = tt.dobbyRuns
					return nil
				}); err != nil {
					t.Fatalf("dobbyengine.UpdateState: %v", err)
				}
			}
			pauseGeometry, err := hubgeom.PauseGeometry(c.location)
			if err != nil {
				t.Fatalf("hubgeom.PauseGeometry: %v", err)
			}
			now := time.Now()
			if _, err := pauserecord.Update(pauseGeometry.RecordPath, now, func(record *pauserecord.Record) error {
				record.Live = append(record.Live, pauserecord.Entry{Scope: slug, PausedAt: now, Caller: "EXTERNAL"})
				return nil
			}); err != nil {
				t.Fatalf("pauserecord.Update: %v", err)
			}
			if tt.status != nil {
				writeStatus(t, c, *tt.status)
			}

			catchUps := 0
			c.catchUp = func() (dobbyengine.CatchUpReport, error) {
				catchUps++
				return dobbyengine.CatchUpReport{}, nil
			}
			reconciles := 0
			c.reconcile = func(string) (fabriclayout.OriginReport, error) {
				reconciles++
				return fabriclayout.OriginReport{}, nil
			}
			var commands []string
			c.env.Setting = func(module, key string) (any, error) { return true, nil }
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
			c.clientAttached = func() (bool, error) { return false, nil }
			c.codeDetached = func() (bool, error) { return true, nil }
			detachNotices := 0
			c.detachNotice = func(string) (bool, error) {
				detachNotices++
				return true, nil
			}

			err = c.battenPreRun(context.Background())

			if tt.wantRefusal == "" {
				if err != nil {
					t.Fatalf("battenPreRun() = %v; want nil", err)
				}
				if detachNotices != 1 {
					t.Errorf("battenPreRun() over a detached code worktree posted %d notices; want 1", detachNotices)
				}
				if reconciles != 0 || len(commands) != 0 || catchUps != 0 || pusherStarts != 0 {
					t.Errorf("battenPreRun() ran the reconcile %d times, the catch-up %d times, commands %q and the pusher start %d times; want none", reconciles, catchUps, commands, pusherStarts)
				}
				return
			}
			var refusal *continueRefusal
			if !errors.As(err, &refusal) {
				t.Fatalf("battenPreRun() = %v; want a continue refusal", err)
			}
			for _, want := range []string{tt.wantRefusal, "lym batten run " + slug} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("battenPreRun() error = %q; want it to carry %q", err.Error(), want)
				}
			}
			if got := passExitCode(err); got != dobbyengine.PassExitContinueRefused {
				t.Errorf("passExitCode(%v) = %d; want %d", err, got, dobbyengine.PassExitContinueRefused)
			}
			if reconciles != 0 || len(commands) != 0 || catchUps != 0 || pusherStarts != 0 {
				t.Errorf("a refused continue pass ran the reconcile %d times, the catch-up %d times, commands %q and the pusher start %d times; want none", reconciles, catchUps, commands, pusherStarts)
			}
		})
	}
}

// TestBattenPreRun_ResumeParked runs the pre-run under --resume-parked.
// It runs over a hand-populated receiver and a temp dobby state.
// A run the parent's dobby state names reads an empty UndrivenReason and passes.
// A run it does not name, or has no state record for, reads the undriven reason,
// and the pre-run refuses with the parked refusal before any catch-up.
// The pre-step of such a run refuses with the same text.
func TestBattenPreRun_ResumeParked(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const slug = "some-slug"
	const wantRefusal = `battencli: --resume-parked is the dobby's own flag for a parked run it resumes, and "some-slug" is not such a run: ` +
		`its parent's dobby does not name it as a run it drives; ` +
		"way forward: wait for the owner machine's dobby to resume it once its dependencies land, " +
		"or run `lym loom goto --to <row>` in the task worktree to move it, then `lym loom resume`, " +
		"or run `lym batten cancel some-slug` to cancel it"
	tests := []struct {
		name       string
		dobbyRuns  map[string]dobbyengine.RunState
		wantReason string
	}{
		{name: "a run the state names passes", dobbyRuns: map[string]dobbyengine.RunState{slug: {}}},
		{name: "a run the state does not name refuses", dobbyRuns: map[string]dobbyengine.RunState{"other-slug": {}}, wantReason: "its parent's dobby does not name it as a run it drives"},
		{name: "a run with no state record refuses", wantReason: "its parent's dobby does not name it as a run it drives"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := newFakeReceiver(t, nil)
			if err := os.MkdirAll(filepath.Join(c.location.WorktreePath(), ".git"), 0o755); err != nil {
				t.Fatal(err)
			}
			c.resumeParked = true
			c.clientAttached = func() (bool, error) { return true, nil }
			catchUps := 0
			c.catchUp = func() (dobbyengine.CatchUpReport, error) {
				catchUps++
				return dobbyengine.CatchUpReport{}, nil
			}
			if tt.dobbyRuns != nil {
				geometry, err := hubgeom.DobbyGeometry(c.location, c.location.WorktreeName)
				if err != nil {
					t.Fatalf("hubgeom.DobbyGeometry: %v", err)
				}
				if err := dobbyengine.UpdateState(geometry.StatePath, func(state *dobbyengine.State) error {
					state.Runs = tt.dobbyRuns
					return nil
				}); err != nil {
					t.Fatalf("dobbyengine.UpdateState: %v", err)
				}
			}
			writeStatus(t, c, shedengine.Status{
				CurrentProducer: battenrecipe.NameRunShed,
				State:           shedengine.StateRunning,
				History:         []shedengine.HistoryEntry{{Producer: battenrecipe.NameOpenWindow, Outcome: shedengine.Done}},
			})

			if got := UndrivenReason(c.location, slug); got != tt.wantReason {
				t.Errorf("UndrivenReason(%q) = %q; want %q", slug, got, tt.wantReason)
			}
			err := c.battenPreRun(context.Background())

			if tt.wantReason == "" {
				if err != nil {
					t.Fatalf("battenPreRun() = %v; want nil", err)
				}
				return
			}
			if err == nil || err.Error() != wantRefusal {
				t.Errorf("battenPreRun() = %v; want %q", err, wantRefusal)
			}
			if _, stepErr := c.battenPreStep(context.Background()); stepErr == nil || stepErr.Error() != wantRefusal {
				t.Errorf("battenPreStep() = %v; want %q", stepErr, wantRefusal)
			}
			if catchUps != 0 {
				t.Errorf("a refused --resume-parked pass ran the catch-up %d times; want none", catchUps)
			}
		})
	}
}

// TestBattenCLI_ActAsideSetsThePauseAsideAndParkOnlyUnderResumeParked pins what batten's own verbs set aside.
func TestBattenCLI_ActAsideSetsThePauseAsideAndParkOnlyUnderResumeParked(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name         string
		resumeParked bool
		want         runfsm.Aside
	}{
		{name: "without the flag the park stands", want: runfsm.Aside{ShedPause: true, Park: false}},
		{name: "with the flag the park is set aside", resumeParked: true, want: runfsm.Aside{ShedPause: true, Park: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := &battenCLI{resumeParked: tt.resumeParked}

			if got := c.actAside(); got != tt.want {
				t.Errorf("actAside() with resumeParked = %v is %+v; want %+v", tt.resumeParked, got, tt.want)
			}
		})
	}
}

// TestBattenPreRun_ResumeStartsThePusher runs the pre-run over a found status with no --continue-pass.
// It asserts a resume starts the pusher once, before the terminal window reopens,
// and that a --no-reopen resume starts it once too.
func TestBattenPreRun_ResumeStartsThePusher(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name       string
		noReopen   bool
		wantEvents []string
	}{
		{name: "a resume starts the pusher before the reopening", wantEvents: []string{"pusher", "client-attached"}},
		{name: "a no-reopen resume starts the pusher and reopens nothing", noReopen: true, wantEvents: []string{"pusher"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := newFakeReceiver(t, nil)
			c.noReopen = tt.noReopen
			writeStatus(t, c, shedengine.Status{
				CurrentProducer: battenrecipe.NameRunShed,
				State:           shedengine.StateRunning,
				History:         []shedengine.HistoryEntry{{Producer: battenrecipe.NameOpenWindow, Outcome: shedengine.Done}},
			})
			var events []string
			c.startPusher = func() { events = append(events, "pusher") }
			c.clientAttached = func() (bool, error) {
				events = append(events, "client-attached")
				return true, nil
			}

			if err := c.battenPreRun(context.Background()); err != nil {
				t.Fatalf("battenPreRun() = %v; want nil", err)
			}
			if !slices.Equal(events, tt.wantEvents) {
				t.Errorf("battenPreRun() events = %v; want %v", events, tt.wantEvents)
			}
		})
	}
}
