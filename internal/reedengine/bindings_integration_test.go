//go:build linux

// bindings_integration_test.go drives the Alt-key and status-bar bindings against a real tmux server.
// The terminal's own byte sequences go into the client's pty (ESC [1;3A..D, SGR mouse clicks at the bar's cells).
// That exercises the whole key path.
// The client is attached through the pty harness attachgeometry_integration_test.go defines.
// One rig serves every key and click step, since booting a server and a client costs more than any step.

package reedengine

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"gopkg.in/yaml.v3"
)

const (
	bindingsClientCols = 120
	bindingsClientRows = 30
)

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
	// lastClick is when the fixture last sent a click, so the next one can wait out tmux's double-click window.
	lastClick time.Time
}

// recorderScript returns the shell script the fixture's executable runs.
// The bar's state jobs also run it at every redraw, and it records nothing for those.
// The jobs are `slack bar`, `beam autonomy-bar` and `fabric sync-status`.
// Otherwise it records one per line: its working directory, whether the strand name variables are set, and its arguments.
// A `reed button` call then exits 3, so a click on a button shows whether a failing verb opens view mode.
func recorderScript(recordPath string) string {
	return "#!/bin/sh\n" +
		"case \"$1\" in slack|orch|fabric|beam) exit 0;; esac\n" +
		"{ pwd; echo \"strand=${LYM_STRAND_NAME+set}\"; echo \"parent=${LYM_PARENT+set}\"; printf '%s\\n' \"$@\"; } > " + recordPath + ".tmp\n" +
		"mv " + recordPath + ".tmp " + recordPath + "\n" +
		"if [ \"$2\" = button ]; then exit 3; fi\n"
}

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

	argv := append([]string{e.cfg.Tmux}, e.AttachArgv(bindingsClientCols, bindingsClientRows)...)
	pty := startInPTY(t, argv, bindingsClientCols, bindingsClientRows)
	waitForClientAttached(t, e, 15*time.Second)
	strandWindow, err := e.strandWindowTargetFor(st)
	if err != nil {
		t.Fatalf("strandWindowTargetFor: %v", err)
	}
	f := &bindingsFixture{
		e: e, pty: pty, alpha: alpha, beta: beta, selvagePane: st.SelvagePaneID,
		strandWindow: strandWindow, otherWindow: exactSessionWindowTarget(e.SessionName()) + "extra",
		recordPath: recordPath,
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
	waitUntil(t, 5*time.Second, step+": the client never showed the "+want+" window", func() bool { return f.currentWindow(t) == want })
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
	waitUntil(t, 5*time.Second, step+": "+followSessionOption+" of "+session+" never read "+want, func() bool { return f.follow(t, session) == want })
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
// The script moves its record into place whole, so a record that exists is complete.
func (f *bindingsFixture) awaitRecording(t *testing.T, step string) recording {
	t.Helper()
	var raw []byte
	waitUntil(t, recorderDeadline, step+": the recorder never ran", func() bool {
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

// click presses and releases the left mouse button on the status line row (0, 1 or 2) of the three-line bar.
// The click lands on the first cell of label in that line's text.
// The row sits 2 - row lines above the client's last row.
func (f *bindingsFixture) click(t *testing.T, row int, label string) {
	t.Helper()
	if wait := doubleClickGap - time.Since(f.lastClick); wait > 0 {
		time.Sleep(wait)
	}
	line := strings.TrimSpace(mustTmuxOutput(t, f.e, "display-message", "-c", f.client, "-p", "#{T:status-format["+strconv.Itoa(row)+"]}"))
	text := styleDirective.ReplaceAllString(line, "")
	at := strings.Index(text, label)
	if at < 0 {
		t.Fatalf("status line %d reads %q, want it to contain %q", row, text, label)
	}
	x := len([]rune(text[:at])) + 2
	y := bindingsClientRows - 2 + row
	f.send(t, "\x1b[<0;"+strconv.Itoa(x)+";"+strconv.Itoa(y)+"M\x1b[<0;"+strconv.Itoa(x)+";"+strconv.Itoa(y)+"m")
	f.lastClick = time.Now()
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

// useButtonRow gives the shell window one button, HALT, whose verb runs in dir, and re-runs the geometry pins.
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

// TestBindings_KeysAndClicksThroughARealClient drives each binding the way an operator's terminal does.
// The Alt keys step across windows and write follow off, past a window carrying @lym_hidden.
// Alt+Right and Alt+Left run the switch line with the told socket, client and tmux path.
// The status bar's clicks select a window, return to the shell, and toggle follow.
// A click on the lit follow button keeps the window and runs no jump.
// A click on a button runs the line pinned for it in the beam's run directory.
// The run carries no caller identity and the told arguments.
// A click on a session button switches the client and leaves both sessions' follow state alone.
// A click in a session whose name holds a space, a quote and a hash hands the name over as one argument.
func TestBindings_KeysAndClicksThroughARealClient(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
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
	f.click(t, 2, "HALT")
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
	f.click(t, 2, "HALT")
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
	waitUntil(t, 5*time.Second, "a click on the other session's button never switched the client", func() bool {
		return strings.TrimSpace(mustTmuxOutput(t, f.e, "display-message", "-p", "-c", f.client, "#{session_name}")) == "other"
	})
	if got := f.follow(t, session); got != "on" {
		t.Errorf("%s of the left session = %q after the session click, want on unchanged", followSessionOption, got)
	}
	if got := f.follow(t, "other"); got != "off" {
		t.Errorf("%s of the entered session = %q after the session click, want off unchanged", followSessionOption, got)
	}

	// A click on the unlit follow button turns follow on and runs the jump line with the told socket, session and tmux path.
	// The session shows three status lines only because it is given them, since reed pins that on its own session alone.
	const oddSession = "sp ace's #1"
	if err := f.e.tmux.run("new-session", "-d", "-s", oddSession); err != nil {
		t.Fatalf("new-session %q: %v", oddSession, err)
	}
	if err := f.e.tmux.run("set-option", "-t", "="+oddSession+":", "status", "3"); err != nil {
		t.Fatalf("status 3 on %q: %v", oddSession, err)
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
}
