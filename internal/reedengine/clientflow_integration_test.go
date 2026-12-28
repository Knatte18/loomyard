// clientflow_integration_test.go drives a session with attached clients against a real tmux server.
// It covers attach and detach, the status bar, key and click bindings, the run button and remote-control marks.
// It also covers operator activity and the mouse option at boot.

package reedengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"gopkg.in/yaml.v3"
)

// TestAttachedClient_RealTmux drives what an attached client sees and does, one subtest per scenario:
// attach and its geometry, and the three lines of the status bar;
// the key and click bindings, the run button's strand name and its prompts;
// the per-client agent pane, the remote-control mark and its refusals;
// operator activity, and the mouse option at boot and without a live toggle.
// Every subtest boots its own server, since each attaches a client, reads every client or sets a global option.
func TestAttachedClient_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()

	// Each of these needs the pty harness or a POSIX shell, so only Linux generates it.
	runBound(t, onLinux, "Attach", attachSelectsDetachesAndExits)
	runBound(t, onLinux, "BarThreeLines", barExpandsAsAClientRendersIt)
	runBound(t, onLinux, "KeysAndClicks", bindingsActThroughARealClient)
	runBound(t, onLinux, "RunButtonStrandName", runButtonStrandNamesTheClickingClientsOwnPane)
	runBound(t, onLinux, "RunButtonPrompts", runButtonPromptsAndReenters)
	runBound(t, onLinux, "ClientAgentPanePerSession", clientAgentPaneReadsEachClientsOwnSession)
	runBound(t, onLinux, "ClientAgentPaneMark", clientAgentPaneReadsTheMarkAndReportsWhatItCannotRead)
	runBound(t, onLinux, "MarkUnknownPane", markingAnUnknownPaneNamesIt)
	runBound(t, onLinux, "MarkStrandPane", markRemoteControlOnMarksTheStrandsPane)
	runBound(t, onLinux, "OperatorActive", operatorActiveReadsAClientsKeystroke)
	t.Run("MouseAtBoot", upPinsTheMouseOptionAtBoot)
	t.Run("MouseNoLiveToggle", upDoesNotToggleMouseOnALiveSession)
}

// attachSelectsDetachesAndExits pins what one session reports and does as clients attach to it and leave it.
// ClientAttached reads true, and ClientPIDs lists the client's process alone, once a client attached
// through the argv of an attach with no size known.
// With no client, or with the session gone, they read false and list none.
// AttachArgv selects the agent's window with no other client,
// and beside another client while follow is unset, not while follow reads off.
// DetachClients detaches the client, which exits 0 while the session and the agent's pane stay up;
// a second call with no client detaches none.
// A client of a killed session exits 0 while the server lives on, and a client of a killed server exits non-zero.
func attachSelectsDetachesAndExits(t *testing.T) {
	t.Parallel()
	e := newIntegrationEngine(t, "off")
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	agent, err := e.AddStrand(AddSpec{NameOverride: "agent", Cmd: "sleep 300", Display: render.Display{Anchor: render.AnchorOwnWindow}})
	if err != nil {
		t.Fatalf("AddStrand: %v", err)
	}
	// A second session keeps the server running under tmux's exit-empty when the first is killed.
	const otherSession = "attach-exit-status-other"
	if err := e.tmux.run("new-session", "-d", "-s", otherSession, "sleep 300"); err != nil {
		t.Fatalf("new-session %s: %v", otherSession, err)
	}
	selecting := append(wantBareAttachArgv(e), ";", "select-window", "-t", windowOfPane(t, e, agent.PaneID))
	session := exactSessionWindowTarget(e.SessionName())

	assertAttached := func(want bool, wantPIDs []int) {
		t.Helper()
		got, err := e.ClientAttached()
		if err != nil {
			t.Fatalf("ClientAttached() error = %v; want nil", err)
		}
		if got != want {
			t.Errorf("ClientAttached() = %v; want %v", got, want)
		}
		pids, err := e.ClientPIDs()
		if err != nil {
			t.Fatalf("ClientPIDs() error = %v; want nil", err)
		}
		if !slices.Equal(pids, wantPIDs) {
			t.Errorf("ClientPIDs() = %v; want %v", pids, wantPIDs)
		}
	}
	assertAttachArgv := func(cols, rows int, want []string) {
		t.Helper()
		if got := e.AttachArgv(cols, rows); !slices.Equal(got, want) {
			t.Errorf("AttachArgv(%d, %d) = %v, want %v", cols, rows, got, want)
		}
	}

	assertAttached(false, nil)
	assertAttachArgv(0, 0, selecting)

	const cols, rows = 100, 30
	detached := startInPTY(t, append([]string{e.cfg.Tmux}, e.AttachArgv(0, 0)...), cols, rows)
	waitForClientAttached(t, e, 15*time.Second)
	if !proc.IsAlive(detached.cmd.Process.Pid) {
		t.Fatalf("attach-session process (pid %d) is not alive after attach was confirmed via list-clients", detached.cmd.Process.Pid)
	}
	assertAttached(true, []int{detached.cmd.Process.Pid})

	if err := e.tmux.run("set-option", "-u", "-t", session, followSessionOption); err != nil {
		t.Fatalf("unset follow: %v", err)
	}
	assertAttachArgv(80, 24, selecting)
	if err := e.tmux.run("set-option", "-t", session, followSessionOption, "off"); err != nil {
		t.Fatalf("set follow off: %v", err)
	}
	assertAttachArgv(80, 24, wantBareAttachArgv(e))

	exitCodeOf := func(client *attachGeometryPTY) int {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- client.cmd.Wait() }()
		select {
		case err := <-done:
			var exitErr *exec.ExitError
			switch {
			case err == nil:
				return 0
			case errors.As(err, &exitErr):
				return exitErr.ExitCode()
			default:
				t.Fatalf("wait for the attach client: %v", err)
			}
		case <-time.After(15 * time.Second):
			t.Fatal("the attach client did not exit within 15s")
		}
		return -1
	}

	if n, err := e.DetachClients(); n != 1 || err != nil {
		t.Fatalf("DetachClients() = (%d, %v); want (1, nil)", n, err)
	}
	if code := exitCodeOf(detached); code != 0 {
		t.Errorf("client exit status after it was detached = %d; want 0", code)
	}
	assertAttached(false, nil)
	if up, err := e.tmux.hasSession(e.SessionName()); err != nil || !up {
		t.Errorf("hasSession after the detach = (%v, %v); want (true, nil)", up, err)
	}
	panes, err := e.tmux.output("list-panes", "-a", "-F", "#{pane_id}")
	if err != nil || !slices.Contains(strings.Fields(panes), agent.PaneID) {
		t.Errorf("panes after the detach = %q, %v; want %s listed", panes, err, agent.PaneID)
	}
	if n, err := e.DetachClients(); n != 0 || err != nil {
		t.Errorf("DetachClients() with no client = (%d, %v); want (0, nil)", n, err)
	}

	endedSession := startInPTY(t, append([]string{e.cfg.Tmux}, e.AttachArgv(0, 0)...), cols, rows)
	waitForClientAttached(t, e, 15*time.Second)
	assertAttached(true, []int{endedSession.cmd.Process.Pid})

	otherClient := startInPTY(t, append([]string{e.cfg.Tmux}, bareAttachArgv(e.Socket(), otherSession)...), cols, rows)
	pollkit.WaitFor(t, tmuxLongTimeout, tmuxPollInterval, "a tmux client to attach to the second session", func() bool {
		out, err := e.tmux.output("list-clients", "-t", exactSessionTarget(otherSession))
		return err == nil && strings.TrimSpace(out) != ""
	})

	if err := e.tmux.run("kill-session", "-t", exactSessionTarget(e.SessionName())); err != nil {
		t.Fatalf("kill-session: %v", err)
	}
	if code := exitCodeOf(endedSession); code != 0 {
		t.Errorf("client exit status after its session was killed = %d; want 0", code)
	}
	assertAttached(false, nil)

	if err := e.tmux.run("kill-server"); err != nil {
		t.Logf("kill-server: %v", err)
	}
	if code := exitCodeOf(otherClient); code == 0 {
		t.Errorf("client exit status after the server was killed = 0; want non-zero")
	}
}

// barFixture is a session with a Selvage pane, two strand panes, a second window, and a second session.
// One window carries @lym_hidden, and a client is attached.
// The strand panes are alpha, in the review segment, and beta, in plan.
type barFixture struct {
	e                         *Engine
	client                    string
	alpha, beta               Strand
	selvagePane               string
	strandWindow, otherWindow string
	// otherWindowIndex is the extra window's tmux index, which the own windows created before it push past a fixed literal.
	otherWindowIndex string
}

// newBarFixture returns a barFixture on a server of its own, with its client attached.
func newBarFixture(t *testing.T) *barFixture {
	t.Helper()
	e := newIntegrationEngine(t, "off")
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	own := render.Display{Anchor: render.AnchorOwnWindow}
	alpha, err := e.AddStrand(AddSpec{NameOverride: "alpha", Segment: "review", Cmd: "sleep 300", Display: own})
	if err != nil {
		t.Fatalf("AddStrand(alpha): %v", err)
	}
	beta, err := e.AddStrand(AddSpec{NameOverride: "beta", Segment: "plan", Cmd: "sleep 300", Display: own})
	if err != nil {
		t.Fatalf("AddStrand(beta): %v", err)
	}
	if err := e.tmux.run("new-window", "-d", "-t", exactSessionWindowTarget(e.SessionName()), "-n", "extra"); err != nil {
		t.Fatalf("new-window: %v", err)
	}
	if err := e.tmux.run("new-window", "-d", "-t", exactSessionWindowTarget(e.SessionName()), "-n", "hidden"); err != nil {
		t.Fatalf("new-window hidden: %v", err)
	}
	if err := e.tmux.run("set-option", "-w", "-t", exactSessionWindowTarget(e.SessionName())+"=hidden", "@lym_hidden", "1"); err != nil {
		t.Fatalf("set-option @lym_hidden: %v", err)
	}
	if err := e.tmux.run("new-session", "-d", "-s", "a-very-long-session-name"); err != nil {
		t.Fatalf("new-session: %v", err)
	}

	argv := e.AttachArgv(120, 30)
	startInPTY(t, append([]string{e.cfg.Tmux}, argv...), 120, 30)
	waitForClientAttached(t, e, 15*time.Second)

	st, err := LoadState(e.stateDir())
	if err != nil || st == nil {
		t.Fatalf("LoadState = (%+v, %v)", st, err)
	}
	strandWindow, err := e.strandWindowTargetFor(st)
	if err != nil {
		t.Fatalf("strandWindowTargetFor: %v", err)
	}
	f := &barFixture{e: e, alpha: alpha, beta: beta, selvagePane: st.SelvagePaneID, strandWindow: strandWindow, otherWindow: exactSessionWindowTarget(e.SessionName()) + "extra"}
	f.client = strings.TrimSpace(mustTmuxOutput(t, e, "list-clients", "-F", "#{client_name}"))
	f.otherWindowIndex = strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", f.otherWindow, "#{window_index}"))
	return f
}

// expand returns format expanded for the attached client.
// A #{T:status-format[N]} format has its strftime parts filled in as the status line does.
func (f *barFixture) expand(t *testing.T, format string) string {
	t.Helper()
	return strings.TrimSpace(mustTmuxOutput(t, f.e, "display-message", "-c", f.client, "-p", format))
}

// barExpandsAsAClientRendersIt pins the window, session and toggle lines of the bar for one attached client.
// Line 1 lights the shell button or the current window's button, and gives every visible window one button.
// Own windows take their segment's color, are underscored until first selected, and carry their strands' wait marks.
// The overview window's button comes first in the plain unlit style.
// Line 2 lists each session once, also with none marked: the client's lit with its full name,
// the others cut to 12 characters, with no stray comma, and the session carrying @lym_prime_session ahead of the rest.
// Line 2 shows the check mark before the clock:
// absent while unset, styled by its running state with growing seconds, then green or red without seconds, then gone.
// Line 3 starts with the follow button, lit while @lym_follow is unset and unlit while it is off.
func barExpandsAsAClientRendersIt(t *testing.T) {
	t.Parallel()
	f := newBarFixture(t)
	e := f.e
	if err := e.tmux.run("select-window", "-t", f.strandWindow); err != nil {
		t.Fatalf("select-window: %v", err)
	}

	shellLit := "range=user|shell list=focus bg=white fg=black bold] shell "
	shellUnlit := "range=user|shell bg=colour236 fg=white] shell "

	// The strand window is current: the shell button is lit and no strand or Selvage pane gets a button.
	line := f.expand(t, "#{T:status-format[0]}")
	for _, want := range []string{shellLit, "range=window|", " extra "} {
		if !strings.Contains(line, want) {
			t.Errorf("line 1 with the strand window current = %q, want it to contain %q", line, want)
		}
	}
	if strings.Contains(line, "range=pane|") {
		t.Errorf("line 1 = %q, want no strand pane button", line)
	}
	if strings.Contains(line, " VIEW ") {
		t.Errorf("line 1 = %q, want no VIEW button", line)
	}
	if strings.Index(line, " extra ") > strings.Index(line, shellLit) {
		t.Errorf("line 1 = %q, want the shell button after the extra window's button, the last visible window", line)
	}
	if !strings.Contains(line, "range=window|"+f.otherWindowIndex+" bg=colour236 fg=white] extra ") {
		t.Errorf("line 1 = %q, want the non-current window button unlit", line)
	}
	if strings.Contains(line, " hidden ") {
		t.Errorf("line 1 = %q, want no button for the window carrying @lym_hidden", line)
	}

	// Zooming a strand pane leaves the shell button lit, since the button follows the active window alone.
	if err := e.tmux.run("select-pane", "-t", f.alpha.PaneID); err != nil {
		t.Fatalf("select-pane: %v", err)
	}
	if err := e.tmux.run("resize-pane", "-Z", "-t", f.alpha.PaneID); err != nil {
		t.Fatalf("resize-pane -Z: %v", err)
	}
	if line = f.expand(t, "#{T:status-format[0]}"); !strings.Contains(line, shellLit) {
		t.Errorf("line 1 with alpha zoomed = %q, want it to contain %q", line, shellLit)
	}
	if err := e.tmux.run("resize-pane", "-Z", "-t", f.alpha.PaneID); err != nil {
		t.Fatalf("unzoom: %v", err)
	}

	// From the second window the shell button is unlit and the window's own button is lit.
	if err := e.tmux.run("select-window", "-t", f.otherWindow); err != nil {
		t.Fatalf("select-window extra: %v", err)
	}
	line = f.expand(t, "#{T:status-format[0]}")
	for _, want := range []string{shellUnlit, "range=window|" + f.otherWindowIndex + " list=focus bg=white fg=black bold] extra "} {
		if !strings.Contains(line, want) {
			t.Errorf("line 1 from the second window = %q, want it to contain %q", line, want)
		}
	}

	// An own window gets a button in its segment's color, underscored until the operator first selects it.
	// Follow is off first, since a session that follows the run would select the new window and leave it with no unseen mark.
	if err := e.tmux.run("set-option", "-t", exactSessionWindowTarget(e.SessionName()), followSessionOption, "off"); err != nil {
		t.Fatalf("set %s off: %v", followSessionOption, err)
	}
	scout, err := e.AddStrand(AddSpec{NameOverride: "scout", Segment: "review", Cmd: "sleep 300", Display: render.Display{Anchor: render.AnchorOwnWindow}})
	if err != nil {
		t.Fatalf("AddStrand(scout): %v", err)
	}
	scoutWindow := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", scout.PaneID, "#{window_id}"))
	scoutIndex := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", scout.PaneID, "#{window_index}"))
	scoutUnseen := "range=window|" + scoutIndex + " bg=colour236 fg=colour208 underscore] scout"
	scoutUnlit := "range=window|" + scoutIndex + " bg=colour236 fg=colour208] scout"
	scoutLit := "range=window|" + scoutIndex + " list=focus bg=colour208 fg=black bold] scout"
	if line = f.expand(t, "#{T:status-format[0]}"); !strings.Contains(line, scoutUnseen) {
		t.Errorf("line 1 with a new own window = %q, want it to contain the unseen button %q", line, scoutUnseen)
	}
	if strings.Contains(line, " hidden ") {
		t.Errorf("line 1 with an own window = %q, want still no button for the window carrying @lym_hidden", line)
	}
	if strings.Index(line, "range=user|shell") < strings.Index(line, scoutUnseen) || strings.Index(line, "range=user|shell") < strings.Index(line, " extra ") {
		t.Errorf("line 1 with an own window = %q, want the shell button after every own-window button and the extra window's, the last visible window", line)
	}

	if err := e.SetWaitMark(scout.GUID, "verify loom", time.Now().Add(-3*time.Minute)); err != nil {
		t.Fatalf("SetWaitMark(scout): %v", err)
	}
	if line = f.expand(t, "#{T:status-format[0]}"); !regexp.MustCompile(`scout ⏳verify loom [23]m `).MatchString(line) {
		t.Errorf("line 1 with a mark on the own window's strand = %q, want its button to carry the label and a two-to-three minute count", line)
	}
	if err := e.SetWaitMark(scout.GUID, "", time.Time{}); err != nil {
		t.Fatalf("SetWaitMark(scout, clear): %v", err)
	}

	if err := e.tmux.run("select-window", "-t", scoutWindow); err != nil {
		t.Fatalf("select-window scout: %v", err)
	}
	if line = f.expand(t, "#{T:status-format[0]}"); !strings.Contains(line, scoutLit) {
		t.Errorf("line 1 with the own window selected = %q, want it to contain the lit button %q", line, scoutLit)
	}
	if unseen := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", scoutWindow, "#{@lym_unseen}")); unseen != "" {
		t.Errorf("own window @lym_unseen = %q after it was selected, want it cleared", unseen)
	}

	if err := e.tmux.run("select-window", "-t", f.strandWindow); err != nil {
		t.Fatalf("select-window strands: %v", err)
	}
	if line = f.expand(t, "#{T:status-format[0]}"); !strings.Contains(line, scoutUnlit) || strings.Contains(line, scoutUnseen) {
		t.Errorf("line 1 after selecting the strands' window again = %q, want the own window's button unlit without underscore", line)
	}

	// The overview window's button is the first on line 1, in the plain unlit window style.
	status, err := e.AddStrand(AddSpec{NameOverride: "status", Cmd: "sleep 300", Display: render.Display{Anchor: render.AnchorOverview}})
	if err != nil {
		t.Fatalf("AddStrand(status): %v", err)
	}
	overviewIndex := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", status.PaneID, "#{window_index}"))
	overviewButton := "range=window|" + overviewIndex + " bg=colour236 fg=white] overview"
	line = f.expand(t, "#{T:status-format[0]}")
	if first := strings.Index(line, "range="); first < 0 || !strings.HasPrefix(line[first:], overviewButton[:strings.Index(overviewButton, "]")]) {
		t.Errorf("line 1 with an overview strand = %q, want its first button to be %q", line, overviewButton)
	}
	if !strings.Contains(line, overviewButton) {
		t.Errorf("line 1 with an overview strand = %q, want the plain unlit window button %q", line, overviewButton)
	}

	f.assertSessionLine(t)
	f.assertFollowButton(t)
	f.assertCheckMark(t)
}

// assertSessionLine checks line 2's session buttons: each once, no stray comma, and the prime's session first.
func (f *barFixture) assertSessionLine(t *testing.T) {
	t.Helper()
	current := "list=focus bg=yellow fg=black bold] " + f.e.SessionName() + " "
	other := "bg=colour236 fg=white] a-very-long- "
	const otherSession = "a-very-long-session-name"
	assertSessionButtonsOnce := func(line string) {
		t.Helper()
		if strings.Count(line, current) != 1 || strings.Count(line, other) != 1 || strings.Count(line, "range=session|") != 2 {
			t.Fatalf("line 2 = %q, want the lit client session %q and the unlit %q once each and no other session range", line, current, other)
		}
		if strings.Count(line, "nolist align=right]") != 1 {
			t.Errorf("line 2 = %q, want the right-aligned time segment once", line)
		}
		if strings.Contains(line, "range=user|follow") {
			t.Errorf("line 2 = %q, want no follow button, which sits on line 3", line)
		}
		right := strings.Index(line, "nolist align=right")
		if right < 0 || strings.Contains(line[strings.LastIndex(line[:right], "range=session|"):right], ",") {
			t.Errorf("line 2 = %q, want no comma between the last session button and the right-aligned segment", line)
		}
	}
	markPrime := func(session string) {
		t.Helper()
		for _, name := range []string{f.e.SessionName(), otherSession} {
			argv := []string{"set-option", "-u", "-t", exactSessionWindowTarget(name), primeSessionOption}
			if name == session {
				argv = []string{"set-option", "-t", exactSessionWindowTarget(name), primeSessionOption, "1"}
			}
			if err := f.e.tmux.run(argv...); err != nil {
				t.Fatalf("set %s on %s: %v", primeSessionOption, name, err)
			}
		}
	}

	// The order of the unmarked sessions is session name on tmux 3.4 and session id on newer tmux,
	// so no order is asserted among them.
	line := f.expand(t, "#{T:status-format[1]}")
	assertSessionButtonsOnce(line)

	markPrime(otherSession)
	line = f.expand(t, "#{T:status-format[1]}")
	assertSessionButtonsOnce(line)
	if strings.Index(line, other) > strings.Index(line, current) {
		t.Errorf("line 2 = %q, want the marked session's unlit button before the client's lit one", line)
	}

	markPrime(f.e.SessionName())
	line = f.expand(t, "#{T:status-format[1]}")
	assertSessionButtonsOnce(line)
	if strings.Index(line, current) > strings.Index(line, other) {
		t.Errorf("line 2 = %q, want the marked client session's lit button before the other's unlit one", line)
	}
	markPrime("")
}

// assertFollowButton checks that the follow button is the first range of line 3.
// It is lit while @lym_follow is unset and unlit while off.
func (f *barFixture) assertFollowButton(t *testing.T) {
	t.Helper()
	session := exactSessionWindowTarget(f.e.SessionName())
	for _, tt := range []struct {
		name, follow, want string
	}{
		{"unset", "", "range=user|follow bg=green fg=black bold] follow "},
		{"off", "off", "range=user|follow bg=colour236 fg=white] follow "},
	} {
		// Boot sets the option on, so the unset row removes it first.
		setArgv := []string{"set-option", "-t", session, followSessionOption, tt.follow}
		if tt.follow == "" {
			setArgv = []string{"set-option", "-u", "-t", session, followSessionOption}
		}
		if err := f.e.tmux.run(setArgv...); err != nil {
			t.Fatalf("set %s to %q: %v", followSessionOption, tt.follow, err)
		}
		line := f.expand(t, "#{T:status-format[2]}")
		at := strings.Index(line, tt.want)
		if at < 0 {
			t.Errorf("line 3 with follow %s = %q, want it to contain %q", tt.name, line, tt.want)
			continue
		}
		if at != strings.Index(line, "range=") {
			t.Errorf("line 3 with follow %s = %q, want the follow button to be its first range", tt.name, line)
		}
	}
}

// assertCheckMark checks the check mark on line 2 through its states, from unset to cleared.
func (f *barFixture) assertCheckMark(t *testing.T) {
	t.Helper()
	if line := f.expand(t, "#{T:status-format[1]}"); strings.Contains(line, "adopt check") {
		t.Fatalf("line 2 with no mark = %q, want no check mark", line)
	}

	if err := f.e.SetCheckMark("running", "adopt check: tier0 green 40s · tier1", time.Now().Add(-90*time.Second)); err != nil {
		t.Fatalf("SetCheckMark(running): %v", err)
	}
	line := f.expand(t, "#{T:status-format[1]}")
	running := regexp.MustCompile(`bg=colour236 fg=yellow\] adopt check: tier0 green 40s · tier1 (\d+)s `)
	match := running.FindStringSubmatch(line)
	if match == nil {
		t.Fatalf("line 2 running = %q, want the yellow mark with its seconds", line)
	}
	if seconds, err := strconv.Atoi(match[1]); err != nil || seconds < 90 || seconds > 150 {
		t.Errorf("line 2 running seconds = %s, want the 90 seconds since the start, give or take the test's own time", match[1])
	}
	if strings.Index(line, "adopt check") < strings.Index(line, "nolist align=right") {
		t.Errorf("line 2 running = %q, want the mark right-aligned after the session buttons", line)
	}
	clock := regexp.MustCompile(`\d\d:\d\d`).FindAllStringIndex(line, -1)
	if len(clock) == 0 || strings.Index(line, "adopt check") > clock[len(clock)-1][0] {
		t.Errorf("line 2 running = %q, want the mark before the clock", line)
	}

	if err := f.e.SetCheckMark("green", "adopt check green: tier0 40s", time.Time{}); err != nil {
		t.Fatalf("SetCheckMark(green): %v", err)
	}
	if line := f.expand(t, "#{T:status-format[1]}"); !strings.Contains(line, "bg=green fg=black bold] adopt check green: tier0 40s #[default]") {
		t.Errorf("line 2 green = %q, want the green mark with no seconds", line)
	}

	if err := f.e.SetCheckMark("failed", "adopt check failed: tier0 failed 40s", time.Time{}); err != nil {
		t.Fatalf("SetCheckMark(failed): %v", err)
	}
	if line := f.expand(t, "#{T:status-format[1]}"); !strings.Contains(line, "bg=red fg=white bold] adopt check failed: tier0 failed 40s ") {
		t.Errorf("line 2 failed = %q, want the red mark", line)
	}

	if err := f.e.SetCheckMark("", "", time.Time{}); err != nil {
		t.Fatalf("SetCheckMark(clear): %v", err)
	}
	if line := f.expand(t, "#{T:status-format[1]}"); strings.Contains(line, "adopt check") {
		t.Errorf("line 2 cleared = %q, want no check mark", line)
	}
}

// styleDirective matches a tmux `#[...]` style directive in an expanded status line.
var styleDirective = regexp.MustCompile(`#\[[^\]]*\]`)

// bindingsFixture is a session with Selvage, two strand panes, a second window and a second session.
// A mouse-enabled client is attached to it.
// The executable every binding names is a recorder script under a directory containing `#`,
// and it writes what it saw to recordPath.
type bindingsFixture struct {
	e                         *Engine
	pty                       *attachGeometryPTY
	client                    string
	alpha, beta               Strand
	selvagePane               string
	strandWindow, otherWindow string
	recordPath                string
	// clipboardPath is the file the client's xclip stand-in writes the clipboard to.
	clipboardPath string
	// lastClick is when the fixture last sent a click, so the next one can wait out tmux's double-click window.
	lastClick time.Time
}

// recorderScript returns the shell script the fixture's executable runs.
// It records nothing for a `slack`, `orch`, `fabric` or `beam` verb.
// Otherwise it records one per line: its working directory, whether the strand name variables are set, and its arguments.
// A `reed copy` call also records its standard input, after its arguments.
// A `reed button` call then exits 3, so a click on a button shows whether a failing verb opens view mode.
func recorderScript(recordPath string) string {
	return "#!/bin/sh\n" +
		"case \"$1\" in slack|orch|fabric|beam) exit 0;; esac\n" +
		"{ pwd; echo \"strand=${LYM_STRAND_NAME+set}\"; echo \"parent=${LYM_PARENT+set}\"; printf '%s\\n' \"$@\"; if [ \"$2\" = copy ]; then cat; fi; } > " + recordPath + ".tmp\n" +
		"mv " + recordPath + ".tmp " + recordPath + "\n" +
		"if [ \"$2\" = button ]; then exit 3; fi\n"
}

// newBindingsFixture returns a bindingsFixture on a server of its own, with its client attached.
func newBindingsFixture(t *testing.T) *bindingsFixture {
	t.Helper()

	scriptDir := filepath.Join(t.TempDir(), "dir#hash")
	if err := os.MkdirAll(scriptDir, 0o755); err != nil {
		t.Fatalf("mkdir recorder dir: %v", err)
	}
	recordPath := filepath.Join(t.TempDir(), "recorded")
	scriptPath := filepath.Join(scriptDir, "lym-recorder")
	if err := os.WriteFile(scriptPath, []byte(recorderScript(recordPath)), 0o755); err != nil {
		t.Fatalf("write recorder script: %v", err)
	}
	e := newIntegrationEngine(t, "on")
	e.executablePath = func() (string, error) { return scriptPath, nil }
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	own := render.Display{Anchor: render.AnchorOwnWindow}
	alpha, err := e.AddStrand(AddSpec{NameOverride: "alpha", Segment: "review", Cmd: "sleep 300", Display: own})
	if err != nil {
		t.Fatalf("AddStrand(alpha): %v", err)
	}
	beta, err := e.AddStrand(AddSpec{NameOverride: "beta", Segment: "plan", Cmd: "sleep 300", Display: own})
	if err != nil {
		t.Fatalf("AddStrand(beta): %v", err)
	}
	if err := e.tmux.run("new-window", "-d", "-t", exactSessionWindowTarget(e.SessionName()), "-n", "extra"); err != nil {
		t.Fatalf("new-window: %v", err)
	}
	if err := e.tmux.run("new-session", "-d", "-s", "other"); err != nil {
		t.Fatalf("new-session: %v", err)
	}

	st, err := LoadState(e.stateDir())
	if err != nil || st == nil {
		t.Fatalf("LoadState = (%+v, %v)", st, err)
	}
	// The console marker is unset before attaching,
	// so every bindings step passes only when the attach pre-flight re-asserts it.
	if err := e.tmux.run("set-option", "-p", "-u", "-t", st.SelvagePaneID, consolePaneOption); err != nil {
		t.Fatalf("unset the console marker: %v", err)
	}

	toolDir := t.TempDir()
	clipboardPath := filepath.Join(toolDir, "clipboard")
	if err := os.WriteFile(filepath.Join(toolDir, "xclip"), []byte("#!/bin/sh\ncat > "+clipboardPath+"\n"), 0o755); err != nil {
		t.Fatalf("write the xclip stand-in: %v", err)
	}
	// The client runs on a desktop of its own, whatever display or SSH login the test itself runs under.
	argv := append([]string{
		"env", "-u", "WAYLAND_DISPLAY", "-u", "SSH_CONNECTION", "-u", "SSH_TTY", "DISPLAY=:0",
		"PATH=" + toolDir + string(filepath.ListSeparator) + os.Getenv("PATH"), e.cfg.Tmux,
	}, e.AttachArgv(bindingsClientCols, bindingsClientRows)...)
	pty := startInPTY(t, argv, bindingsClientCols, bindingsClientRows)
	waitForClientAttached(t, e, 15*time.Second)
	strandWindow, err := e.strandWindowTargetFor(st)
	if err != nil {
		t.Fatalf("strandWindowTargetFor: %v", err)
	}
	f := &bindingsFixture{
		e: e, pty: pty, alpha: alpha, beta: beta, selvagePane: st.SelvagePaneID,
		strandWindow: strandWindow, otherWindow: exactSessionWindowTarget(e.SessionName()) + "extra",
		recordPath: recordPath, clipboardPath: clipboardPath,
	}
	f.client = strings.TrimSpace(mustTmuxOutput(t, e, "list-clients", "-F", "#{client_name}"))
	return f
}

// send writes raw bytes into the client's terminal.
func (f *bindingsFixture) send(t *testing.T, bytes string) {
	t.Helper()
	if _, err := f.pty.master.WriteString(bytes); err != nil {
		t.Fatalf("write %q to the client pty: %v", bytes, err)
	}
}

// display returns format expanded against target.
func (f *bindingsFixture) display(t *testing.T, target, format string) string {
	t.Helper()
	return strings.TrimSpace(mustTmuxOutput(t, f.e, "display-message", "-p", "-t", target, format))
}

// currentWindow returns the name of the window the client shows.
func (f *bindingsFixture) currentWindow(t *testing.T) string {
	t.Helper()
	return strings.TrimSpace(mustTmuxOutput(t, f.e, "display-message", "-p", "-c", f.client, "#{window_name}"))
}

// waitForWindow waits until the client shows the window named want.
func (f *bindingsFixture) waitForWindow(t *testing.T, want, step string) {
	t.Helper()
	what := "the client to show the " + want + " window at step " + step
	pollkit.WaitFor(t, tmuxShortTimeout, tmuxPollInterval, what, func() bool { return f.currentWindow(t) == want })
}

// settleDelay is how long a step that should have changed nothing waits before it reads the result.
const settleDelay = 250 * time.Millisecond

// setFollow writes @lym_follow on the session named session.
func (f *bindingsFixture) setFollow(t *testing.T, session, value string) {
	t.Helper()
	if err := f.e.tmux.run("set-option", "-t", "="+session+":", followSessionOption, value); err != nil {
		t.Fatalf("set %s %s on %s: %v", followSessionOption, value, session, err)
	}
}

// follow returns @lym_follow of the session named session, empty when unset.
func (f *bindingsFixture) follow(t *testing.T, session string) string {
	t.Helper()
	return f.display(t, "="+session+":", "#{"+followSessionOption+"}")
}

// waitForFollow waits until @lym_follow of the session named session reads want.
func (f *bindingsFixture) waitForFollow(t *testing.T, session, want, step string) {
	t.Helper()
	what := followSessionOption + " of " + session + " to read " + want + " at step " + step
	pollkit.WaitFor(t, tmuxShortTimeout, tmuxPollInterval, what, func() bool { return f.follow(t, session) == want })
}

// recording is what the recorder script wrote for one call.
type recording struct {
	dir, strand, parent string
	args                []string
}

// recorderDeadline bounds how long a test waits for the recorder script a binding spawns through tmux.
// The spawn goes through a tmux server shared with the package's other parallel tests.
// Under that load it can take longer than a few seconds.
const recorderDeadline = 30 * time.Second

// awaitRecording waits for the recorder script to run and returns what it wrote.
// The record it returns is complete.
func (f *bindingsFixture) awaitRecording(t *testing.T, step string) recording {
	t.Helper()
	var raw []byte
	pollkit.WaitFor(t, recorderDeadline, tmuxPollInterval, "the recorder to run at step "+step, func() bool {
		var err error
		raw, err = os.ReadFile(f.recordPath)
		return err == nil
	})
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) < 3 {
		t.Fatalf("%s: the record = %q, want the directory, two caller lines and the arguments", step, lines)
	}
	return recording{dir: lines[0], strand: lines[1], parent: lines[2], args: lines[3:]}
}

// removeRecord drops a stale recorder file.
func (f *bindingsFixture) removeRecord(t *testing.T) {
	t.Helper()
	if err := os.Remove(f.recordPath); err != nil && !os.IsNotExist(err) {
		t.Fatalf("remove stale record: %v", err)
	}
}

// assertArgsEndInTmuxPath fails unless args is want followed by the absolute path of the fixture's tmux binary.
func (f *bindingsFixture) assertArgsEndInTmuxPath(t *testing.T, args, want []string) {
	t.Helper()
	if len(args) != len(want)+1 || !slices.Equal(args[:len(want)], want) {
		t.Errorf("recorded arguments = %q, want %q followed by the tmux path", args, want)
		return
	}
	f.assertTmuxPath(t, args[len(want)])
}

// assertTmuxPath fails unless path is the absolute path of the fixture's tmux binary.
func (f *bindingsFixture) assertTmuxPath(t *testing.T, path string) {
	t.Helper()
	if filepath.Base(path) != filepath.Base(f.e.cfg.Tmux) || !filepath.IsAbs(path) {
		t.Errorf("recorded tmux path = %q, want the absolute path of %q", path, f.e.cfg.Tmux)
	}
}

// doubleClickGap is longer than tmux's own double-click window.
// Two clicks of a test then never merge into a DoubleClick1Status event the bindings do not take.
const doubleClickGap = 350 * time.Millisecond

// click presses and releases the left mouse button on the status line row of the bar, 0 being its top line.
// The click lands on the first cell of label in that line's text.
// The bar's last line is the client's last row, and each line above it one row higher.
func (f *bindingsFixture) click(t *testing.T, row int, label string) {
	t.Helper()
	if wait := doubleClickGap - time.Since(f.lastClick); wait > 0 {
		time.Sleep(wait)
	}
	x, y := f.barCell(t, row, label)
	f.send(t, "\x1b[<0;"+strconv.Itoa(x)+";"+strconv.Itoa(y)+"M\x1b[<0;"+strconv.Itoa(x)+";"+strconv.Itoa(y)+"m")
	f.lastClick = time.Now()
}

// barCell returns the client's cell at the start of label on the bar's line row, 0 being its top line.
// The cell's column and row are both counted from 1.
func (f *bindingsFixture) barCell(t *testing.T, row int, label string) (column, clientRow int) {
	t.Helper()
	line := strings.TrimSpace(mustTmuxOutput(t, f.e, "display-message", "-c", f.client, "-p", "#{T:status-format["+strconv.Itoa(row)+"]}"))
	text := styleDirective.ReplaceAllString(line, "")
	at := strings.Index(text, label)
	if at < 0 {
		t.Fatalf("status line %d reads %q, want it to contain %q", row, text, label)
	}
	return len([]rune(text[:at])) + 2, bindingsClientRows - (len(statusFormats) - 1) + row
}

// addHiddenWindow adds a detached window after the session's last one and marks it @lym_hidden.
func (f *bindingsFixture) addHiddenWindow(t *testing.T) {
	t.Helper()
	windows, err := f.e.tmux.listSessionWindows(f.e.SessionName())
	if err != nil {
		t.Fatalf("list windows: %v", err)
	}
	last, _ := highestWindow(windows, false)
	id := strings.TrimSpace(mustTmuxOutput(t, f.e, "new-window", "-d", "-a", "-t", last.ID, "-n", "hidden", "-P", "-F", "#{window_id}"))
	if err := f.e.tmux.run("set-option", "-w", "-t", id, "@lym_hidden", "1"); err != nil {
		t.Fatalf("mark the hidden window: %v", err)
	}
}

// useButtonRow gives the shell window one button, HALT, whose verb runs in dir.
func (f *bindingsFixture) useButtonRow(t *testing.T, dir string) {
	t.Helper()
	var holder struct {
		Buttons yaml.Node `yaml:"buttons"`
	}
	if err := yaml.Unmarshal([]byte("buttons:\n  task:\n    - {label: HALT, run: 'true'}\n"), &holder); err != nil {
		t.Fatalf("decode buttons: %v", err)
	}
	f.e.cfg.Buttons = holder.Buttons
	f.e.geom.Buttons = func() (ButtonContext, error) {
		return ButtonContext{
			Place: ButtonPlaceTask,
			Beam: func() (ButtonBeam, error) {
				return ButtonBeam{Anchor: dir, Name: "beam", PrimeAnchor: t.TempDir()}, nil
			},
		}, nil
	}
	if err := f.e.withOpLock(func() error {
		f.e.pinGeometryOptionsLocked(f.strandWindow, "")
		return nil
	}); err != nil {
		t.Fatalf("re-run the geometry pins: %v", err)
	}
}

// bindingsActThroughARealClient pins what each binding does when an operator's terminal sends it:
// ESC [1;3A..D and SGR mouse clicks at the bar's cells, written into the client's pty.
// Alt+Up and Alt+Down step across windows and write follow off, past a window carrying @lym_hidden.
// Alt+Right and Alt+Left run the switch line with the told socket, client and tmux path.
// The status bar's clicks select a window, return to the shell, and toggle follow.
// A click on the lit follow button keeps the window and runs no jump.
// A click on a button runs the line pinned for it in the beam's run directory, with no caller identity
// and the told arguments.
// A click on a session button switches the client and leaves both sessions' follow state alone.
// A click in a session whose name holds a space, a quote and a hash hands the name over as one argument.
// Text marked with the mouse goes to the copy line, which is told the marking client.
// A copy reaches the client's terminal as a clipboard sequence, and the desktop clipboard of a local client only.
// A named client gets the copy also when another client was active last.
func bindingsActThroughARealClient(t *testing.T) {
	t.Parallel()
	// One rig serves every key and click step, since booting a server and a client costs more than any step.
	f := newBindingsFixture(t)
	session := f.e.SessionName()
	socketPath := strings.TrimSpace(mustTmuxOutput(t, f.e, "display-message", "-p", "#{socket_path}"))

	f.addHiddenWindow(t)
	if err := f.e.tmux.run("select-window", "-t", f.strandWindow); err != nil {
		t.Fatalf("select-window shell: %v", err)
	}
	f.setFollow(t, session, "on")

	// The windows run alpha, beta, extra, shell, hidden.
	// The step forward from the shell lands on the hidden window, so it goes on to the first window.
	// The step back from the first window lands on the hidden one, so it goes on to the shell.
	for i, step := range []struct{ key, want string }{
		{"\x1b[1;3B", "alpha"},
		{"\x1b[1;3B", "beta"},
		{"\x1b[1;3A", "alpha"},
		{"\x1b[1;3A", "shell"},
	} {
		f.send(t, step.key)
		f.waitForWindow(t, step.want, "Alt step "+strconv.Itoa(i))
		if i == 0 {
			f.waitForFollow(t, session, "off", "the first Alt step")
		}
	}

	f.setFollow(t, session, "on")
	f.removeRecord(t)
	f.send(t, "\x1b[1;3C")
	switched := f.awaitRecording(t, "Alt+Right")
	f.assertArgsEndInTmuxPath(t, switched.args, []string{"reed", "switch", "--next", "--socket", socketPath, "--client", f.client, "--tmux"})
	if got := f.follow(t, session); got != "on" {
		t.Errorf("%s = %q after Alt+Right, want on unchanged", followSessionOption, got)
	}
	f.removeRecord(t)
	f.send(t, "\x1b[1;3D")
	switchedBack := f.awaitRecording(t, "Alt+Left")
	f.assertArgsEndInTmuxPath(t, switchedBack.args, []string{"reed", "switch", "--prev", "--socket", socketPath, "--client", f.client, "--tmux"})

	// A window button selects that window, and the shell button returns to the strands' window.
	// Both write follow off.
	f.setFollow(t, session, "on")
	f.click(t, 0, " extra ")
	f.waitForWindow(t, "extra", "the extra window's button")
	f.waitForFollow(t, session, "off", "the extra window's button")
	f.setFollow(t, session, "on")
	f.click(t, 0, " shell ")
	f.waitForWindow(t, "shell", "the shell button")
	f.waitForFollow(t, session, "off", "the shell button")

	// A click on the lit follow button turns follow off, keeps the window and runs no jump.
	f.setFollow(t, session, "on")
	f.removeRecord(t)
	windowBefore := f.currentWindow(t)
	f.click(t, 2, " follow ")
	f.waitForFollow(t, session, "off", "the lit follow button")
	time.Sleep(settleDelay)
	if got := f.currentWindow(t); got != windowBefore {
		t.Errorf("a click on the lit follow button left window %q current, want %q", got, windowBefore)
	}
	if _, err := os.Stat(f.recordPath); err == nil {
		t.Errorf("a click on the lit follow button ran the recorder, want no jump")
	}

	// A click on a button runs the verb in the beam's run directory.
	// The verb exits 3, which must leave the pane out of view mode.
	beamDir := t.TempDir()
	f.useButtonRow(t, beamDir)
	f.removeRecord(t)
	f.click(t, 3, "HALT")
	pressed := f.awaitRecording(t, "the HALT button")
	gotDir, _ := filepath.EvalSymlinks(pressed.dir)
	wantDir, _ := filepath.EvalSymlinks(beamDir)
	if gotDir != wantDir {
		t.Errorf("the verb started in %q, want the beam's anchor %q", gotDir, wantDir)
	}
	if pressed.strand != "strand=" || pressed.parent != "parent=" {
		t.Errorf("caller identity = %q and %q, want neither variable set", pressed.strand, pressed.parent)
	}
	wantHead := []string{"reed", "button", "--socket", socketPath, "--tmux"}
	wantTail := []string{"--session", session, "--range", "lymbtn0", "--client", f.client}
	if len(pressed.args) != len(wantHead)+1+len(wantTail) ||
		!slices.Equal(pressed.args[:len(wantHead)], wantHead) || !slices.Equal(pressed.args[len(wantHead)+1:], wantTail) {
		t.Errorf("recorded arguments = %q, want %q, the tmux path, then %q", pressed.args, wantHead, wantTail)
	} else {
		f.assertTmuxPath(t, pressed.args[len(wantHead)])
	}

	// A click whose run directory is gone must not open view mode either: the failed directory change writes to stderr.
	f.removeRecord(t)
	if err := os.Remove(beamDir); err != nil {
		t.Fatalf("remove the run directory: %v", err)
	}
	f.click(t, 3, "HALT")
	f.awaitRecording(t, "the HALT button with its run directory gone")
	time.Sleep(settleDelay)
	if got := f.display(t, f.strandWindow, "#{pane_in_mode}"); got != "0" {
		t.Errorf("pane_in_mode after the verb exited 3 = %q, want 0", got)
	}

	// With @lym_strands unset on every window, the shell click's command leaves the current window where it is.
	if err := f.e.tmux.run("select-window", "-t", f.otherWindow); err != nil {
		t.Fatalf("select-window extra: %v", err)
	}
	if err := f.e.tmux.run("set-option", "-w", "-u", "-t", f.strandWindow, "@lym_strands"); err != nil {
		t.Fatalf("unset @lym_strands: %v", err)
	}
	if err := f.e.tmux.run("if-shell", "-F", "1", shellClickCommand); err != nil {
		t.Fatalf("run the shell click command: %v", err)
	}
	time.Sleep(settleDelay)
	if got := f.currentWindow(t); got != "extra" {
		t.Errorf("the shell click with no strands' window left window %q current, want extra", got)
	}

	// A session button switches the client to that session and leaves the follow state of both sessions as it was.
	f.setFollow(t, session, "on")
	f.setFollow(t, "other", "off")
	f.click(t, 1, " other ")
	pollkit.WaitFor(t, tmuxShortTimeout, tmuxPollInterval, "a click on the other session's button to switch the client", func() bool {
		return strings.TrimSpace(mustTmuxOutput(t, f.e, "display-message", "-p", "-c", f.client, "#{session_name}")) == "other"
	})
	if got := f.follow(t, session); got != "on" {
		t.Errorf("%s of the left session = %q after the session click, want on unchanged", followSessionOption, got)
	}
	if got := f.follow(t, "other"); got != "off" {
		t.Errorf("%s of the entered session = %q after the session click, want off unchanged", followSessionOption, got)
	}

	// A click on the unlit follow button turns follow on and runs the jump line with the told socket, session and tmux path.
	// The session shows the bar's status lines only because it is given them, since reed pins that on its own session alone.
	const oddSession = "sp ace's #1"
	if err := f.e.tmux.run("new-session", "-d", "-s", oddSession); err != nil {
		t.Fatalf("new-session %q: %v", oddSession, err)
	}
	if err := f.e.tmux.run("set-option", "-t", "="+oddSession+":", "status", strconv.Itoa(len(statusFormats))); err != nil {
		t.Fatalf("status on %q: %v", oddSession, err)
	}
	if err := f.e.tmux.run("switch-client", "-c", f.client, "-t", "="+oddSession); err != nil {
		t.Fatalf("switch-client to %q: %v", oddSession, err)
	}
	f.setFollow(t, oddSession, "off")
	f.removeRecord(t)
	f.click(t, 2, " follow ")
	f.waitForFollow(t, oddSession, "on", "the unlit follow button")
	jumped := f.awaitRecording(t, "the unlit follow button")
	f.assertArgsEndInTmuxPath(t, jumped.args, []string{"reed", "follow", "--socket", socketPath, "--session", oddSession, "--tmux"})

	// Text marked with the mouse is copied when the button is let go, with no key pressed.
	// That holds also when it is let go outside the marked pane.
	const marked = "marked words"
	pane := strings.TrimSpace(mustTmuxOutput(t, f.e, "new-window", "-t", "="+oddSession+":", "-P", "-F", "#{pane_id}", "echo '"+marked+"'; exec sleep 300"))
	neighbour := strings.TrimSpace(mustTmuxOutput(t, f.e, "split-window", "-h", "-d", "-t", pane, "-P", "-F", "#{pane_id}", "exec sleep 300"))
	pollkit.WaitFor(t, tmuxTimeout, tmuxPollInterval, "the text to mark to show", func() bool {
		return strings.Contains(mustTmuxOutput(t, f.e, "capture-pane", "-p", "-t", pane), marked)
	})
	neighbourLeft, err := strconv.Atoi(f.display(t, neighbour, "#{pane_left}"))
	if err != nil {
		t.Fatalf("read the position of pane %s: %v", neighbour, err)
	}
	wantCopyTail := []string{"--client", f.client, marked}
	otherColumn, otherRow := f.barCell(t, 1, " other ")
	for _, release := range []struct {
		step        string
		column, row int
	}{
		{"a mouse marking let go in its pane", 31, 1},
		{"a mouse marking let go over the neighbouring pane", neighbourLeft + 2, 1},
		{"a mouse marking let go on the status bar", 31, bindingsClientRows},
		{"a mouse marking let go on another session's button", otherColumn, otherRow},
	} {
		f.removeRecord(t)
		f.markFirstLine(t, pane, release.column, release.row)
		copied := f.awaitRecording(t, release.step)
		if head := len(copied.args) - len(wantCopyTail); head < 0 || !slices.Equal(copied.args[head:], wantCopyTail) {
			t.Errorf("%s: the copy line got %q, want it to end in %q", release.step, copied.args, wantCopyTail)
		} else {
			f.assertArgsEndInTmuxPath(t, copied.args[:head], []string{"reed", "copy", "--socket", socketPath, "--tmux"})
		}
	}

	const desktopWords = "desktop words"
	f.pty.forget()
	if err := CopyToClipboard(f.e.cfg.Tmux, socketPath, f.client, []byte(desktopWords)); err != nil {
		t.Fatalf("CopyToClipboard for the desktop's client: %v", err)
	}
	// The terminal gets the text in base64.
	pollkit.WaitFor(t, tmuxShortTimeout, tmuxPollInterval, "the terminal to get the clipboard sequence", func() bool {
		return f.pty.drew("\x1b]52;") && f.pty.drew("ZGVza3RvcCB3b3Jkcw==")
	})
	if got, err := os.ReadFile(f.clipboardPath); err != nil || string(got) != desktopWords {
		t.Errorf("the desktop clipboard = %q, %v; want %q", got, err, desktopWords)
	}

	remoteArgv := []string{
		"env", "SSH_CONNECTION=10.0.0.2 50000 10.0.0.1 22", "DISPLAY=:0", "PATH=" + filepath.Dir(f.clipboardPath),
		mustLookPath(t, f.e.cfg.Tmux), "-S", socketPath, "attach-session", "-t", "=other",
	}
	remote := startInPTY(t, remoteArgv, bindingsClientCols, bindingsClientRows)
	pollkit.WaitFor(t, tmuxLongTimeout, tmuxPollInterval, "the SSH client to become the most recently active one", func() bool {
		if _, err := remote.master.WriteString("x"); err != nil {
			t.Fatalf("write to the SSH client: %v", err)
		}
		pid, _, ok := copyingClient(mustTmuxOutput(t, f.e, "list-clients", "-F", clientActivityFormat), "")
		return ok && pid == remote.cmd.Process.Pid
	})
	remote.forget()
	if err := CopyToClipboard(f.e.cfg.Tmux, socketPath, "", []byte("from the SSH client")); err != nil {
		t.Fatalf("CopyToClipboard for the SSH client: %v", err)
	}
	pollkit.WaitFor(t, tmuxShortTimeout, tmuxPollInterval, "the SSH terminal to get the clipboard sequence", func() bool {
		return remote.drew("\x1b]52;") && remote.drew("ZnJvbSB0aGUgU1NIIGNsaWVudA==")
	})
	if got, err := os.ReadFile(f.clipboardPath); err != nil || string(got) != desktopWords {
		t.Errorf("the desktop clipboard after a copy over SSH = %q, %v; want %q unchanged", got, err, desktopWords)
	}
	const namedWords = "named client words"
	if err := CopyToClipboard(f.e.cfg.Tmux, socketPath, f.client, []byte(namedWords)); err != nil {
		t.Fatalf("CopyToClipboard for a named client: %v", err)
	}
	if got, err := os.ReadFile(f.clipboardPath); err != nil || string(got) != namedWords {
		t.Errorf("the desktop clipboard after a copy naming the local client = %q, %v; want %q", got, err, namedWords)
	}
}

// markFirstLine marks pane's top line with the left mouse button, dragging past the line's text.
// It lets the button go on the client's cell at column and row, both counted from 1.
func (f *bindingsFixture) markFirstLine(t *testing.T, pane string, column, row int) {
	t.Helper()
	const dragCells = 30
	if wait := doubleClickGap - time.Since(f.lastClick); wait > 0 {
		time.Sleep(wait)
	}
	var left, top int
	if _, err := fmt.Sscan(f.display(t, pane, "#{pane_left} #{pane_top}"), &left, &top); err != nil {
		t.Fatalf("read the position of pane %s: %v", pane, err)
	}
	// Mouse reports count cells from 1.
	x, y := left+1, top+1
	f.send(t, fmt.Sprintf("\x1b[<0;%d;%dM", x, y))
	f.send(t, fmt.Sprintf("\x1b[<32;%d;%dM", x+1, y))
	f.send(t, fmt.Sprintf("\x1b[<32;%d;%dM", x+dragCells, y))
	f.send(t, fmt.Sprintf("\x1b[<0;%d;%dm", column, row))
	f.lastClick = time.Now()
}

// mustLookPath returns the path of the executable name on PATH, failing the test when there is none.
func mustLookPath(t *testing.T, name string) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		t.Fatalf("look up %s: %v", name, err)
	}
	return path
}

// runButtonStrandNamesTheClickingClientsOwnPane pins which pane {strand} reads.
// It takes the name on the active pane of the clicking client's own session.
// Another client, attached to another session after it, does not change the name.
func runButtonStrandNamesTheClickingClientsOwnPane(t *testing.T) {
	t.Parallel()
	e := newIntegrationEngine(t, "off")
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	const otherSession = "other"
	if err := e.tmux.run("new-session", "-d", "-s", otherSession); err != nil {
		t.Fatalf("new-session %s: %v", otherSession, err)
	}
	strandNames := map[string]string{e.SessionName(): "tc:orch", otherSession: "tc:a-task:agent"}
	sessions := attachOneClientPerSession(t, e, e.SessionName(), otherSession)
	for _, s := range sessions {
		if err := e.tmux.run("set-option", "-p", "-t", s.paneID, strandNamePaneOption, strandNames[s.name]); err != nil {
			t.Fatalf("set the strand name on %s: %v", s.paneID, err)
		}
	}
	spec := buttonSpec{Shell: "/bin/sh", Flag: "-c", Dir: t.TempDir(), Entries: []buttonSpecEntry{
		{Index: 0, Label: "name", Run: "printf %s {strand}", Strand: true},
	}}
	specJSON, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal spec: %v", err)
	}
	if err := e.tmux.run("set-option", "-t", exactSessionWindowTarget(e.SessionName()), buttonSpecOption, string(specJSON)); err != nil {
		t.Fatalf("set the spec option: %v", err)
	}
	posix := shell.Posix()

	for _, s := range sessions {
		var scripts []string
		deps := buttonDeps{
			run: func(shellPath, flag, script, dir string) (string, int, error) {
				scripts = append(scripts, script)
				return "", 0, nil
			},
			executablePath: func() (string, error) { return "", errors.New("the entry raises no prompt") },
			anchorOf:       func(dir string) (string, error) { return dir, nil },
			sh:             posix,
		}
		runButtonVia(e.tmux, ButtonRequest{TmuxPath: e.cfg.Tmux, Session: e.SessionName(), Range: "lymbtn0", Client: s.client}, deps)

		if want := []string{"printf %s " + posix.Quote(strandNames[s.name])}; !slices.Equal(scripts, want) {
			t.Errorf("click by the client in session %s ran %q; want %q", s.name, scripts, want)
		}
	}
}

// runButtonPromptsAndReenters pins the prompting kinds of spec entry, clicked by an attached client.
// A recorder script stands in for the lym binary.
// A plain entry runs in the run directory.
// A confirm prompt is answered in the client's terminal and re-enters through the recorder with its hash and session.
// An ask prompt carries every shell and tmux metacharacter of the answer into the file intact.
// Escape at it runs nothing and leaves the answer option alone.
func runButtonPromptsAndReenters(t *testing.T) {
	t.Parallel()
	runDir := filepath.Join(t.TempDir(), "run dir")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatalf("mkdir run dir: %v", err)
	}
	recordPath := filepath.Join(t.TempDir(), "recorded-args")
	recorder := filepath.Join(t.TempDir(), "lym-recorder")
	script := "#!/bin/sh\ncase \"$1\" in slack|orch|fabric|beam) exit 0;; esac\nprintf '%s\\n' \"$@\" > " + recordPath + "\n"
	if err := os.WriteFile(recorder, []byte(script), 0o755); err != nil {
		t.Fatalf("write recorder script: %v", err)
	}

	e := newIntegrationEngine(t, "on")
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	pty := startInPTY(t, append([]string{e.cfg.Tmux}, e.AttachArgv(bindingsClientCols, bindingsClientRows)...), bindingsClientCols, bindingsClientRows)
	waitForClientAttached(t, e, 15*time.Second)
	client := strings.TrimSpace(mustTmuxOutput(t, e, "list-clients", "-t", exactSessionTarget(e.SessionName()), "-F", "#{client_name}"))

	spec := buttonSpec{Shell: "/bin/sh", Flag: "-c", Dir: runDir, Entries: []buttonSpecEntry{
		{Index: 0, Label: "where", Run: "pwd > out"},
		{Index: 1, Label: "ask", Run: "touch confirmed", Confirm: "go?"},
		{Index: 3, Label: "say", Run: "printf %s {answer} > answer", Ask: "Say what:", AskDefault: "dflt"},
	}}
	specJSON, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal spec: %v", err)
	}
	if err := e.tmux.run("set-option", "-t", exactSessionWindowTarget(e.SessionName()), buttonSpecOption, string(specJSON)); err != nil {
		t.Fatalf("set the spec option: %v", err)
	}
	posix := shell.Posix()
	deps := buttonDeps{
		run:            runButtonScript,
		executablePath: func() (string, error) { return recorder, nil },
		anchorOf:       func(dir string) (string, error) { return dir, nil },
		sh:             posix,
	}
	request := func(rangeName, clickingClient string) ButtonRequest {
		return ButtonRequest{TmuxPath: e.cfg.Tmux, SocketPath: "", Session: e.SessionName(), Range: rangeName, Client: clickingClient}
	}

	runButtonVia(e.tmux, request("lymbtn0", client), deps)
	where, err := os.ReadFile(filepath.Join(runDir, "out"))
	if err != nil {
		t.Fatalf("read out: %v", err)
	}
	gotDir, _ := filepath.EvalSymlinks(strings.TrimSpace(string(where)))
	wantDir, _ := filepath.EvalSymlinks(runDir)
	if gotDir != wantDir {
		t.Errorf("the plain entry ran in %q, want the run directory %q", gotDir, wantDir)
	}

	// confirm-before returns only once the prompt is answered, so the click runs beside the answer.
	// A "y" typed before the prompt opens lands in the pane harmlessly, so the answer is repeated until the click returns.
	prompted := make(chan struct{})
	go func() {
		defer close(prompted)
		runButtonVia(e.tmux, request("lymbtn1", client), deps)
	}()
	pollkit.WaitFor(t, tmuxTimeout, tmuxPollInterval, "the click to return after a y was typed", func() bool {
		select {
		case <-prompted:
			return true
		default:
		}
		if _, err := pty.master.WriteString("y"); err != nil {
			t.Fatalf("answer the prompt: %v", err)
		}
		return false
	})
	var recorded []string
	pollkit.WaitFor(t, tmuxTimeout, tmuxPollInterval, "the confirmed line to run the recorder", func() bool {
		raw, err := os.ReadFile(recordPath)
		recorded = strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
		return err == nil && len(recorded) > 1
	})
	for _, want := range []string{"--confirmed", buttonRunHash("touch confirmed"), e.SessionName()} {
		if !containsArg(recorded, want) {
			t.Errorf("recorded arguments = %q, want them to carry %q", recorded, want)
		}
	}

	// The rows share one client and one session option, so they run in order.
	// The Escape row comes last, so a row that wrongly ran its template would overwrite the stale value seeded before it.
	const askRun = "printf %s {answer} > answer"
	answerPath := filepath.Join(runDir, "answer")
	answerTarget := exactSessionWindowTarget(e.SessionName())
	typeAnswer := func(typed string) {
		t.Helper()
		for _, path := range []string{answerPath, recordPath} {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				t.Fatalf("clear %s: %v", path, err)
			}
		}
		pty.forget()
		returned := make(chan struct{})
		go func() {
			defer close(returned)
			runButtonVia(e.tmux, request("lymbtn3", client), deps)
		}()
		pollkit.WaitFor(t, tmuxTimeout, tmuxPollInterval, "the ask prompt to draw", func() bool { return pty.drew("Say what:") })
		if _, err := pty.master.WriteString(typed); err != nil {
			t.Fatalf("type the answer: %v", err)
		}
		pollkit.WaitFor(t, tmuxTimeout, tmuxPollInterval, "the click to return after the answer was typed", func() bool {
			select {
			case <-returned:
				return true
			default:
				return false
			}
		})
	}

	const typedAnswer = "it's \"q\" \\ $HOME ; ~ #{session_name} a  b"
	typeAnswer(typedAnswer + "\r")
	pollkit.WaitFor(t, tmuxTimeout, tmuxPollInterval, "the answered line to run the recorder", func() bool {
		_, err := os.Stat(recordPath)
		return err == nil
	})
	answered := request("lymbtn3", client)
	answered.Answered, answered.Hash = true, buttonRunHash(askRun)
	runButtonVia(e.tmux, answered, deps)
	got, err := os.ReadFile(answerPath)
	if err != nil {
		t.Fatalf("read answer: %v", err)
	}
	if string(got) != typedAnswer {
		t.Errorf("the ask entry wrote %q, want %q", got, typedAnswer)
	}

	if err := e.tmux.run("set-option", "-t", answerTarget, buttonAnswerOption, "stale"); err != nil {
		t.Fatalf("seed the answer option: %v", err)
	}
	typeAnswer("\x1b")
	if _, err := os.Stat(recordPath); err == nil {
		t.Errorf("an answered line ran after Escape, want no re-entry")
	}
	if got := strings.TrimSpace(mustTmuxOutput(t, e, "show-options", "-qv", "-t", answerTarget, buttonAnswerOption)); got != "stale" {
		t.Errorf("the answer option = %q after Escape, want it left at %q", got, "stale")
	}
}

// clientAgentPaneReadsEachClientsOwnSession pins that each client's read names the active pane of its own session.
// The result does not depend on which client was active last.
func clientAgentPaneReadsEachClientsOwnSession(t *testing.T) {
	t.Parallel()
	e := newIntegrationEngine(t, "off")
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	const otherSession = "other"
	if err := e.tmux.run("new-session", "-d", "-s", otherSession); err != nil {
		t.Fatalf("new-session %s: %v", otherSession, err)
	}
	socketPath := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "#{socket_path}"))

	strandNames := map[string]string{e.SessionName(): "tc:orch", otherSession: "tc:a-task:agent"}
	sessions := attachOneClientPerSession(t, e, e.SessionName(), otherSession)
	for _, s := range sessions {
		if err := e.tmux.run("set-option", "-p", "-t", s.paneID, strandNamePaneOption, strandNames[s.name]); err != nil {
			t.Fatalf("set the strand name on %s: %v", s.paneID, err)
		}
	}

	for _, s := range sessions {
		got, err := ClientAgentPane(e.cfg.Tmux, socketPath, s.client)
		if err != nil {
			t.Errorf("ClientAgentPane(%q): %v", s.client, err)
			continue
		}
		if want := (AgentPane{PaneID: s.paneID, StrandName: strandNames[s.name]}); got != want {
			t.Errorf("ClientAgentPane(%q) in session %s = %+v; want %+v", s.client, s.name, got, want)
		}
	}
}

// clientAgentPaneReadsTheMarkAndReportsWhatItCannotRead pins the RC mark read and what it cannot read:
// a pane with no strand name, a client that is not attached and a server that does not answer.
// The rows share one attached client and change its pane's options in turn, so the subtests run in order.
func clientAgentPaneReadsTheMarkAndReportsWhatItCannotRead(t *testing.T) {
	t.Parallel()
	e := newSharedServerEngine(t)
	s := attachOneClientPerSession(t, e, e.SessionName())[0]
	socketPath := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", s.paneID, "#{socket_path}"))
	setPaneOption := func(option, value string) {
		t.Helper()
		if value == "" {
			mustTmuxOutput(t, e, "set-option", "-p", "-u", "-t", s.paneID, option)
			return
		}
		mustTmuxOutput(t, e, "set-option", "-p", "-t", s.paneID, option, value)
	}

	t.Run("AgentPaneWithTheMark", func(t *testing.T) {
		setPaneOption(strandNamePaneOption, "scout")
		setPaneOption(remoteControlPaneOption, "1")

		got, err := ClientAgentPane(e.cfg.Tmux, socketPath, s.client)

		if err != nil {
			t.Fatalf("ClientAgentPane(%q): %v", s.client, err)
		}
		if want := (AgentPane{PaneID: s.paneID, StrandName: "scout", RemoteControlOn: true}); got != want {
			t.Errorf("ClientAgentPane(%q) = %+v; want %+v", s.client, got, want)
		}
	})

	t.Run("PaneWithNoStrandName", func(t *testing.T) {
		setPaneOption(strandNamePaneOption, "")
		setPaneOption(remoteControlPaneOption, "")

		got, err := ClientAgentPane(e.cfg.Tmux, socketPath, s.client)

		if err != nil {
			t.Fatalf("ClientAgentPane(%q): %v", s.client, err)
		}
		if want := (AgentPane{PaneID: s.paneID}); got != want {
			t.Errorf("ClientAgentPane(%q) = %+v; want %+v", s.client, got, want)
		}
	})

	t.Run("ClientNotListed", func(t *testing.T) {
		const client = "/dev/pts/no-such-client"

		_, err := ClientAgentPane(e.cfg.Tmux, socketPath, client)

		if want := `no client "` + client + `" is attached`; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ClientAgentPane(%q) error = %v; want it to contain %q", client, err, want)
		}
	})

	t.Run("TmuxError", func(t *testing.T) {
		_, err := ClientAgentPane(e.cfg.Tmux, filepath.Join(t.TempDir(), "no-server.sock"), s.client)

		if want := `read the active pane of client "` + s.client + `"`; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ClientAgentPane on a socket nothing listens on error = %v; want it to contain %q", err, want)
		}
	})
}

// markingAnUnknownPaneNamesIt pins that tmux's refusal of a pane that no longer exists
// is returned as an error that names the pane.
func markingAnUnknownPaneNamesIt(t *testing.T) {
	t.Parallel()
	e := newSharedServerEngine(t)
	opened := strings.Fields(mustTmuxOutput(t, e, "new-window", "-d", "-P", "-F", "#{window_id} #{pane_id}", "-t", exactSessionWindowTarget(e.SessionName())))
	window, pane := opened[0], opened[1]
	mustTmuxOutput(t, e, "kill-window", "-t", window)

	err := markPaneRemoteControlOnVia(e.tmux, pane)

	// tmux's own wording of the refusal differs between versions, so only reed's part is pinned.
	if want := "set the RC mark on pane " + pane; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("markPaneRemoteControlOnVia(%s) error = %v; want it to contain %q", pane, err, want)
	}
}

// markRemoteControlOnMarksTheStrandsPane pins that the mark lands on the pane the strand is bound to.
func markRemoteControlOnMarksTheStrandsPane(t *testing.T) {
	t.Parallel()
	e := newSharedServerEngine(t)
	pane := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", exactSessionWindowTarget(e.SessionName()), "#{pane_id}"))
	if err := os.MkdirAll(e.stateDir(), 0o755); err != nil {
		t.Fatalf("mkdir state dir: %v", err)
	}
	st := &ReedState{Strands: []Strand{{GUID: "a", PaneID: pane, Display: render.Display{Anchor: render.AnchorOwnWindow}}}}
	if err := SaveState(e.stateDir(), st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}

	if err := e.MarkRemoteControlOn("a"); err != nil {
		t.Fatalf("MarkRemoteControlOn: %v", err)
	}

	got := strings.TrimSpace(mustTmuxOutput(t, e, "show-options", "-p", "-v", "-t", pane, remoteControlPaneOption))
	if got != remoteControlPaneMark {
		t.Errorf("%s on pane %s = %q; want %q", remoteControlPaneOption, pane, got, remoteControlPaneMark)
	}
}

// operatorActiveReadsAClientsKeystroke pins that a client's #{pane_id} in list-clients is its active pane.
// A keystroke from that client makes OperatorActive read the pane active.
func operatorActiveReadsAClientsKeystroke(t *testing.T) {
	t.Parallel()
	e := newIntegrationEngine(t, "off")
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	strand, err := e.AddStrand(AddSpec{Cmd: "cat", Display: render.Display{Anchor: render.AnchorOwnWindow}})
	if err != nil {
		t.Fatalf("AddStrand: %v", err)
	}
	other, err := e.AddStrand(AddSpec{Cmd: "cat", Display: render.Display{Anchor: render.AnchorOwnWindow}})
	if err != nil {
		t.Fatalf("AddStrand(other): %v", err)
	}
	if err := e.tmux.run("new-window", "-d", "-t", exactSessionWindowTarget(e.SessionName()), "-n", "extra"); err != nil {
		t.Fatalf("new-window: %v", err)
	}

	client := startInPTY(t, append([]string{e.cfg.Tmux}, e.AttachArgv(120, 30)...), 120, 30)
	waitForClientAttached(t, e, 15*time.Second)
	// The attach pre-flight selects the newest agent window, which is other's window.
	if err := e.tmux.run("select-window", "-t", windowOfPane(t, e, strand.PaneID)); err != nil {
		t.Fatalf("select-window: %v", err)
	}
	if err := e.tmux.run("select-pane", "-t", strand.PaneID); err != nil {
		t.Fatalf("select-pane: %v", err)
	}

	if _, err := client.master.Write([]byte("x")); err != nil {
		t.Fatalf("write keystroke to the client pty: %v", err)
	}

	deadline := time.Now().Add(10 * time.Second)
	for {
		active, quiet, err := e.OperatorActive(strand.GUID)
		if err != nil {
			t.Fatalf("OperatorActive: %v", err)
		}
		if quiet != 5*time.Second {
			t.Fatalf("quiet = %v, want the 5s default", quiet)
		}
		if active {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("OperatorActive never read the keystroked pane as active")
		}
		time.Sleep(50 * time.Millisecond)
	}

	active, _, err := e.OperatorActive(other.GUID)
	if err != nil {
		t.Fatalf("OperatorActive(other): %v", err)
	}
	if active {
		t.Errorf("OperatorActive(%s) = true, want false for a pane the client is not on", other.GUID)
	}
}

// readMouseOption returns the value of the live "mouse" server-global option, without the name.
func readMouseOption(t *testing.T, e *Engine) string {
	t.Helper()
	out, err := e.tmux.output("show-options", "-g", "mouse")
	if err != nil {
		t.Fatalf("show-options -g mouse: %v", err)
	}
	// show-options prints "mouse <value>".
	fields := strings.Fields(out)
	if len(fields) != 2 {
		t.Fatalf("show-options -g mouse = %q, want two fields (name value)", out)
	}
	return fields[1]
}

// upPinsTheMouseOptionAtBoot pins that Up boots the live server with the configured mouse option.
func upPinsTheMouseOptionAtBoot(t *testing.T) {
	t.Parallel()
	for _, mouse := range []string{"off", "on"} {
		t.Run(mouse, func(t *testing.T) {
			t.Parallel()
			e := newIntegrationEngine(t, mouse)
			if _, err := e.Up(); err != nil {
				t.Fatalf("Up(): %v", err)
			}
			if got := readMouseOption(t, e); got != mouse {
				t.Errorf("show-options -g mouse after boot with Mouse=%q = %q, want %q", mouse, got, mouse)
			}
		})
	}
}

// upDoesNotToggleMouseOnALiveSession pins that the live mouse option stays put without a server restart:
// on a session booted with Mouse="off", an Up with Mouse="on" leaves it "off".
func upDoesNotToggleMouseOnALiveSession(t *testing.T) {
	t.Parallel()
	e1 := newIntegrationEngine(t, "off")
	if _, err := e1.Up(); err != nil {
		t.Fatalf("first Up(): %v", err)
	}
	if got := readMouseOption(t, e1); got != "off" {
		t.Fatalf("show-options -g mouse after first boot = %q, want %q", got, "off")
	}

	// e1's geometry makes the second Engine target the same socket and session rather than a fresh temp dir.
	cfg2 := e1.cfg
	cfg2.Mouse = "on"
	e2 := New(cfg2, e1.geom, testScrub)
	if _, err := e2.Up(); err != nil {
		t.Fatalf("second Up() against the already-up session: %v", err)
	}

	if got := readMouseOption(t, e1); got != "off" {
		t.Errorf("show-options -g mouse after a second Up() with Mouse=on against an already-up session = %q, want still %q (no live toggle without restart)", got, "off")
	}
}
