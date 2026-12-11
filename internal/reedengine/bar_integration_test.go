//go:build linux

// bar_integration_test.go checks the status bar against a real tmux server and an attached client.
// It asserts which button is lit, which windows get a button, the wait mark, the session line and the check mark.
// The formats are expanded with display-message -c <client>.
// The client's own session and current window are therefore the context.
// The client attaches through the pty harness that attachgeometry_integration_test.go defines.

package reedengine

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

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
// Callers pass a #{T:status-format[N]} format so the strftime parts are filled in as the status line does.
func (f *barFixture) expand(t *testing.T, format string) string {
	t.Helper()
	return strings.TrimSpace(mustTmuxOutput(t, f.e, "display-message", "-c", f.client, "-p", format))
}

// TestBar_ThreeLinesExpandAsAClientRendersThem expands the window, session and toggle lines for one attached client.
// One rig serves all steps.
// Line 1 lights the shell button or the current window's button, and gives every visible window one button.
// Own windows take their segment's color, are underscored until first selected, and carry their strands' wait marks.
// The overview window's button comes first in the plain unlit style.
// Line 2 lists each session once: the client's session lit with its full name and the others cut to 12 characters.
// It has no stray comma from a second loop format, and the session carrying @lym_prime_session comes ahead of the rest.
// With no session marked, the first loop draws nothing.
// The second loop's order is session name on tmux 3.4 and session id on newer tmux, so the test asserts no order.
// Line 2 shows the check mark before the clock:
// absent while unset, styled by its running state with growing seconds, then green or red without seconds, then gone.
// Line 3 starts with the follow button, lit while @lym_follow is unset and unlit while it is off.
func TestBar_ThreeLinesExpandAsAClientRendersThem(t *testing.T) {
	tiergate.Require(t, 2)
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
