// strandflow_integration_test.go drives the strand lifecycle end to end against a real tmux server.
// It covers boot, add, pane resolution, removal, paste, launch, naming, strand ops, status, name repair and revival.

package reedengine

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// TestStrandLifecycle_RealTmux drives the strand verbs against real sessions, one subtest per scenario:
// an add under --if-absent or --unless, the reclaim of a dead holder's name, pane resolution and removal;
// the launch's reap, the launch script, naming, the pane's memory scope and paste-submit;
// ending a session by name, switching clients and the strand ops;
// status, retiring marks, segment colors, name repair, the revival trigger and revival after a server restart.
func TestStrandLifecycle_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()

	t.Run("IfAbsentNoOps", ifAbsentAddNoOps)
	t.Run("IfAbsentRelaunchesAShellOnlyPane", ifAbsentAddRelaunchesAShellOnlyPane)
	t.Run("UnlessDormantStrandSkips", addUnlessSkipsForADormantStrand)
	t.Run("ReclaimsADeadHoldersName", addReclaimsADeadHoldersName)
	t.Run("ResolvePaneInThisSession", paneResolutionAdmitsOnlyThisSession)
	t.Run("RemoveNeverKillsAPaneOutsideThisSession", removeSparesAPaneOutsideThisSession)
	t.Run("RemoveSoleStrandThenAdd", removeSoleStrandThenAdd)
	t.Run("LaunchReapsUntrackedPanes", launchReapsUntrackedPanes)
	t.Run("LaunchWithNothingToReapKillsNothing", launchWithNothingToReapKillsNothing)
	t.Run("StatusOnePaneOneOwner", statusReportsOnePaneLiveForOneOwner)
	runBound(t, onPOSIX, "LaunchScript", launchScriptRunsInThePaneShellScope)
	runBound(t, onPOSIX, "StrandNameReachesThePane", strandNameReachesTitleAndEnv)
	t.Run("PaneMemoryScope", strandPaneRunsInACappedScope)
	t.Run("PasteSubmit", pasteSubmitDeliversText)
	t.Run("EndSessionByName", endSessionByNameKills)
	runBound(t, onLinux, "SwitchClient", switchClientStepsInIDOrder)
	t.Run("StrandOps", strandOpsOnOneSession)
	t.Run("StatusNoSession", statusWithoutASessionWrapsErrNoSession)
	t.Run("MarkRetiring", markRetiringRoundTrips)
	t.Run("StatusSegmentColor", statusCarriesSegmentColors)
	runBound(t, onLinux, "RepairNames", repairNamesOnRealPanes)
	runBound(t, onLinux, "WatchNames", watchNamesWaitsFollowRepairs)
	t.Run("RevivalTrigger", bootReturnsTheRevivalSentinel)
	t.Run("ReviveKeepsSpawnOrder", revivalKeepsSpawnOrder)
}

// TestStrandLifecycleSerial_RealTmux holds the lifecycle scenario that sets process-global state.
// It sets LYM_REED_SCRUB_PROBE in the process environment, so it does not run in parallel:
// the engine's scrub reads that environment, and no injection replaces the read.
func TestStrandLifecycleSerial_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)

	t.Run("EnsureSessionBootedOnlyOnAColdSession", ensureSessionReportsBooted)
}

// paneKind names the pane a strand under test is bound to.
type paneKind int

const (
	// paneNone binds no pane.
	paneNone paneKind = iota
	// paneAbsent binds a pane id that tmux no longer lists.
	paneAbsent
	// paneShellOnly binds a pane whose foreground process is still the shell it started with.
	paneShellOnly
	// paneEngine binds a pane whose foreground process is not its start shell.
	paneEngine
)

// openDetachedPane opens a detached window in e's session and returns its pane id.
// A non-empty command runs in the pane instead of tmux's default shell.
func openDetachedPane(t *testing.T, e *Engine, command ...string) string {
	t.Helper()
	args := append([]string{"new-window", "-d", "-P", "-F", "#{pane_id}", "-t", exactSessionWindowTarget(e.SessionName())}, command...)
	return strings.TrimSpace(mustTmuxOutput(t, e, args...))
}

// openPane opens a detached pane of kind in e's session and returns its id, or "" for paneNone.
func openPane(t *testing.T, e *Engine, kind paneKind) string {
	t.Helper()
	shellName := filepath.Base(e.cfg.Shell)
	switch kind {
	case paneAbsent:
		paneID := openDetachedPane(t, e)
		mustTmuxOutput(t, e, "kill-pane", "-t", paneID)
		return paneID
	case paneShellOnly:
		paneID := openDetachedPane(t, e, e.cfg.Shell)
		waitForPaneCommand(t, e, paneID, shellName)
		return paneID
	case paneEngine:
		paneID := openDetachedPane(t, e, e.cfg.Shell)
		waitForPaneCommand(t, e, paneID, shellName)
		mustTmuxOutput(t, e, "send-keys", "-t", paneID, "sleep 600", "Enter")
		waitForPaneCommand(t, e, paneID, "sleep")
		return paneID
	}
	return ""
}

// openSecondSessionPane starts a second session on e's server and returns the id of its only pane.
// The session is killed at cleanup.
func openSecondSessionPane(t *testing.T, e *Engine) string {
	t.Helper()
	name := e.SessionName() + "-second"
	paneID := strings.TrimSpace(mustTmuxOutput(t, e, "new-session", "-d", "-P", "-F", "#{pane_id}", "-s", name, "sleep 600"))
	t.Cleanup(func() {
		// Best-effort: a test may have ended the session itself.
		_ = e.tmux.run("kill-session", "-t", exactSessionTarget(name))
	})
	return paneID
}

// ifAbsentAddNoOps pins the no-op branches of an --if-absent add.
// AddStrand must return the matched strand unchanged and persist nothing.
// The incoming spec carries a Focus:true Display and different Cmd, ResumeCmd and Parent values.
// An alive match is a no-op.
// A hidden-only match is a no-op regardless of any pane being alive.
// A role-segment --name matches on the full name it resolves to.
func ifAbsentAddNoOps(t *testing.T) {
	t.Parallel()
	ownWindowDisplayed := render.Display{Anchor: render.AnchorOwnWindow}
	tests := []struct {
		name      string
		pane      paneKind
		persisted Strand
	}{
		{
			name: "MatchedAliveNoOps",
			pane: paneEngine,
			persisted: Strand{
				GUID: "persisted-guid", Name: "tc:tslug:claude",
				Cmd: "old-cmd", ResumeCmd: "old-resume", Parent: "old-parent",
				Display: render.Display{Anchor: render.AnchorOwnWindow, Focus: false},
			},
		},
		{
			name: "HiddenOnlyNoOps",
			pane: paneNone,
			persisted: Strand{
				GUID: "hidden-guid", Name: "tc:tslug:claude",
				Cmd: "old-cmd", ResumeCmd: "old-resume", Parent: "old-parent",
				Display: render.Display{Anchor: render.AnchorHidden},
			},
		},
		{
			name:      "RoleSegmentMatchesFullName",
			pane:      paneEngine,
			persisted: Strand{GUID: "persisted-guid", Name: "tc:tslug:claude", Display: ownWindowDisplayed},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newSharedServerEngine(t)
			persisted := tt.persisted
			persisted.PaneID = openPane(t, e, tt.pane)
			if err := SaveState(e.stateDir(), &ReedState{Strands: []Strand{persisted}}); err != nil {
				t.Fatalf("SaveState: %v", err)
			}

			got, err := e.AddStrand(AddSpec{
				IfAbsent: true, NameOverride: "claude",
				Cmd: "new-cmd", ResumeCmd: "new-resume", Parent: "new-parent",
				Display: render.Display{Anchor: render.AnchorOwnWindow, Focus: true},
			})
			if err != nil {
				t.Fatalf("AddStrand(--if-absent): %v", err)
			}

			if !reflect.DeepEqual(got, persisted) {
				t.Errorf("AddStrand(--if-absent) = %+v, want unchanged persisted strand %+v", got, persisted)
			}
			loaded, err := LoadState(e.stateDir())
			if err != nil {
				t.Fatalf("LoadState: %v", err)
			}
			if len(loaded.Strands) != 1 || !reflect.DeepEqual(loaded.Strands[0], persisted) {
				t.Errorf("persisted state after no-op = %+v, want unchanged single strand %+v", loaded.Strands, persisted)
			}
		})
	}
}

// ifAbsentAddRelaunchesAShellOnlyPane pins that the add relaunches a shell-only strand onto a new pane.
// The strand is name-matched and own-window, and its pane runs only its start shell past the launch grace.
// Such a strand is not alive.
// The pane's age is a stub: the real grace is far longer than a test may wait.
// The relaunch runs the line the revival rewrite answers.
func ifAbsentAddRelaunchesAShellOnlyPane(t *testing.T) {
	t.Parallel()
	e := newSharedServerEngine(t)
	e.paneAge = func(int) (time.Duration, bool) { return 31 * time.Second, true }
	shellPane := openPane(t, e, paneShellOnly)
	persisted := Strand{GUID: "persisted-guid", Name: "tc:tslug:claude", PaneID: shellPane, Display: render.Display{Anchor: render.AnchorOwnWindow}}
	if err := SaveState(e.stateDir(), &ReedState{Strands: []Strand{persisted}}); err != nil {
		t.Fatalf("SaveState: %v", err)
	}

	e.SetRevival(func(string, string) (string, bool, error) { return ": revived", false, nil })
	got, err := e.AddStrand(AddSpec{IfAbsent: true, NameOverride: "claude", Cmd: "sleep 600", Display: render.Display{Anchor: render.AnchorOwnWindow}})
	if err != nil {
		t.Fatalf("AddStrand(--if-absent): %v", err)
	}
	if script := readLaunchScript(t, e, got.GUID); !strings.Contains(script, ": revived") {
		t.Errorf("launch script after the relaunch = %q, want the line the revival rewrite answers", script)
	}

	if got.GUID != persisted.GUID {
		t.Errorf("AddStrand(--if-absent) guid = %q, want the matched strand's %q", got.GUID, persisted.GUID)
	}
	if got.PaneID == "" || got.PaneID == shellPane {
		t.Errorf("AddStrand(--if-absent) pane = %q, want a new pane in place of %q", got.PaneID, shellPane)
	}
	if !slices.Contains(sessionPaneIDs(t, e), got.PaneID) {
		t.Errorf("relaunched pane %q is not among the session's panes %v", got.PaneID, sessionPaneIDs(t, e))
	}
}

// addUnlessSkipsForADormantStrand pins that a named strand whose pane is gone still skips the add.
// A skip saves, launches and moves nothing.
func addUnlessSkipsForADormantStrand(t *testing.T) {
	t.Parallel()
	e := newSharedServerEngine(t)
	orch := Strand{GUID: "orch-guid", Name: "tc:tslug:orch", PaneID: openPane(t, e, paneAbsent), Display: render.Display{Anchor: render.AnchorOwnWindow}}
	calls := recordTmuxCalls(t, e)
	if err := SaveState(e.stateDir(), &ReedState{Strands: []Strand{orch}}); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	// The seeded state carries no socket, session or pane-generation stamp.
	// Every load stamps them in memory, so a SaveState on the skip path would change these bytes.
	statePath := filepath.Join(e.stateDir(), reedStateFileName)
	stateBefore, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read state: %v", err)
	}

	got, skipped, err := e.AddStrandUnless(AddSpec{NameOverride: "claude", Display: render.Display{Anchor: render.AnchorOwnWindow, Focus: true}}, "orch")
	if err != nil {
		t.Fatalf("AddStrandUnless: %v", err)
	}
	if !skipped || !reflect.DeepEqual(got, orch) {
		t.Errorf("AddStrandUnless = (%+v, %v), want (%+v, true)", got, skipped, orch)
	}
	for _, verb := range calls.Sequence() {
		if verb == "new-window" || verb == "select-layout" || verb == "select-pane" || verb == "kill-pane" {
			t.Errorf("tmux %s issued by a skipped add", verb)
		}
	}
	stateAfter, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read state: %v", err)
	}
	if string(stateAfter) != string(stateBefore) {
		t.Errorf("persisted state after skip = %s, want unchanged %s", stateAfter, stateBefore)
	}
}

// addReclaimsADeadHoldersName pins that an add reclaims a name held by a dead holder.
// The add removes a dead, visible, childless, unpaused holder of the exact asked-for name before naming.
// Every other holder stays in place.
// The holder is an own-window strand named tc:tslug:fix.
// The new strand is added hidden, so nothing launches.
// The pane's age is a stub: the real launch grace is far longer than a test may wait.
func addReclaimsADeadHoldersName(t *testing.T) {
	t.Parallel()

	const holderGUID = "holder-guid"
	const fixName = "tc:tslug:fix"
	ownWindowDisplayed := render.Display{Anchor: render.AnchorOwnWindow}
	hidden := render.Display{Anchor: render.AnchorHidden}

	tests := []struct {
		name           string
		holderName     string
		holderDisplay  render.Display
		pane           paneKind
		withChild      bool
		age            time.Duration
		paused         bool
		spec           AddSpec
		wantName       string
		wantErr        string
		wantHeld       bool
		wantPaneKilled bool
	}{
		{
			name: "RoleAddReclaimsAHolderWhosePaneIsAbsent", holderName: fixName, holderDisplay: ownWindowDisplayed, pane: paneAbsent,
			spec: hiddenSpec("fix", ""), wantName: fixName,
		},
		{
			name: "ExplicitNameReclaimsAHolderWhosePaneIsAbsent", holderName: fixName, holderDisplay: ownWindowDisplayed, pane: paneAbsent,
			spec: hiddenSpec("", "fix"), wantName: fixName,
		},
		{
			name: "ShellOnlyHolderPastTheGraceIsReclaimedAndItsPaneKilled", holderName: fixName, holderDisplay: ownWindowDisplayed, pane: paneShellOnly,
			age: 31 * time.Second, spec: hiddenSpec("fix", ""), wantName: fixName, wantPaneKilled: true,
		},
		{
			name: "LiveHolderKeepsTheNameForARoleAdd", holderName: fixName, holderDisplay: ownWindowDisplayed, pane: paneEngine,
			age: 31 * time.Second, spec: hiddenSpec("fix", ""), wantName: "tc:tslug:fix-2", wantHeld: true,
		},
		{
			name: "LiveHolderRefusesAnExplicitName", holderName: fixName, holderDisplay: ownWindowDisplayed, pane: paneEngine,
			age: 31 * time.Second, spec: hiddenSpec("", "fix"), wantErr: "already held", wantHeld: true,
		},
		{
			name: "HiddenHolderKeepsTheName", holderName: fixName, holderDisplay: hidden, pane: paneNone,
			spec: hiddenSpec("fix", ""), wantName: "tc:tslug:fix-2", wantHeld: true,
		},
		{
			name: "ShellOnlyHolderInsideTheGraceKeepsTheName", holderName: fixName, holderDisplay: ownWindowDisplayed, pane: paneShellOnly,
			age: 29 * time.Second, spec: hiddenSpec("fix", ""), wantName: "tc:tslug:fix-2", wantHeld: true,
		},
		{
			name: "PausedPairKeepsTheName", holderName: fixName, holderDisplay: ownWindowDisplayed, pane: paneAbsent, paused: true,
			spec: hiddenSpec("fix", ""), wantName: "tc:tslug:fix-2", wantHeld: true,
		},
		{
			name: "HolderWithAChildKeepsTheName", holderName: fixName, holderDisplay: ownWindowDisplayed, pane: paneAbsent, withChild: true,
			spec: hiddenSpec("fix", ""), wantName: "tc:tslug:fix-2", wantHeld: true,
		},
		{
			name: "NumberedHolderIsNotReclaimedByARoleAdd", holderName: "tc:tslug:fix-2", holderDisplay: ownWindowDisplayed, pane: paneAbsent,
			spec: hiddenSpec("fix", ""), wantName: fixName, wantHeld: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newSharedServerEngine(t)
			paneID := openPane(t, e, tt.pane)
			calls := recordTmuxCalls(t, e)
			e.paneAge = func(int) (time.Duration, bool) { return tt.age, true }
			if tt.paused {
				e.geom.PauseRecordPath = filepath.Join(t.TempDir(), pauserecord.RecordFileName)
				if _, err := pauserecord.Update(e.geom.PauseRecordPath, time.Now(), func(r *pauserecord.Record) error {
					r.Live = append(r.Live, pauserecord.Entry{Scope: pauserecord.ScopeHub, PausedAt: time.Now()})
					return nil
				}); err != nil {
					t.Fatalf("pauserecord.Update: %v", err)
				}
			}
			strands := []Strand{{GUID: holderGUID, Name: tt.holderName, PaneID: paneID, Display: tt.holderDisplay}}
			if tt.withChild {
				strands = append(strands, Strand{GUID: "child-guid", Name: "tc:tslug:child", Parent: holderGUID, Display: hidden})
			}
			if err := SaveState(e.stateDir(), &ReedState{Strands: strands}); err != nil {
				t.Fatalf("SaveState: %v", err)
			}

			got, err := e.AddStrand(tt.spec)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("AddStrand error = %v, want it to contain %q", err, tt.wantErr)
				}
			} else {
				if err != nil {
					t.Fatalf("AddStrand: %v", err)
				}
				if got.Name != tt.wantName {
					t.Errorf("added strand name = %q, want %q", got.Name, tt.wantName)
				}
			}

			loaded, err := LoadState(e.stateDir())
			if err != nil {
				t.Fatalf("LoadState: %v", err)
			}
			if _, held := strandByGUID(loaded.Strands, holderGUID); held != tt.wantHeld {
				t.Errorf("holder still in state = %v, want %v", held, tt.wantHeld)
			}
			var killed []string
			for _, argv := range calls.ArgvFor("kill-pane") {
				killed = append(killed, argv[len(argv)-1])
			}
			var wantKilled []string
			if tt.wantPaneKilled {
				wantKilled = []string{paneID}
			}
			if !slices.Equal(killed, wantKilled) {
				t.Errorf("kill-pane targets = %v, want %v", killed, wantKilled)
			}
		})
	}
}

// paneResolutionAdmitsOnlyThisSession pins that pane resolution admits only panes of this worktree's session.
// Sends and captures share that resolution.
// A pane id from another session on the shared server is a target send-keys accepts:
// without the check, one agent's input is typed into another agent's pane.
func paneResolutionAdmitsOnlyThisSession(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		strand          func(t *testing.T, e *Engine) Strand
		wantErrFragment string
	}{
		{
			name: "an own-window pane outside window 0 resolves",
			strand: func(t *testing.T, e *Engine) Strand {
				return ownWindowTestStrand("a", openDetachedPane(t, e))
			},
		},
		{
			name: "a pane of this session resolves",
			strand: func(t *testing.T, e *Engine) Strand {
				paneID := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", exactSessionWindowTarget(e.SessionName()), "#{pane_id}"))
				return Strand{GUID: "a", PaneID: paneID}
			},
		},
		{
			name: "a pane belonging to another session on the shared server is refused",
			strand: func(t *testing.T, e *Engine) Strand {
				return Strand{GUID: "a", PaneID: openSecondSessionPane(t, e)}
			},
			wantErrFragment: "not a pane of this worktree's session",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newSharedServerEngine(t)
			strand := tt.strand(t, e)
			st := &ReedState{Strands: []Strand{strand}}

			paneID, err := e.resolvePaneInThisSessionLocked(st, "a")
			if tt.wantErrFragment == "" {
				if err != nil {
					t.Fatalf("resolvePaneInThisSessionLocked() error = %v; want nil", err)
				}
				if paneID != strand.PaneID {
					t.Errorf("resolvePaneInThisSessionLocked() = %q; want %q", paneID, strand.PaneID)
				}
				return
			}
			if err == nil {
				t.Fatalf("resolvePaneInThisSessionLocked() = (%q, nil); want a refusal", paneID)
			}
			if !strings.Contains(err.Error(), tt.wantErrFragment) {
				t.Errorf("resolvePaneInThisSessionLocked() error = %v; want it to contain %q", err, tt.wantErrFragment)
			}
		})
	}
}

// removeSparesAPaneOutsideThisSession pins that the remove's kill-pane loop applies the session filter.
// A stale or hand-copied reed.json can record the pane of another session on the server.
// Without the filter, the remove kills that pane.
func removeSparesAPaneOutsideThisSession(t *testing.T) {
	t.Parallel()
	e := newSharedServerEngine(t)
	selvagePane := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", exactSessionWindowTarget(e.SessionName()), "#{pane_id}"))
	secondSessionPane := openSecondSessionPane(t, e)
	st := &ReedState{
		SelvagePaneID: selvagePane,
		Strands:       []Strand{{GUID: "copied", Name: "copied", PaneID: secondSessionPane, Display: render.Display{Anchor: render.AnchorOwnWindow}}},
	}
	if err := SaveState(e.stateDir(), st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}

	if _, err := e.RemoveStrand("copied", false); err != nil {
		t.Fatalf("RemoveStrand: %v", err)
	}

	got := strings.Fields(mustTmuxOutput(t, e, "display-message", "-p", "-t", secondSessionPane, "#{pane_dead} #{pane_id}"))
	if !slices.Equal(got, []string{"0", secondSessionPane}) {
		t.Errorf("second session's pane after the remove = %v, want it alive as {0 %s}", got, secondSessionPane)
	}
}

// removeSoleStrandThenAdd removes a session's sole non-hidden strand and adds another.
// The removal succeeds, persists zero strands and leaves both the session and the Selvage pane alive.
// Selvage is a permanent second pane, so killing the strand's pane is never the last pane destroyed on any backend.
// The empty-session branch of RemoveStrand is therefore not reached here.
// The strand added afterwards stays live across a reconciling Status.
func removeSoleStrandThenAdd(t *testing.T) {
	t.Parallel()
	e := newColdScratchEngine(t)
	// Registered after the engine's own cleanups, so it runs before them.
	t.Cleanup(func() {
		// Best-effort: the server may already be gone.
		_, _ = e.Down()

		// Reed removes the socket file of the server it tore down;
		// the engine's kill-server cleanup runs after this and would hide a missed removal, so the check sits here.
		if runtime.GOOS != "windows" {
			if _, err := os.Lstat(filepath.Join(socketDirFromEnv(), e.Socket())); err == nil {
				t.Errorf("socket file for key %q remains after Down, want it removed", e.Socket())
			}
		}
	})

	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}

	// Selvage is booted as part of Up, before any strand exists.
	// Its id is captured so the post-remove assertions can confirm that this pane, not merely some pane, survived.
	upSt, err := LoadState(e.stateDir())
	if err != nil || upSt == nil || upSt.SelvagePaneID == "" {
		t.Fatalf("LoadState after Up = (%+v, %v), want a persisted SelvagePaneID", upSt, err)
	}
	selvagePaneID := upSt.SelvagePaneID

	// One non-hidden strand, anchored so it is realized into a live pane at add time.
	// Its command is long-lived, so the strand is still running when removed.
	strand, err := e.AddStrand(AddSpec{
		Cmd:     "sleep 300",
		Display: render.Display{Anchor: render.AnchorOwnWindow},
	})
	if err != nil {
		t.Fatalf("AddStrand: %v", err)
	}

	removed, err := e.RemoveStrand(strand.GUID, false)
	if err != nil {
		t.Fatalf("RemoveStrand(sole strand) = %v, want nil error (Selvage keeps the session alive, so emptying the strand table is never a last-pane-destroy)", err)
	}
	if len(removed.Strands) != 1 || removed.Strands[0].GUID != strand.GUID {
		t.Fatalf("RemoveStrand.Removed.Strands = %+v, want exactly guid %q", removed.Strands, strand.GUID)
	}

	// Persistence is the guard against a removed strand reappearing on resume.
	// removeStrandLocked prunes st.Strands in memory only.
	// So this must reload from disk, not trust the in-memory Removed result above.
	waitUntil(t, 5*time.Second, "persisted reed.json never reflected the emptied strand table", func() bool {
		st, err := LoadState(e.stateDir())
		return err == nil && st != nil && len(st.Strands) == 0
	})

	// The session, and Selvage specifically, must still be alive with zero strands tracked.
	up, err := e.tmux.hasSession(e.SessionName())
	if err != nil || !up {
		t.Fatalf("hasSession after removing the sole strand = (%v, %v), want (true, nil) — Selvage must keep the session alive", up, err)
	}
	live, err := e.tmux.listPanes(exactSessionWindowTarget(e.SessionName()))
	if err != nil {
		t.Fatalf("listPanes after removing the sole strand: %v", err)
	}
	selvageFound := false
	for _, p := range live {
		if p.ID == selvagePaneID {
			selvageFound = true
			if p.Dead {
				t.Errorf("Selvage pane %s reports Dead = true after removing the sole strand, want it alive", selvagePaneID)
			}
		}
	}
	if !selvageFound {
		t.Fatalf("Selvage pane %s missing from live panes %+v after removing the sole strand", selvagePaneID, live)
	}

	added, err := e.AddStrand(AddSpec{Cmd: "sleep 300", Display: render.Display{Anchor: render.AnchorOwnWindow}})
	if err != nil {
		t.Fatalf("AddStrand after removing the sole strand: %v", err)
	}
	if status := strandStatusOf(t, e, added.GUID); !status.Live {
		t.Errorf("Status of the strand added after the removal = %+v, want it live", status)
	}
}

// panesOfSession returns the id of every pane in e's session, in any window, as tmux lists them.
func panesOfSession(t *testing.T, e *Engine) []string {
	t.Helper()
	return strings.Fields(mustTmuxOutput(t, e, "list-panes", "-s", "-t", exactSessionTarget(e.SessionName()), "-F", "#{pane_id}"))
}

// launchableEngine returns an engine on the shared server whose launches type into real panes.
// Those launches have no pane-binary prelude and no memory-capped scope.
func launchableEngine(t *testing.T) *Engine {
	t.Helper()
	e := newSharedServerEngine(t)
	e.executablePath = func() (string, error) { return "", errors.New("no executable") }
	e.capMemory = func(int, string, int64) (string, error) { return "", nil }
	return e
}

// launchReapsUntrackedPanes pins the reap of untracked panes at a launch.
// A launch reconciles before it opens the window.
// An untracked pane beside an alive Selvage is reaped.
// The Selvage alone authorizes the reap, with no strand bound to a present pane.
func launchReapsUntrackedPanes(t *testing.T) {
	t.Parallel()
	e := launchableEngine(t)
	selvagePane := firstPaneOf(t, e)
	untrackedPane := splitPane(t, e, selvagePane, foregroundPaneCommand)
	calls := recordTmuxCalls(t, e)

	st := &ReedState{SelvagePaneID: selvagePane, Strands: []Strand{{GUID: "new", Display: render.Display{Anchor: render.AnchorOwnWindow}}}}
	s := &st.Strands[0]
	if err := e.launchStrandLocked(st, s, "true"); err != nil {
		t.Fatalf("launchStrandLocked: %v", err)
	}

	verbs := calls.Sequence()
	killIndex, newWindowIndex := slices.Index(verbs, "kill-pane"), slices.Index(verbs, "new-window")
	if killIndex == -1 || newWindowIndex == -1 || killIndex > newWindowIndex {
		t.Errorf("verbs %v: want a kill-pane before the new-window", verbs)
	}
	if got, want := calls.ArgvFor("kill-pane"), [][]string{{"kill-pane", "-t", untrackedPane}}; !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("kill-pane calls = %v, want %v: only the untracked pane is reaped", got, want)
	}
	panes := panesOfSession(t, e)
	if slices.Contains(panes, untrackedPane) {
		t.Errorf("session panes %v still hold the untracked pane %s, want it gone", panes, untrackedPane)
	}
	if !slices.Contains(panes, selvagePane) {
		t.Errorf("session panes %v lost the Selvage pane %s", panes, selvagePane)
	}
	if !slices.Contains(panes, s.PaneID) || s.PaneID == selvagePane {
		t.Errorf("strand PaneID = %q, want a new pane among %v", s.PaneID, panes)
	}
	if got, want := paneField(t, e, s.PaneID, "#{window_id}"), paneField(t, e, selvagePane, "#{window_id}"); got == want {
		t.Errorf("strand pane is in window %s, want a window of its own beside the shell window %s", got, want)
	}
}

// launchWithNothingToReapKillsNothing pins two things.
// First, when reconcile reaps nothing, launchStrandLocked issues no kill-pane.
// Second, it creates the strand's window only after the pane listing.
// The fixture has nothing to reap: an alive Selvage plus a strand bound to a present pane in a window of its own.
func launchWithNothingToReapKillsNothing(t *testing.T) {
	t.Parallel()
	e := launchableEngine(t)
	selvagePane := firstPaneOf(t, e)
	_, boundPane := openPaneWindow(t, e, foregroundPaneCommand)
	calls := recordTmuxCalls(t, e)

	own := render.Display{Anchor: render.AnchorOwnWindow}
	st := &ReedState{SelvagePaneID: selvagePane, Strands: []Strand{{GUID: "bound", PaneID: boundPane, Display: own}, {GUID: "new", Display: own}}}
	if err := e.launchStrandLocked(st, &st.Strands[1], "true"); err != nil {
		t.Fatalf("launchStrandLocked: %v", err)
	}

	verbs := calls.Sequence()
	if slices.Contains(verbs, "kill-pane") {
		t.Errorf("verbs %v: want no kill-pane when nothing is reaped", verbs)
	}
	if newWindowIndex := slices.Index(verbs, "new-window"); newWindowIndex <= 1 || verbs[0] != sessionListVerb || verbs[1] != "list-panes" {
		t.Errorf("verbs %v: want the window resolution, then the pane listing, to precede new-window", verbs)
	}
	panes := panesOfSession(t, e)
	for _, kept := range []string{selvagePane, boundPane} {
		if !slices.Contains(panes, kept) {
			t.Errorf("session panes %v lost pane %s, want nothing reaped", panes, kept)
		}
	}
}

// statusReportsOnePaneLiveForOneOwner pins that no strand reads live on another owner's pane.
// Status reads the loaded table and cross-references it against the session's real panes.
// It does not touch the render path.
// The load repairs such a binding by clearing it, which reports the strand not live.
// Without the repair, status reports live against someone else's pane, a false-healthy result.
// The recorded generation is the live session's.
// So the generation guard adopts the bindings, and only the repair can clear one.
func statusReportsOnePaneLiveForOneOwner(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		// strandPanes names the pane each strand claims, in table order: "selvage" or "first".
		// The strands are named "first" and "second".
		strandPanes []string
		wantLive    []bool
	}{
		{"a strand bound to Selvage's own pane is not reported live on it", []string{"selvage"}, []bool{false}},
		{"of two strands claiming one pane, only the first owner is reported live", []string{"first", "first"}, []bool{true, false}},
		{"a table with no conflict is left alone", []string{"first"}, []bool{true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newSharedServerEngine(t)
			selvagePane := firstPaneOf(t, e)
			panes := map[string]string{"selvage": selvagePane, "first": splitPane(t, e, selvagePane, foregroundPaneCommand)}
			generation := strings.Fields(paneField(t, e, exactSessionWindowTarget(e.SessionName()), "#{session_id} #{pid} #{session_created}"))
			if len(generation) != 3 {
				t.Fatalf("tmux answered %v for the session generation, want an id, a server pid and a creation time", generation)
			}

			st := &ReedState{
				SelvagePaneID:  selvagePane,
				PaneGeneration: PaneGeneration{SessionName: e.SessionName(), TmuxSessionID: generation[0], ServerPID: generation[1], Created: generation[2]},
			}
			names := []string{"first", "second"}
			for i, owner := range tt.strandPanes {
				st.Strands = append(st.Strands, Strand{GUID: names[i], Name: names[i], PaneID: panes[owner], LymBin: "/opt/lym/bin/lym-" + names[i]})
			}
			if err := SaveState(e.stateDir(), st); err != nil {
				t.Fatalf("SaveState: %v", err)
			}

			result, err := e.Status()
			if err != nil {
				t.Fatalf("Status: %v", err)
			}
			if len(result.Strands) != len(tt.wantLive) {
				t.Fatalf("Status reported %d strands; want %d", len(result.Strands), len(tt.wantLive))
			}
			for i, want := range tt.wantLive {
				got := result.Strands[i]
				if wantBin := "/opt/lym/bin/lym-" + got.Name; got.LymBin != wantBin {
					t.Errorf("Status strand %q LymBin = %q; want the recorded %q", got.GUID, got.LymBin, wantBin)
				}
				if got.Live != want {
					t.Errorf("Status strand %q live = %v on pane %q; want %v, since a pane has exactly one owner", got.GUID, got.Live, got.PaneID, want)
				}
			}
		})
	}
}

// launchScriptRunsInThePaneShellScope adds a strand whose command writes a marker file.
// It checks the script's content and the command's effect, never pane text.
// It also checks that LYM_BIN and PATH still carry the prelude's values in the pane shell after the command returned.
func launchScriptRunsInThePaneShellScope(t *testing.T) {
	t.Parallel()
	e := newColdScratchEngine(t)

	work := t.TempDir()
	fakeExe := filepath.Join(work, "fakebin", "lym")
	e.executablePath = func() (string, error) { return fakeExe, nil }

	sh := shell.ForGOOS()
	q := shell.Posix()
	marker := filepath.Join(work, "marker.txt")
	cmd := "printf '%s\\n' launched > " + q.Quote(marker)

	strand, err := e.AddStrand(AddSpec{
		Cmd:          cmd,
		NameOverride: "launch-script-strand",
		Display:      render.Display{Anchor: render.AnchorOwnWindow},
	})
	if err != nil {
		t.Fatalf("AddStrand: %v", err)
	}

	waitUntil(t, 10*time.Second, "strand command never wrote its marker", func() bool {
		return strings.TrimSpace(readOrEmpty(marker)) == "launched"
	})

	scriptPath := launchScriptPath(sh, launchScriptDirOf(t, e), strand.GUID)
	got, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("read launch script %q: %v", scriptPath, err)
	}
	line, _ := composePaneLaunchLine(sh, e.executablePath, cmd, strand.GUID, strand.Name, e.geom.ParentName)
	if want := line + "\n"; string(got) != want {
		t.Errorf("launch script = %q, want %q", got, want)
	}

	probe := filepath.Join(work, "probe.txt")
	probeCmd := "printf '%s\\n%s\\n' \"$LYM_BIN\" \"${PATH%%:*}\" > " + q.Quote(probe)
	if err := e.tmux.run("send-keys", "-t", strand.PaneID, "-l", sendKeysLiteralArg(probeCmd)); err != nil {
		t.Fatalf("send probe: %v", err)
	}
	if err := e.tmux.run("send-keys", "-t", strand.PaneID, "Enter"); err != nil {
		t.Fatalf("send Enter: %v", err)
	}
	waitUntil(t, 10*time.Second, "probe never wrote its output", func() bool {
		return strings.Count(readOrEmpty(probe), "\n") >= 2
	})
	lines := strings.Split(strings.TrimRight(readOrEmpty(probe), "\n"), "\n")
	if lines[0] != fakeExe {
		t.Errorf("LYM_BIN in pane = %q, want %q", lines[0], fakeExe)
	}
	if lines[1] != filepath.Dir(fakeExe) {
		t.Errorf("first PATH entry in pane = %q, want %q", lines[1], filepath.Dir(fakeExe))
	}

	if _, err := e.Down(); err != nil {
		t.Fatalf("Down: %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.stateDir(), reedStateFileName)); !os.IsNotExist(err) {
		t.Errorf("reed.json after Down: stat err = %v, want not-exist", err)
	}
	if _, err := os.Stat(launchScriptDirOf(t, e)); !os.IsNotExist(err) {
		t.Errorf("launch dir after Down: stat err = %v, want not-exist", err)
	}
}

// addEnvProbeStrand adds a role strand whose command writes $LYM_STRAND_NAME and $LYM_PARENT to a file.
// It returns the strand and the path of that file.
func addEnvProbeStrand(t *testing.T, e *Engine, role string) (Strand, string) {
	t.Helper()
	e.executablePath = func() (string, error) { return filepath.Join(t.TempDir(), "lym"), nil }

	probe := filepath.Join(t.TempDir(), "env.txt")
	cmd := "printf '%s\\n%s\\n' \"$LYM_STRAND_NAME\" \"$LYM_PARENT\" > " + shell.Posix().Quote(probe)
	strand, err := e.AddStrand(AddSpec{Role: role, Cmd: cmd, Display: render.Display{Anchor: render.AnchorOwnWindow}})
	if err != nil {
		t.Fatalf("AddStrand: %v", err)
	}
	return strand, probe
}

// paneTitle returns the title list-panes reports for paneID.
func paneTitle(t *testing.T, e *Engine, paneID string) string {
	t.Helper()
	live, err := e.tmux.listPanes(exactSessionWindowTarget(e.SessionName()))
	if err != nil {
		t.Fatalf("listPanes: %v", err)
	}
	for _, p := range live {
		if p.ID == paneID {
			return p.Title
		}
	}
	t.Fatalf("pane %s not in list-panes %+v", paneID, live)
	return ""
}

// strandNameReachesTitleAndEnv adds a task-worktree role strand to one cold session.
// It checks that the pane title carries the name with the title reset by the pane's program switched off,
// and that the pane's shell sees the name and its parent's name in its environment.
// The title is a display mirror, so it is read back through list-panes and resolves nothing.
func strandNameReachesTitleAndEnv(t *testing.T) {
	t.Parallel()
	e := newColdScratchEngine(t)
	e.geom.ParentName = "tc:tslug:orch"

	strand, probe := addEnvProbeStrand(t, e, "worker")

	const want = "tc:tslug:worker"
	if strand.Name != want {
		t.Errorf("strand name = %q, want %q", strand.Name, want)
	}
	if got := paneTitle(t, e, strand.PaneID); got != want {
		t.Errorf("pane title = %q, want %q", got, want)
	}

	// Spawn skips the allow-set-title option on a tmux older than 3.5, so the check applies only where the option exists.
	out, err := e.tmux.output("show-options", "-p", "-v", "-t", strand.PaneID, "allow-set-title")
	switch {
	case err != nil && strings.Contains(err.Error(), "invalid option"):
		t.Logf("tmux has no allow-set-title option, skipping its check: %v", err)
	case err != nil:
		t.Fatalf("show-options: %v", err)
	case strings.TrimSpace(out) != "off":
		t.Errorf("allow-set-title = %q, want off", strings.TrimSpace(out))
	}

	waitUntil(t, 10*time.Second, "strand command never wrote its env probe", func() bool {
		return strings.Count(readOrEmpty(probe), "\n") >= 2
	})
	lines := strings.Split(strings.TrimRight(readOrEmpty(probe), "\n"), "\n")
	if lines[0] != want {
		t.Errorf("LYM_STRAND_NAME in pane = %q, want %q", lines[0], want)
	}
	if lines[1] != "tc:tslug:orch" {
		t.Errorf("LYM_PARENT in pane = %q, want %q", lines[1], "tc:tslug:orch")
	}
}

// strandPaneRunsInACappedScope pins that a strand's pane runs in a scope held to the template's memory cap.
func strandPaneRunsInACappedScope(t *testing.T) {
	t.Parallel()
	if !proc.MemoryCapCoversTree() {
		t.Skip("this host has no systemd user manager that caps a scope's memory")
	}
	e := newColdScratchEngine(t)

	s, err := e.AddStrand(AddSpec{NameOverride: "capped", Provider: "claude", Display: render.Display{Anchor: render.AnchorOwnWindow}})
	if err != nil {
		t.Fatalf("AddStrand = %v, want nil", err)
	}
	status, err := e.Status()
	if err != nil {
		t.Fatalf("Status = %v, want nil", err)
	}
	pid := 0
	for _, st := range status.Strands {
		if st.GUID == s.GUID {
			pid = st.PanePID
		}
	}
	if pid <= 0 {
		t.Fatalf("Status lists no live pane pid for the added strand: %+v", status.Strands)
	}
	listing, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cgroup")
	if err != nil {
		t.Fatal(err)
	}
	cgroup, found := "", false
	for _, line := range strings.Split(string(listing), "\n") {
		if cgroup, found = strings.CutPrefix(line, "0::"); found {
			break
		}
	}
	if !found {
		t.Fatalf("the pane shell's cgroup listing %q holds no cgroup v2 line", listing)
	}
	held, err := os.ReadFile(filepath.Join("/sys/fs/cgroup", cgroup, "memory.max"))
	want := strconv.Itoa(8192 << 20)
	if got := strings.TrimSpace(string(held)); err != nil || got != want {
		t.Errorf("memory.max of the pane's cgroup %s = %q, %v; want %s", cgroup, got, err, want)
	}
}

// waitForCapture polls guid's pane until pred accepts its screen, and returns that screen.
func waitForCapture(t *testing.T, e *Engine, guid string, pred func(screen string) bool) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		screen, err := e.CapturePane(guid)
		if err != nil {
			t.Fatalf("CapturePane: %v", err)
		}
		if pred(screen) {
			return screen
		}
		if time.Now().After(deadline) {
			t.Fatalf("pane screen never satisfied the wait; last screen:\n%s", screen)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// pasteSubmitDeliversText drives PasteSubmit against a pane running cat.
// The text and the Enter arrive, a long line pastes whole, no lym-inject buffer outlives the paste,
// and the operator's own paste buffer stays on top of the default stack.
func pasteSubmitDeliversText(t *testing.T) {
	t.Parallel()
	e := newIntegrationEngine(t, "off")
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	strand, err := e.AddStrand(AddSpec{Cmd: "cat", Display: render.Display{Anchor: render.AnchorOwnWindow}})
	if err != nil {
		t.Fatalf("AddStrand: %v", err)
	}
	if err := e.tmux.run("set-buffer", "operator-buffer"); err != nil {
		t.Fatalf("set-buffer: %v", err)
	}

	if err := e.PasteSubmit(strand.GUID, "submitted line", true); err != nil {
		t.Fatalf("PasteSubmit(submit): %v", err)
	}
	// cat echoes the submitted line once typed and once more on its own output, so the Enter shows as two copies.
	waitForCapture(t, e, strand.GUID, func(screen string) bool {
		return strings.Count(screen, "submitted line") >= 2
	})

	if err := e.PasteSubmit(strand.GUID, "draft only", false); err != nil {
		t.Fatalf("PasteSubmit(no submit): %v", err)
	}
	screen := waitForCapture(t, e, strand.GUID, func(screen string) bool {
		return strings.Contains(screen, "draft only")
	})
	if strings.Count(screen, "draft only") != 1 {
		t.Errorf("screen shows %d copies of the unsubmitted text, want 1:\n%s", strings.Count(screen, "draft only"), screen)
	}

	// A long line, dash-leading and semicolon-ending, goes whole through standard input.
	// The pane's terminal is made non-canonical because a canonical tty line holds at most 4095 bytes.
	sinkFile := filepath.Join(t.TempDir(), "long-paste.txt")
	// The own-window launch returns before the pane's shell runs the command,
	// so the sink signals once stty has taken effect.
	readyFile := filepath.Join(t.TempDir(), "sink-ready")
	sink, err := e.AddStrand(AddSpec{Cmd: "stty -icanon -echo; touch " + readyFile + "; cat > " + sinkFile, Display: render.Display{Anchor: render.AnchorOwnWindow}})
	if err != nil {
		t.Fatalf("AddStrand(sink): %v", err)
	}
	waitUntil(t, 10*time.Second, "the sink never signalled that stty ran", func() bool {
		_, err := os.Stat(readyFile)
		return err == nil
	})
	longText := "-" + strings.Repeat("x", 70000) + ";"
	if err := e.PasteSubmit(sink.GUID, longText, false); err != nil {
		t.Fatalf("PasteSubmit(long): %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if info, err := os.Stat(sinkFile); err == nil && info.Size() >= int64(len(longText)) {
			break
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	got, err := os.ReadFile(sinkFile)
	if err != nil {
		t.Fatalf("read the sink file: %v", err)
	}
	if string(got) != longText {
		t.Errorf("sink file holds %d bytes, want the %d-byte long paste verbatim", len(got), len(longText))
	}

	buffers := mustTmuxOutput(t, e, "list-buffers", "-F", "#{buffer_name}")
	if strings.Contains(buffers, "lym-inject-") {
		t.Errorf("list-buffers = %q, want no lym-inject- buffer left behind", buffers)
	}
	top := strings.TrimSpace(mustTmuxOutput(t, e, "show-buffer"))
	if top != "operator-buffer" {
		t.Errorf("top of the default buffer stack = %q, want the operator's own buffer", top)
	}
}

// endSessionByNameKills pins which kills endSessionByNameVia issues.
// The steps run in order on one server holding two sessions, so they do not run in parallel.
// An absent session gets no kill.
// An exact-match kill-session runs alone while sibling sessions remain.
// Kill-server runs after the last session, and the server's socket file is gone then.
// A server that is no longer running reads as an absent session.
func endSessionByNameKills(t *testing.T) {
	t.Parallel()
	e := newIntegrationEngine(t, "off")
	startSessionNamed(t, e, "pair")
	startSessionNamed(t, e, "other")
	calls := recordTmuxCalls(t, e)
	// end ends the named session and returns whether it did, with the kills that call issued.
	end := func(t *testing.T, name string) (ended bool, killSessions, killServers int) {
		t.Helper()
		sessionsBefore, serversBefore := calls.Count("kill-session"), calls.Count("kill-server")
		ended, err := endSessionByNameVia(e.tmux, e.socketProcesses, "", e.Socket(), name, e.geom.LogsDir)
		if err != nil {
			t.Fatalf("endSessionByNameVia(%q) error: %v", name, err)
		}
		return ended, calls.Count("kill-session") - sessionsBefore, calls.Count("kill-server") - serversBefore
	}
	assertEnd := func(t *testing.T, name string, wantEnded bool, wantKillSessions, wantKillServers int) {
		t.Helper()
		ended, killSessions, killServers := end(t, name)
		if ended != wantEnded {
			t.Fatalf("endSessionByNameVia(%q) = %v, want %v", name, ended, wantEnded)
		}
		if killSessions != wantKillSessions {
			t.Errorf("kill-session calls = %d, want %d: %v", killSessions, wantKillSessions, calls.Sequence())
		}
		if killServers != wantKillServers {
			t.Errorf("kill-server calls = %d, want %d: %v", killServers, wantKillServers, calls.Sequence())
		}
		if wantKillSessions > 0 {
			if argv := calls.LastArgv("kill-session"); !slices.Equal(argv, []string{"kill-session", "-t", "=" + name}) {
				t.Errorf("kill-session argv = %v, want exact-match target =%s", argv, name)
			}
		}
	}
	remainingSessions := func(t *testing.T) []string {
		t.Helper()
		got := strings.Fields(mustTmuxOutput(t, e, "list-sessions", "-F", "#{session_name}"))
		slices.Sort(got)
		return got
	}

	t.Run("AbsentSessionGetsNoKill", func(t *testing.T) {
		assertEnd(t, "ghost", false, 0, 0)
		if got, want := remainingSessions(t), []string{"other", "pair"}; !slices.Equal(got, want) {
			t.Errorf("sessions after the end = %v, want %v", got, want)
		}
	})

	t.Run("SiblingsRemainKeepsServer", func(t *testing.T) {
		assertEnd(t, "pair", true, 1, 0)
		if got, want := remainingSessions(t), []string{"other"}; !slices.Equal(got, want) {
			t.Errorf("sessions after the end = %v, want %v", got, want)
		}
	})

	t.Run("LastSessionKillsServer", func(t *testing.T) {
		assertEnd(t, "other", true, 1, 1)
		if _, err := os.Lstat(filepath.Join(socketDirFromEnv(), e.Socket())); !os.IsNotExist(err) {
			t.Errorf("socket file of %s after the last session ended: err = %v; want it removed", e.Socket(), err)
		}
	})

	t.Run("AServerThatIsNotRunningReadsAsAnAbsentSession", func(t *testing.T) {
		assertEnd(t, "other", false, 0, 0)
	})
}

// switchClientStepsInIDOrder pins that a switch steps the client it moves, across three sessions in id order.
// The step starts from that client's own session, whichever client attached last.
// A second client sits in the last session and stays there while the first steps through all three and wraps.
// An unknown client and a socket nothing listens on are errors.
func switchClientStepsInIDOrder(t *testing.T) {
	t.Parallel()
	e := newIntegrationEngine(t, "off")
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	// The booted session holds the lowest id; these two follow it.
	for _, name := range []string{"second", "third"} {
		if err := e.tmux.run("new-session", "-d", "-s", name); err != nil {
			t.Fatalf("new-session %s: %v", name, err)
		}
	}
	socketPath := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "#{socket_path}"))
	attached := attachOneClientPerSession(t, e, e.SessionName(), "third")
	mover, bystander := attached[0].client, attached[1].client
	sessionOf := func(client string) string {
		return strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-c", client, "#{session_name}"))
	}

	steps := []struct {
		next bool
		want string
	}{
		{true, "second"},
		{true, "third"},
		{true, filepath.Base(e.geom.WorktreeRoot)},
		{false, "third"},
	}
	for _, step := range steps {
		if err := SwitchClient(e.cfg.Tmux, socketPath, mover, step.next); err != nil {
			t.Fatalf("SwitchClient(%q, next=%v): %v", mover, step.next, err)
		}
		waitUntil(t, 5*time.Second, "the client never reached session "+step.want, func() bool {
			return sessionOf(mover) == step.want
		})
	}
	if got := sessionOf(bystander); got != "third" {
		t.Errorf("the other client is in session %q after the steps, want it left in third", got)
	}

	if err := SwitchClient(e.cfg.Tmux, socketPath, "/dev/pts/no-such-client", true); err == nil {
		t.Error("SwitchClient with an unknown client = nil error, want one")
	}
	if err := SwitchClient(e.cfg.Tmux, filepath.Join(t.TempDir(), "no-server.sock"), mover, true); err == nil {
		t.Error("SwitchClient on a socket nothing listens on = nil error, want one")
	}
}

// strandStatusOf returns the Status entry of guid, failing the test when it has none.
func strandStatusOf(t *testing.T, e *Engine, guid string) StrandStatus {
	t.Helper()
	status, err := e.Status()
	if err != nil {
		t.Fatalf("Status() = %v, want nil", err)
	}
	for _, s := range status.Strands {
		if s.GUID == guid {
			return s
		}
	}
	t.Fatalf("Status() strands = %+v, want an entry for %q", status.Strands, guid)
	return StrandStatus{}
}

// strandOpsOnOneSession runs the strand ops' steps in order on one cold session.
// Ending a strand's process holds its record under its GUID.
// Resume leaves a held strand down until it is relaunched or released.
// ReplaceStrand leaves the replacement in the replaced strand's slot and the other strands' panes untouched.
// Resume drops a finished strand, relaunches an unfinished one and refuses one whose required pane scope does not start.
// An add with an empty Cmd still leaves a live pane running the pane's own shell.
// Each step adds its own strands and leaves every one live except where it says otherwise,
// so the Resume counts of the later steps see no other non-live strand.
// The step that adds a strand with no command comes last: its shell-only pane reads as down once the launch grace ends.
func strandOpsOnOneSession(t *testing.T) {
	t.Parallel()
	e := newColdScratchEngine(t)
	display := render.Display{Anchor: render.AnchorOwnWindow}

	t.Run("EndedStrandStaysHeldAndDownThroughResumeThenRelaunchesUnderTheSameGUID", func(t *testing.T) {
		strand, err := e.AddStrand(AddSpec{NameOverride: "held", Cmd: "sleep 600", Provider: "claude", Display: display})
		if err != nil {
			t.Fatalf("AddStrand = %v, want nil", err)
		}

		if err := e.EndStrandProcess(strand.GUID); err != nil {
			t.Fatalf("EndStrandProcess = %v, want nil", err)
		}
		ended, ok := stateStrand(t, e, strand.GUID)
		if !ok || !ended.Held || ended.PaneID != "" || ended.Cmd != "sleep 600" {
			t.Errorf("record after EndStrandProcess = (%+v, %v), want it kept, held, unbound and with its command", ended, ok)
		}
		if status := strandStatusOf(t, e, strand.GUID); status.Live || !status.Held {
			t.Errorf("Status after EndStrandProcess = %+v, want not live and held", status)
		}

		result, err := e.Resume()
		if err != nil {
			t.Fatalf("Resume = %v, want nil", err)
		}
		if result.Resumed != 0 || len(result.Held) != 1 {
			t.Errorf("Resume result = %+v, want nothing resumed and the held strand reported", result)
		}
		if after, ok := stateStrand(t, e, strand.GUID); !ok || !after.Held || after.PaneID != "" {
			t.Errorf("record after Resume = (%+v, %v), want it still held and down", after, ok)
		}

		spec := RelaunchSpec{Cmd: "sleep 601", ResumeCmd: "sleep 602", SessionID: "session-2"}
		if err := e.RelaunchStrand(strand.GUID, spec); err != nil {
			t.Fatalf("RelaunchStrand = %v, want nil", err)
		}
		relaunched, ok := stateStrand(t, e, strand.GUID)
		if !ok || relaunched.Held || relaunched.PaneID == "" {
			t.Fatalf("record after RelaunchStrand = (%+v, %v), want it present, released and bound to a pane", relaunched, ok)
		}
		if relaunched.Cmd != spec.Cmd || relaunched.ResumeCmd != spec.ResumeCmd || relaunched.SessionID != spec.SessionID {
			t.Errorf("record commands after RelaunchStrand = (%q, %q, %q), want %+v",
				relaunched.Cmd, relaunched.ResumeCmd, relaunched.SessionID, spec)
		}
		if status := strandStatusOf(t, e, strand.GUID); !status.Live || status.Held {
			t.Errorf("Status after RelaunchStrand = %+v, want live and not held", status)
		}
	})

	t.Run("ReleasedStrandIsRelaunchedByResume", func(t *testing.T) {
		strand, err := e.AddStrand(AddSpec{NameOverride: "released", Cmd: "sleep 600", Display: display})
		if err != nil {
			t.Fatalf("AddStrand = %v, want nil", err)
		}
		if err := e.EndStrandProcess(strand.GUID); err != nil {
			t.Fatalf("EndStrandProcess = %v, want nil", err)
		}
		if err := e.ReleaseStrandHold(strand.GUID); err != nil {
			t.Fatalf("ReleaseStrandHold = %v, want nil", err)
		}

		result, err := e.Resume()
		if err != nil {
			t.Fatalf("Resume = %v, want nil", err)
		}
		if result.Resumed != 1 {
			t.Errorf("Resume result = %+v, want Resumed 1", result)
		}
		if after, ok := stateStrand(t, e, strand.GUID); !ok || after.PaneID == "" || after.Held {
			t.Errorf("record after Resume = (%+v, %v), want it released and bound to a relaunched pane", after, ok)
		}
	})

	t.Run("ReplaceKeepsTheSlotAndLeavesTheOtherPanesUntouched", func(t *testing.T) {
		var added []Strand
		for _, name := range []string{"top", "middle", "bottom"} {
			s, err := e.AddStrand(AddSpec{NameOverride: name, Cmd: "sleep 600", Provider: "claude", Display: display})
			if err != nil {
				t.Fatalf("AddStrand(%q) = %v, want nil", name, err)
			}
			added = append(added, s)
		}
		before, err := LoadState(e.stateDir())
		if err != nil || before == nil {
			t.Fatalf("LoadState = (%+v, %v), want a readable state", before, err)
		}
		slot := strandIndex(before.Strands, added[0].GUID)
		middle, _ := strandByGUID(before.Strands, added[1].GUID)
		bottom, _ := strandByGUID(before.Strands, added[2].GUID)

		replacement, err := e.ReplaceStrand(added[0].GUID, AddSpec{
			NameOverride: "top",
			Cmd:          "sleep 600",
			Provider:     "codex",
			Display:      display,
		})
		if err != nil {
			t.Fatalf("ReplaceStrand = %v, want nil", err)
		}
		if replacement.Provider != "codex" || replacement.GUID == added[0].GUID {
			t.Fatalf("replacement = %+v, want a codex strand under a new guid, not %q", replacement, added[0].GUID)
		}

		after, err := LoadState(e.stateDir())
		if err != nil || after == nil {
			t.Fatalf("LoadState after replace = (%+v, %v), want a readable state", after, err)
		}
		if len(after.Strands) != len(before.Strands) || strandIndex(after.Strands, replacement.GUID) != slot {
			t.Errorf("strands after replace = %+v, want the replacement in slot %d of %d", after.Strands, slot, len(before.Strands))
		}
		for _, kept := range []Strand{middle, bottom} {
			if now, ok := strandByGUID(after.Strands, kept.GUID); !ok || now.PaneID != kept.PaneID {
				t.Errorf("strand %q after replace = (%+v, %v), want its pane unmoved at %q", kept.GUID, now, ok, kept.PaneID)
			}
		}

		live, err := e.tmux.listWindowPanes(e.SessionName())
		if err != nil {
			t.Fatalf("listWindowPanes: %v", err)
		}
		var sawReplacement bool
		for _, p := range live {
			if p.PaneID == replacement.PaneID {
				sawReplacement = true
			}
			if p.PaneID == added[0].PaneID {
				t.Errorf("replaced strand's pane %s is still live", p.PaneID)
			}
		}
		if !sawReplacement {
			t.Errorf("replacement pane %s missing from live panes %+v", replacement.PaneID, live)
		}
	})

	t.Run("ResumeDropsAFinishedStrandAndRelaunchesAnUnfinishedOne", func(t *testing.T) {
		finishedPath := filepath.Join(t.TempDir(), "finished")
		if err := os.WriteFile(finishedPath, nil, 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		finished, err := e.AddStrand(AddSpec{NameOverride: "finished", Display: display, DoneWhen: []string{finishedPath}})
		if err != nil {
			t.Fatalf("AddStrand(finished) = %v, want nil", err)
		}
		// The strand that requires its pane's scope sits before the unfinished one, which must still launch after its refusal.
		// Its scope starts while it is added, and fails once it is resumed.
		// It stays refused and non-live afterwards, so no later step may count on a resume that launches nothing.
		realCapMemory := e.capMemory
		t.Cleanup(func() { e.capMemory = realCapMemory })
		e.capMemory = func(int, string, int64) (string, error) { return "", nil }
		required, err := e.AddStrand(AddSpec{NameOverride: "required", ScopeRequired: true, Display: display})
		if err != nil {
			t.Fatalf("AddStrand(required) = %v, want nil", err)
		}
		unfinished, err := e.AddStrand(AddSpec{NameOverride: "unfinished", Provider: "claude", CreelHooks: true, Display: display, DoneWhen: []string{filepath.Join(t.TempDir(), "never-written")}})
		if err != nil {
			t.Fatalf("AddStrand(unfinished) = %v, want nil", err)
		}
		e.capMemory = func(int, string, int64) (string, error) { return "", errors.New("the user manager is down") }
		for _, strand := range []Strand{finished, required, unfinished} {
			if err := e.tmux.run("kill-pane", "-t", strand.PaneID); err != nil {
				t.Fatalf("kill-pane %s: %v", strand.PaneID, err)
			}
		}

		e.SetRevival(func(guid, _ string) (string, bool, error) { return ": revived", guid == required.GUID, nil })
		t.Cleanup(func() { e.SetRevival(nil) })
		result, err := e.Resume()
		if !errors.Is(err, ErrPaneScopeRequired) {
			t.Fatalf("Resume = %v, want an error wrapping ErrPaneScopeRequired for the strand whose scope did not start", err)
		}
		if refused, ok := stateStrand(t, e, required.GUID); !ok || refused.PaneID != "" || !refused.ScopeRequired {
			t.Errorf("refused strand after Resume = (%+v, %v), want it kept, marked and bound to no pane", refused, ok)
		}
		if script := readLaunchScript(t, e, unfinished.GUID); !strings.Contains(script, ": revived") {
			t.Errorf("launch script after Resume = %q, want the line the revival rewrite answers", script)
		}
		if result.Dropped != 1 || result.Resumed != 1 {
			t.Errorf("Resume result = %+v, want Dropped 1 and Resumed 1", result)
		}
		if _, ok := stateStrand(t, e, finished.GUID); ok {
			t.Errorf("finished strand %q is still in state after Resume", finished.GUID)
		}
		relaunched, ok := stateStrand(t, e, unfinished.GUID)
		if !ok || relaunched.PaneID == "" {
			t.Errorf("unfinished strand after Resume = (%+v, %v), want it present with a live pane", relaunched, ok)
		}
		if relaunched.Provider != "claude" || !relaunched.CreelHooks {
			t.Errorf("relaunched strand = (Provider %q, CreelHooks %v), want claude and true kept", relaunched.Provider, relaunched.CreelHooks)
		}
	})

	t.Run("EmptyCmdLeavesALivePane", func(t *testing.T) {
		strand, err := e.AddStrand(AddSpec{Cmd: "", NameOverride: "empty-cmd-strand", Display: display})
		if err != nil {
			t.Fatalf("AddStrand(Cmd: \"\") = %v, want a nil error", err)
		}

		if status := strandStatusOf(t, e, strand.GUID); !status.Live {
			t.Errorf("added strand's Status() entry = %+v, want Live = true", status)
		}
	})
}

// statusWithoutASessionWrapsErrNoSession pins the answer for a worktree whose session is not there.
func statusWithoutASessionWrapsErrNoSession(t *testing.T) {
	t.Parallel()
	e := newSharedServerEngine(t)
	if err := e.tmux.run("kill-session", "-t", exactSessionTarget(e.SessionName())); err != nil {
		t.Fatalf("kill-session: %v", err)
	}

	_, err := e.Status()
	if err == nil {
		t.Fatal("Status on a worktree with no session = nil error, want a no-session error")
	}
	if !errors.Is(err, ErrNoSession) {
		t.Errorf("Status error = %v, want errors.Is(err, ErrNoSession)", err)
	}
	if want := `no reed session; run "lym reed up"`; !strings.Contains(err.Error(), want) {
		t.Errorf("Status error text = %q, want it to carry %q", err.Error(), want)
	}
}

// markRetiringRoundTrips pins the Retiring flag's round trip through the state file and Status.
func markRetiringRoundTrips(t *testing.T) {
	t.Parallel()
	e := newSharedServerEngine(t)
	selvagePane := firstPaneOf(t, e)
	strandPane := splitPane(t, e, selvagePane, foregroundPaneCommand)
	st := &ReedState{
		SelvagePaneID:  selvagePane,
		PaneGeneration: readSessionGeneration(t, e, e.SessionName()),
		Strands: []Strand{
			{GUID: "marked", Name: "marked", PaneID: strandPane},
			{GUID: "other", Name: "other"},
		},
	}
	if err := SaveState(e.stateDir(), st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}

	if err := e.MarkRetiring("marked", true); err != nil {
		t.Fatalf("MarkRetiring(true): %v", err)
	}
	loaded, err := LoadState(e.stateDir())
	if err != nil || loaded == nil {
		t.Fatalf("LoadState = %v, %v", loaded, err)
	}
	if !loaded.Strands[0].Retiring || loaded.Strands[1].Retiring {
		t.Fatalf("persisted Retiring = [%v %v]; want [true false]", loaded.Strands[0].Retiring, loaded.Strands[1].Retiring)
	}

	result, err := e.Status()
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if !result.Strands[0].Retiring || result.Strands[1].Retiring {
		t.Fatalf("Status Retiring = [%v %v]; want [true false]", result.Strands[0].Retiring, result.Strands[1].Retiring)
	}

	if err := e.MarkRetiring("marked", false); err != nil {
		t.Fatalf("MarkRetiring(false): %v", err)
	}
	loaded, err = LoadState(e.stateDir())
	if err != nil || loaded == nil {
		t.Fatalf("LoadState = %v, %v", loaded, err)
	}
	if loaded.Strands[0].Retiring {
		t.Fatal("Retiring still set after MarkRetiring(false)")
	}
}

// statusCarriesSegmentColors pins that Status carries each strand's resolved segment color.
// A strand recorded without a segment gets none.
func statusCarriesSegmentColors(t *testing.T) {
	t.Parallel()
	e := newSharedServerEngine(t)
	e.cfg.SegmentColors = map[string]string{"review": "orange"}
	selvagePane := firstPaneOf(t, e)
	strandPane := splitPane(t, e, selvagePane, foregroundPaneCommand)
	st := &ReedState{
		SelvagePaneID: selvagePane,
		Strands: []Strand{
			{GUID: "colored", Name: "colored", PaneID: strandPane, Segment: "review"},
			{GUID: "plain", Name: "plain"},
		},
	}
	if err := SaveState(e.stateDir(), st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}

	result, err := e.Status()
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if got := result.Strands[0].Color; got != segmentcolor.Orange {
		t.Errorf("Status color of the review strand = %q, want orange", got)
	}
	if got := result.Strands[1].Color; got != "" {
		t.Errorf("Status color of the strand without a segment = %q, want none", got)
	}
}

// newRepairEngine binds an engine to a fresh session on the shared server and persists one strand bound to a new pane.
// It returns the engine and the pane's id.
func newRepairEngine(t *testing.T) (*Engine, string) {
	t.Helper()
	e := newSharedServerEngine(t)
	paneID := strings.TrimSpace(mustTmuxOutput(t, e, "split-window", "-d", "-P", "-F", "#{pane_id}", "-t", exactSessionWindowTarget(e.SessionName())))
	if err := e.tmux.run("select-pane", "-t", paneID, "-T", repairStrandName); err != nil {
		t.Fatalf("select-pane -T: %v", err)
	}
	strand := repairStrand("g1", repairStrandName, paneID, "sess-1")
	if err := SaveState(e.stateDir(), &ReedState{Strands: []Strand{strand}}); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	return e, paneID
}

// repairNamesOnRealPanes pins what one repair pass does to a strand's real pane.
// A busy pane and a name without drift get no paste.
// A drifted session name gets one paste of the namer's rename text into an idle pane with no active operator.
// Once a client is attached to the pane and active, the next pass pastes nothing.
// The namer is a fake, since the provider's own session store is not tmux.
// The steps run in order on one session, so they do not run in parallel.
func repairNamesOnRealPanes(t *testing.T) {
	t.Parallel()
	e, paneID := newRepairEngine(t)
	fake := recordTmuxCalls(t, e)
	namer := &fakeNamer{drift: true, idle: true}
	namers := map[string]SessionNamer{"": namer}
	wantPastes := []string{"/rename " + repairStrandName}
	assertPastes := func(t *testing.T) {
		t.Helper()
		if got := fake.StdinFor("load-buffer"); !reflect.DeepEqual(got, wantPastes) {
			t.Errorf("pasted texts = %q, want %q", got, wantPastes)
		}
		if got := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", paneID, "#{pane_title}")); got != repairStrandName {
			t.Errorf("pane title = %q after the pass, want %q", got, repairStrandName)
		}
	}

	for _, tt := range []struct {
		name  string
		namer fakeNamer
	}{
		{"BusyPaneTypesNothing", fakeNamer{drift: true, idle: false}},
		{"NoDriftTypesNothing", fakeNamer{drift: false, idle: true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repaired, err := e.repairNames(map[string]SessionNamer{"": &tt.namer})
			if err != nil {
				t.Fatalf("repairNames: %v", err)
			}
			if repaired {
				t.Error("repairNames repaired = true, want false")
			}
			if got := fake.StdinFor("load-buffer"); len(got) != 0 {
				t.Errorf("pasted texts = %q, want none", got)
			}
		})
	}

	t.Run("RenamedOnIdlePane", func(t *testing.T) {
		repaired, err := e.repairNames(namers)
		if err != nil {
			t.Fatalf("repairNames: %v", err)
		}
		if !repaired {
			t.Error("repairNames repaired = false, want true")
		}
		if want := [][3]string{{"sess-1", e.geom.PaneCwd, repairStrandName}}; !reflect.DeepEqual(namer.queries, want) {
			t.Errorf("drift queries = %v, want %v", namer.queries, want)
		}
		assertPastes(t)
	})

	t.Run("ActiveOperatorTypesNothing", func(t *testing.T) {
		if err := e.tmux.run("select-pane", "-t", paneID); err != nil {
			t.Fatalf("select-pane: %v", err)
		}
		// A client active within the quiet window holds the rename; the window outlasts any slow test run.
		e.cfg.OperatorQuietS = 3600
		attachOneClientPerSession(t, e, e.SessionName())

		repaired, err := e.repairNames(namers)
		if err != nil {
			t.Fatalf("repairNames: %v", err)
		}
		if repaired {
			t.Error("repairNames repaired = true beside an active operator, want false")
		}
		assertPastes(t)
	})
}

// watchNamesWaitsFollowRepairs pins that waits climb to the ceiling while no pass repairs anything.
// After a pass that repairs a title, they return to the base wait.
func watchNamesWaitsFollowRepairs(t *testing.T) {
	t.Parallel()
	e, paneID := newRepairEngine(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var waits []time.Duration
	timing := nameRepairTiming{
		Base:    time.Second,
		Ceiling: 4 * time.Second,
		After: func(d time.Duration) <-chan time.Time {
			waits = append(waits, d)
			switch len(waits) {
			case 4:
				if err := e.tmux.run("select-pane", "-t", paneID, "-T", "claude"); err != nil {
					t.Errorf("select-pane -T: %v", err)
				}
			case 5:
				cancel()
				return nil
			}
			fired := make(chan time.Time, 1)
			fired <- time.Time{}
			return fired
		},
	}

	if err := e.watchNames(ctx, nil, timing); !errors.Is(err, context.Canceled) {
		t.Fatalf("watchNames = %v, want context.Canceled", err)
	}
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 4 * time.Second, time.Second}
	if !reflect.DeepEqual(waits, want) {
		t.Errorf("waits = %v, want %v", waits, want)
	}
	if got := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", paneID, "#{pane_title}")); got != repairStrandName {
		t.Errorf("pane title = %q after the repairing pass, want %q", got, repairStrandName)
	}
}

// bootReturnsTheRevivalSentinel pins when the boot returns the revival sentinel:
// for a recorded session that is not live, with a spawn order told and the skip unset, and nothing is created then.
// A live session is used as found, whatever the record and the spawn order say.
func bootReturnsTheRevivalSentinel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		endSession  bool
		wantRevival bool
	}{
		{name: "RecordedNotLiveRevivesFirst", endSession: true, wantRevival: true},
		{name: "LiveSessionIsUsedAsFound"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newSharedServerEngine(t)
			e.geom.SpawnOrder = toldSpawnOrder()
			recordSession(t, e)
			if tt.endSession {
				if err := e.tmux.run("kill-session", "-t", exactSessionTarget(e.SessionName())); err != nil {
					t.Fatalf("kill-session: %v", err)
				}
			}

			booted, _, err := e.ensureServerAndSessionLocked()

			sessionErr := e.tmux.run("has-session", "-t", exactSessionTarget(e.SessionName()))
			if tt.wantRevival {
				if !errors.Is(err, errReviveFirst) {
					t.Errorf("ensureServerAndSessionLocked() error = %v, want the revival sentinel", err)
				}
				if sessionErr == nil {
					t.Error("the session is live after the revival sentinel, want nothing created")
				}
				return
			}
			if err != nil || booted {
				t.Errorf("ensureServerAndSessionLocked() = (booted %v, %v), want the live session used as found", booted, err)
			}
			if sessionErr != nil {
				t.Errorf("session after the boot: %v, want it still live", sessionErr)
			}
		})
	}
}

// newReviveHub builds one engine per worktree name under a single hub, so they share one socket.
// It tells each engine the spawn order of names, using the real Revive of every engine.
// A test replaces a returned entry to script a worktree's Revive.
func newReviveHub(t *testing.T, names ...string) (engines []*Engine, entries []ReviveEntry) {
	t.Helper()
	hubDir := t.TempDir()
	for _, name := range names {
		worktreeDir := filepath.Join(hubDir, name)
		if err := os.MkdirAll(worktreeDir, 0o755); err != nil {
			t.Fatalf("mkdir worktree dir: %v", err)
		}
		seedReedConfig(t, worktreeDir)
		cfg, err := LoadConfig(configengine.Dirs{Anchor: worktreeDir}, "reed")
		if err != nil {
			t.Fatalf("LoadConfig: %v", err)
		}
		if _, err := exec.LookPath(cfg.Tmux); err != nil {
			t.Skipf("configured multiplexer binary %q not found: %v", cfg.Tmux, err)
		}
		cfg.Mouse = "off"
		e := New(cfg, Geometry{
			SocketKey:     ServerName(hubDir),
			SessionName:   SessionName(worktreeDir),
			AnchorPath:    worktreeDir,
			PaneCwd:       worktreeDir,
			WorktreeRoot:  worktreeDir,
			LogsDir:       filepath.Join(hubDir, "logs"),
			HubPath:       hubDir,
			WorktreeName:  name,
			NameShortname: "tc",
			NameSlug:      name,
		}, testScrub)
		shortenWaits(e)
		engines = append(engines, e)
		entries = append(entries, ReviveEntry{Worktree: name, Revive: e.Revive})
	}
	for _, e := range engines {
		e.geom.SpawnOrder = func() ([]ReviveEntry, error) { return entries, nil }
	}
	tmuxkit.KillOnCleanup(t, engines[0].cfg.Tmux, engines[0].Socket())
	return engines, entries
}

// sessionNamesByID returns the live sessions' names in session-id order.
func sessionNamesByID(t *testing.T, e *Engine) []string {
	t.Helper()
	out, err := e.tmux.output("list-sessions", "-F", "#{session_id} #{session_name}")
	if err != nil {
		return nil
	}
	type session struct {
		id   int
		name string
	}
	var sessions []session
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		id, err := strconv.Atoi(strings.TrimPrefix(fields[0], "$"))
		if err != nil {
			t.Fatalf("session id %q: %v", fields[0], err)
		}
		sessions = append(sessions, session{id, fields[1]})
	}
	slices.SortFunc(sessions, func(a, b session) int { return a.id - b.id })
	names := make([]string, len(sessions))
	for i, s := range sessions {
		names[i] = s.name
	}
	return names
}

// bootAllThenKillServer boots every engine in order, then kills the server and waits until it is gone.
func bootAllThenKillServer(t *testing.T, engines []*Engine) {
	t.Helper()
	for _, e := range engines {
		if _, err := e.Up(); err != nil {
			t.Fatalf("Up(%s): %v", e.SessionName(), err)
		}
	}
	killServerAndWait(t, engines[0])
}

// killServerAndWait kills e's server and waits until it no longer answers.
func killServerAndWait(t *testing.T, e *Engine) {
	t.Helper()
	_ = e.tmux.run("kill-server")
	waitUntil(t, 15*time.Second, "the tmux server never went away", func() bool {
		_, err := e.tmux.output("list-sessions")
		return err != nil
	})
}

// revivalKeepsSpawnOrder pins that a restarted server's sessions are revived in the told spawn order.
// Three worktrees share one private socket, and the order read back is the one the new server numbers their sessions in.
func revivalKeepsSpawnOrder(t *testing.T) {
	t.Parallel()
	names := []string{"wt-a", "wt-b", "wt-c"}

	// Each subtest builds its own hub, and so its own socket and server, which lets them run side by side.
	t.Run("BootingTheLastBringsTheSessionsBackInListOrder", func(t *testing.T) {
		t.Parallel()
		engines, _ := newReviveHub(t, names...)
		bootAllThenKillServer(t, engines)

		if _, err := engines[2].Up(); err != nil {
			t.Fatalf("Up(wt-c): %v", err)
		}

		if got := sessionNamesByID(t, engines[0]); !slices.Equal(got, names) {
			t.Errorf("sessions in id order = %v, want %v", got, names)
		}
	})

	t.Run("ASecondBooterFillsTheEarlierGapsFirst", func(t *testing.T) {
		t.Parallel()
		engines, _ := newReviveHub(t, names...)
		bootAllThenKillServer(t, engines)
		// Another session brings the server up first; it is not a worktree of the list.
		if err := engines[0].tmux.run("new-session", "-d", "-s", "keepalive", "-c", engines[0].geom.PaneCwd); err != nil {
			t.Fatalf("new-session keepalive: %v", err)
		}

		if _, err := engines[2].Up(); err != nil {
			t.Fatalf("Up(wt-c): %v", err)
		}

		if got, want := sessionNamesByID(t, engines[0]), []string{"keepalive", "wt-a", "wt-b", "wt-c"}; !slices.Equal(got, want) {
			t.Errorf("sessions in id order = %v, want %v", got, want)
		}
	})

	t.Run("AFailingPredecessorIsSkipped", func(t *testing.T) {
		t.Parallel()
		engines, entries := newReviveHub(t, names...)
		bootAllThenKillServer(t, engines)
		entries[0].Revive = func() (bool, error) { return false, errors.New("boom") }

		if _, err := engines[2].Up(); err != nil {
			t.Fatalf("Up(wt-c) = %v, want the boot to complete past the failing predecessor", err)
		}

		if got, want := sessionNamesByID(t, engines[0]), []string{"wt-b", "wt-c"}; !slices.Equal(got, want) {
			t.Errorf("sessions in id order = %v, want %v", got, want)
		}
	})

	t.Run("ALaterLiveSessionIsLeftUntouched", func(t *testing.T) {
		t.Parallel()
		engines, _ := newReviveHub(t, names...)
		bootAllThenKillServer(t, engines)
		// The last worktree comes back alone, ahead of its predecessors.
		if revived, err := engines[2].Revive(); err != nil || !revived {
			t.Fatalf("Revive(wt-c) = (%v, %v), want (true, nil)", revived, err)
		}

		if _, err := engines[1].Up(); err != nil {
			t.Fatalf("Up(wt-b): %v", err)
		}

		if got, want := sessionNamesByID(t, engines[0]), []string{"wt-c", "wt-a", "wt-b"}; !slices.Equal(got, want) {
			t.Errorf("sessions in id order = %v, want %v (the live later session keeps its id, the booter is created after it)", got, want)
		}
	})

	t.Run("AFirstBootAndADownedWorktreeTriggerNoRevival", func(t *testing.T) {
		t.Parallel()
		engines, _ := newReviveHub(t, names...)
		if _, err := engines[2].Up(); err != nil {
			t.Fatalf("Up(wt-c) on a first boot: %v", err)
		}
		if got, want := sessionNamesByID(t, engines[0]), []string{"wt-c"}; !slices.Equal(got, want) {
			t.Fatalf("sessions after a first boot = %v, want only %v", got, want)
		}
		for _, e := range engines[:2] {
			if _, err := e.Up(); err != nil {
				t.Fatalf("Up(%s): %v", e.SessionName(), err)
			}
		}
		if _, err := engines[0].Down(); err != nil {
			t.Fatalf("Down(wt-a): %v", err)
		}
		killServerAndWait(t, engines[0])

		if _, err := engines[2].Up(); err != nil {
			t.Fatalf("Up(wt-c): %v", err)
		}

		if got, want := sessionNamesByID(t, engines[0]), []string{"wt-b", "wt-c"}; !slices.Equal(got, want) {
			t.Errorf("sessions in id order = %v, want %v (the downed worktree is not revived)", got, want)
		}
	})
}

// ensureSessionReportsBooted pins the booted return value of EnsureSession.
// It reports true against a worktree whose session has never been created.
// It reports false when called again against the live session it just created.
// A cold AddStrand on a second worktree logs the cold-add attribution line, and a warm one logs none.
func ensureSessionReportsBooted(t *testing.T) {
	t.Setenv(scrubProbeEnv, "1")
	e := newColdScratchEngine(t)

	// The test kit pre-starts a session-less hermetic server on this key;
	// the cold boot must reuse it, not wait out the stale-holder grace and replace it.
	// A boot that waited out the grace would find the holder still there and replace it,
	// so an unchanged server pid proves the reuse however loaded the machine.
	serverPID := func() string {
		t.Helper()
		out, err := e.tmux.output("display-message", "-p", "#{pid}")
		if err != nil {
			t.Fatalf("display-message #{pid}: %v", err)
		}
		return strings.TrimSpace(string(out))
	}
	pidBefore := serverPID()

	booted, err := e.EnsureSession()
	if err != nil {
		t.Fatalf("EnsureSession (cold) = %v, want a nil error", err)
	}
	if !booted {
		t.Errorf("EnsureSession (cold) booted = false, want true — nothing usable existed to attach to")
	}
	if pidAfter := serverPID(); pidAfter != pidBefore {
		t.Errorf("server pid after the cold boot = %s, want the pre-started server's %s", pidAfter, pidBefore)
	}
	signal := e.geom.DiscoverSignalPath
	if _, err := os.Stat(signal); err != nil {
		t.Fatalf("discover signal after a cold boot: %v, want the file at the told path", err)
	}
	if err := os.Remove(signal); err != nil {
		t.Fatalf("remove discover signal: %v", err)
	}

	booted, err = e.EnsureSession()
	if err != nil {
		t.Fatalf("EnsureSession (warm) = %v, want a nil error", err)
	}
	if booted {
		t.Errorf("EnsureSession (warm) booted = true, want false — the session it just created is already usable")
	}

	st, err := LoadState(e.stateDir())
	if err != nil {
		t.Fatalf("LoadState after the cold boot: %v", err)
	}
	if !slices.Contains(st.StrippedEnv, scrubProbeEnv) {
		t.Errorf("StrippedEnv = %v, want it to hold %s", st.StrippedEnv, scrubProbeEnv)
	}
	for _, key := range st.StrippedEnv {
		if !e.scrub.matches(key) {
			t.Errorf("StrippedEnv holds %q, which is no name or prefix of the told scrub", key)
		}
	}
	if _, err := os.Stat(signal); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("discover signal after a warm ensure: stat error = %v, want it absent — an attach touches nothing", err)
	}

	// A cold AddStrand logs the attribution line, and a warm one on the same session logs none.
	const attributionLine = "reed: add self-healed a cold worktree's session"
	coldEngine := newColdScratchEngine(t)
	logs := logcapture.CaptureVerbose(t)
	addSpec := AddSpec{Cmd: "sleep 300", Display: render.Display{Anchor: render.AnchorOwnWindow}}
	if _, err := coldEngine.AddStrand(addSpec); err != nil {
		t.Fatalf("AddStrand (cold) = %v, want a nil error", err)
	}
	coldLog := logs.String()
	if !strings.Contains(coldLog, attributionLine) {
		t.Errorf("log after a cold add = %q, want the attribution line", coldLog)
	}
	if want := "session=" + coldEngine.SessionName(); !strings.Contains(coldLog, want) {
		t.Errorf("log after a cold add = %q, want it to carry %s", coldLog, want)
	}
	logs.Reset()
	if _, err := coldEngine.AddStrand(addSpec); err != nil {
		t.Fatalf("AddStrand (warm) = %v, want a nil error", err)
	}
	if warmLog := logs.String(); strings.Contains(warmLog, attributionLine) {
		t.Errorf("log after a warm add = %q, want no attribution line", warmLog)
	}
}
