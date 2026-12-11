// strand_integration_test.go proves the strand ops that read pane liveness and membership from a real tmux.
// The ops are an add under --if-absent or --unless, the reclaim of a dead holder's name, pane resolution and removal.
// Each acts on the panes tmux lists for the engine's session, so each runs against a session on the shared server.

package reedengine

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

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

// waitForPaneCommand waits until tmux reports command as the pane's foreground process.
func waitForPaneCommand(t *testing.T, e *Engine, paneID, command string) {
	t.Helper()
	waitUntil(t, 10*time.Second, "pane "+paneID+" never ran "+command, func() bool {
		out, err := e.tmux.output("display-message", "-p", "-t", paneID, "#{pane_current_command}")
		return err == nil && strings.TrimSpace(out) == command
	})
}

// openPane opens a detached pane of kind in e's session and returns its id, or "" for paneNone.
func openPane(t *testing.T, e *Engine, kind paneKind) string {
	t.Helper()
	shell := filepath.Base(e.cfg.Shell)
	switch kind {
	case paneAbsent:
		paneID := openDetachedPane(t, e)
		mustTmuxOutput(t, e, "kill-pane", "-t", paneID)
		return paneID
	case paneShellOnly:
		paneID := openDetachedPane(t, e, e.cfg.Shell)
		waitForPaneCommand(t, e, paneID, shell)
		return paneID
	case paneEngine:
		paneID := openDetachedPane(t, e, e.cfg.Shell)
		waitForPaneCommand(t, e, paneID, shell)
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

// sessionPaneIDs returns the id of every pane in e's session, as tmux lists them.
func sessionPaneIDs(t *testing.T, e *Engine) []string {
	t.Helper()
	return strings.Fields(mustTmuxOutput(t, e, "list-panes", "-s", "-t", exactSessionTarget(e.SessionName()), "-F", "#{pane_id}"))
}

// TestAddStrand_IfAbsent_NoOps pins the no-op branches of an --if-absent add.
// AddStrand must return the matched strand unchanged and persist nothing.
// The incoming spec carries a Focus:true Display and different Cmd, ResumeCmd and Parent values.
// An alive match is a no-op.
// A hidden-only match is a no-op regardless of any pane being alive.
// A role-segment --name matches on the full name it resolves to.
func TestAddStrand_IfAbsent_NoOps(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	ownWindow := render.Display{Anchor: render.AnchorOwnWindow}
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
			persisted: Strand{GUID: "persisted-guid", Name: "tc:tslug:claude", Display: ownWindow},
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

// TestAddStrand_IfAbsent_RelaunchesAShellOnlyPane pins that the add relaunches a shell-only strand onto a new pane.
// The strand is name-matched and own-window, and its pane runs only its start shell past the launch grace.
// Such a strand is not alive.
// The pane's age is a stub: the real grace is far longer than a test may wait.
// The relaunch runs the line the revival rewrite answers.
func TestAddStrand_IfAbsent_RelaunchesAShellOnlyPane(t *testing.T) {
	tiergate.Require(t, 2)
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

// TestAddStrandUnless_DormantStrandSkips pins that a named strand whose pane is gone still skips the add.
// A skip saves, launches and moves nothing.
func TestAddStrandUnless_DormantStrandSkips(t *testing.T) {
	tiergate.Require(t, 2)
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

// TestAddStrand_ReclaimsADeadHoldersName pins that an add reclaims a name held by a dead holder.
// The add removes a dead, visible, childless, unpaused holder of the exact asked-for name before naming.
// Every other holder stays in place.
// The holder is an own-window strand named tc:tslug:fix.
// The new strand is added hidden, so nothing launches.
// The pane's age is a stub: the real launch grace is far longer than a test may wait.
func TestAddStrand_ReclaimsADeadHoldersName(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()

	const holderGUID = "holder-guid"
	const fixName = "tc:tslug:fix"
	ownWindow := render.Display{Anchor: render.AnchorOwnWindow}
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
			name: "RoleAddReclaimsAHolderWhosePaneIsAbsent", holderName: fixName, holderDisplay: ownWindow, pane: paneAbsent,
			spec: hiddenSpec("fix", ""), wantName: fixName,
		},
		{
			name: "ExplicitNameReclaimsAHolderWhosePaneIsAbsent", holderName: fixName, holderDisplay: ownWindow, pane: paneAbsent,
			spec: hiddenSpec("", "fix"), wantName: fixName,
		},
		{
			name: "ShellOnlyHolderPastTheGraceIsReclaimedAndItsPaneKilled", holderName: fixName, holderDisplay: ownWindow, pane: paneShellOnly,
			age: 31 * time.Second, spec: hiddenSpec("fix", ""), wantName: fixName, wantPaneKilled: true,
		},
		{
			name: "LiveHolderKeepsTheNameForARoleAdd", holderName: fixName, holderDisplay: ownWindow, pane: paneEngine,
			age: 31 * time.Second, spec: hiddenSpec("fix", ""), wantName: "tc:tslug:fix-2", wantHeld: true,
		},
		{
			name: "LiveHolderRefusesAnExplicitName", holderName: fixName, holderDisplay: ownWindow, pane: paneEngine,
			age: 31 * time.Second, spec: hiddenSpec("", "fix"), wantErr: "already held", wantHeld: true,
		},
		{
			name: "HiddenHolderKeepsTheName", holderName: fixName, holderDisplay: hidden, pane: paneNone,
			spec: hiddenSpec("fix", ""), wantName: "tc:tslug:fix-2", wantHeld: true,
		},
		{
			name: "ShellOnlyHolderInsideTheGraceKeepsTheName", holderName: fixName, holderDisplay: ownWindow, pane: paneShellOnly,
			age: 29 * time.Second, spec: hiddenSpec("fix", ""), wantName: "tc:tslug:fix-2", wantHeld: true,
		},
		{
			name: "PausedPairKeepsTheName", holderName: fixName, holderDisplay: ownWindow, pane: paneAbsent, paused: true,
			spec: hiddenSpec("fix", ""), wantName: "tc:tslug:fix-2", wantHeld: true,
		},
		{
			name: "HolderWithAChildKeepsTheName", holderName: fixName, holderDisplay: ownWindow, pane: paneAbsent, withChild: true,
			spec: hiddenSpec("fix", ""), wantName: "tc:tslug:fix-2", wantHeld: true,
		},
		{
			name: "NumberedHolderIsNotReclaimedByARoleAdd", holderName: "tc:tslug:fix-2", holderDisplay: ownWindow, pane: paneAbsent,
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

// TestResolvePaneInThisSessionLocked pins that pane resolution admits only panes of this worktree's session.
// Sends and captures share that resolution.
// A pane id from another session on the shared server is a target send-keys accepts:
// without the check, one agent's input is typed into another agent's pane.
func TestResolvePaneInThisSessionLocked(t *testing.T) {
	tiergate.Require(t, 2)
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

// TestRemoveStrand_NeverKillsAPaneOutsideThisSession pins that the remove's kill-pane loop applies the session filter.
// A stale or hand-copied reed.json can record the pane of another session on the server.
// Without the filter, the remove kills that pane.
func TestRemoveStrand_NeverKillsAPaneOutsideThisSession(t *testing.T) {
	tiergate.Require(t, 2)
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
