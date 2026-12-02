//go:build linux

// bindings_integration_test.go drives the Alt-key and status-bar bindings against a real tmux server.
// The terminal's own byte sequences go into the client's pty (ESC [1;3A..D, SGR mouse clicks at the bar's cells).
// That exercises the whole key path.
// The client is attached through the pty harness attachgeometry_integration_test.go defines.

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

	"github.com/Knatte18/loomyard/internal/buildvcs"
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
// The executable the Alt+Left/Right bindings name is a recorder script under a directory containing `#`,
// and it writes its arguments to recordPath.
type bindingsFixture struct {
	e                         *Engine
	pty                       *attachGeometryPTY
	client                    string
	alpha, beta               Strand
	selvagePane               string
	strandWindow, otherWindow string
	recordPath                string
}

func newBindingsFixture(t *testing.T) *bindingsFixture {
	t.Helper()

	scriptDir := filepath.Join(t.TempDir(), "dir#hash")
	if err := os.MkdirAll(scriptDir, 0o755); err != nil {
		t.Fatalf("mkdir recorder dir: %v", err)
	}
	recordPath := filepath.Join(t.TempDir(), "recorded-args")
	scriptPath := filepath.Join(scriptDir, "lym-recorder")
	// The bar's state jobs also run this script, as `slack bar` and `fabric sync-status`, at every redraw.
	// It records nothing for those.
	script := "#!/bin/sh\ncase \"$1\" in slack|orch|fabric) exit 0;; esac\nprintf '%s\\n' \"$@\" > " + recordPath + "\n"
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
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
	// so every bindings test passes only when the attach pre-flight re-asserts it.
	if err := e.tmux.run("set-option", "-p", "-u", "-t", st.SelvagePaneID, consolePaneOption); err != nil {
		t.Fatalf("unset the console marker: %v", err)
	}

	pty := startInPTY(t, append([]string{e.cfg.Tmux}, e.AttachArgv(bindingsClientCols, bindingsClientRows)...), bindingsClientCols, bindingsClientRows)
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

func (f *bindingsFixture) activePane(t *testing.T) string {
	t.Helper()
	return f.display(t, f.strandWindow, "#{pane_id}")
}

// currentWindow returns the name of the window the client shows.
func (f *bindingsFixture) currentWindow(t *testing.T) string {
	t.Helper()
	return strings.TrimSpace(mustTmuxOutput(t, f.e, "display-message", "-p", "-c", f.client, "#{window_name}"))
}

// settle gives tmux time to process a key that should have changed nothing.
func settle() { time.Sleep(doubleClickGap) }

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

// assertFollow fails unless @lym_follow of the fixture's own session reads want.
func (f *bindingsFixture) assertFollow(t *testing.T, want string) {
	t.Helper()
	if got := f.follow(t, f.e.SessionName()); got != want {
		t.Errorf("%s = %q, want %q", followSessionOption, got, want)
	}
}

// awaitRecord waits for the recorder lym to write the arguments of a follow jump and returns them.
func (f *bindingsFixture) awaitRecord(t *testing.T) []string {
	t.Helper()
	var args []string
	waitUntil(t, recorderDeadline, "the recorder never finished writing", func() bool {
		raw, err := os.ReadFile(f.recordPath)
		args = strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
		return err == nil && len(args) == 8
	})
	return args
}

// removeRecord drops a stale recorder file.
func (f *bindingsFixture) removeRecord(t *testing.T) {
	t.Helper()
	if err := os.Remove(f.recordPath); err != nil && !os.IsNotExist(err) {
		t.Fatalf("remove stale record: %v", err)
	}
}

// wantFollowRecord returns the arguments the recorder lym writes for a follow jump of session on the told socket.
// The tmux path itself is checked apart, so the list ends at the --tmux flag.
func wantFollowRecord(socketPath, session string) []string {
	return []string{"reed", "follow", "--socket", socketPath, "--session", session, "--tmux"}
}

// doubleClickGap is longer than tmux's own double-click window.
// Two clicks of a test then never merge into a DoubleClick1Status event the bindings do not take.
const doubleClickGap = 400 * time.Millisecond

// click presses and releases the left mouse button on the status line row (0, 1 or 2) of the three-line bar.
// The click lands on the first cell of label in that line's text.
// The row sits 2 - row lines above the client's last row.
func (f *bindingsFixture) click(t *testing.T, row int, label string) {
	t.Helper()
	time.Sleep(doubleClickGap)
	line := strings.TrimSpace(mustTmuxOutput(t, f.e, "display-message", "-c", f.client, "-p", "#{T:status-format["+strconv.Itoa(row)+"]}"))
	text := styleDirective.ReplaceAllString(line, "")
	at := strings.Index(text, label)
	if at < 0 {
		t.Fatalf("status line %d reads %q, want it to contain %q", row, text, label)
	}
	x := len([]rune(text[:at])) + 2
	y := bindingsClientRows - 2 + row
	f.send(t, "\x1b[<0;"+strconv.Itoa(x)+";"+strconv.Itoa(y)+"M\x1b[<0;"+strconv.Itoa(x)+";"+strconv.Itoa(y)+"m")
}

func TestBindings_AltUpDownStepWindowsInIndexOrderPastHiddenOnes(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	f := newBindingsFixture(t)
	if _, err := f.e.AddStrand(AddSpec{NameOverride: "agent", Cmd: "sleep 300", Display: render.Display{Anchor: render.AnchorOwnWindow}}); err != nil {
		t.Fatalf("AddStrand(agent): %v", err)
	}
	overview, err := f.e.AddStrand(AddSpec{NameOverride: "status", Cmd: "sleep 300", Display: render.Display{Anchor: render.AnchorOverview}})
	if err != nil {
		t.Fatalf("AddStrand(overview): %v", err)
	}
	// The recorder lym exits at once, which would close an OpenWindow window,
	// so each hidden window is a plain detached one marked by hand.
	for _, name := range []string{"hidden-one", "hidden-two"} {
		windows, err := f.e.tmux.listSessionWindows(f.e.SessionName())
		if err != nil {
			t.Fatalf("list windows: %v", err)
		}
		last, _ := highestWindow(windows, false)
		id := strings.TrimSpace(mustTmuxOutput(t, f.e, "new-window", "-d", "-a", "-t", last.ID, "-n", name, "-P", "-F", "#{window_id}"))
		if err := f.e.tmux.run("set-option", "-w", "-t", id, "@lym_hidden", "1"); err != nil {
			t.Fatalf("mark %s hidden: %v", name, err)
		}
	}
	if err := f.e.tmux.run("select-window", "-t", windowOfPane(t, f.e, overview.PaneID)); err != nil {
		t.Fatalf("select-window overview: %v", err)
	}

	f.setFollow(t, f.e.SessionName(), "on")

	for i, step := range []struct {
		key  string
		want string
	}{
		{"\x1b[1;3B", "alpha"},
		{"\x1b[1;3B", "beta"},
		{"\x1b[1;3B", "extra"},
		{"\x1b[1;3B", "agent"},
		{"\x1b[1;3B", "shell"},
		{"\x1b[1;3B", "overview"},
		{"\x1b[1;3A", "shell"},
		{"\x1b[1;3A", "agent"},
		{"\x1b[1;3A", "extra"},
		{"\x1b[1;3A", "beta"},
		{"\x1b[1;3A", "alpha"},
		{"\x1b[1;3A", "overview"},
	} {
		f.send(t, step.key)
		waitUntil(t, 5*time.Second, "the Alt step never reached the "+step.want+" window", func() bool { return f.currentWindow(t) == step.want })
		if i == 0 {
			f.assertFollow(t, "off")
		}
	}
}

func TestBindings_StatusBarClicksSelectAndZoomByRangeType(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	f := newBindingsFixture(t)
	session := f.e.SessionName()
	socketPath := strings.TrimSpace(mustTmuxOutput(t, f.e, "display-message", "-p", "#{socket_path}"))
	// The shell and window clicks write follow off, so each starts from follow on.
	clickFollowingOn := func(row int, label string) {
		t.Helper()
		f.setFollow(t, session, "on")
		f.click(t, row, label)
	}

	// The shell button selects the shell window from a strand's own window.
	if err := f.e.tmux.run("select-window", "-t", windowOfPane(t, f.e, f.alpha.PaneID)); err != nil {
		t.Fatalf("select-window alpha: %v", err)
	}
	clickFollowingOn(0, " shell ")
	waitUntil(t, 5*time.Second, "a click on shell from alpha's own window never selected the shell window", func() bool { return f.currentWindow(t) == "shell" })
	f.assertFollow(t, "off")

	// A window button selects that window, and a click on the current window's own button writes follow off too.
	clickFollowingOn(0, " extra ")
	waitUntil(t, 5*time.Second, "a click on the extra window's button never selected it", func() bool { return f.currentWindow(t) == "extra" })
	f.assertFollow(t, "off")
	clickFollowingOn(0, " extra ")
	settle()
	if got := f.currentWindow(t); got != "extra" {
		t.Errorf("a click on the current window's button left window %q current, want extra", got)
	}
	f.assertFollow(t, "off")

	// The shell button from the second window returns to the strands' window.
	clickFollowingOn(0, " shell ")
	waitUntil(t, 5*time.Second, "a click on shell from the second window never returned to the strands' window", func() bool {
		return f.currentWindow(t) != "extra"
	})
	f.assertFollow(t, "off")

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
	settle()
	if got := f.currentWindow(t); got != "extra" {
		t.Errorf("the shell click with no strands' window left window %q current, want extra", got)
	}

	// The follow button on line 3 toggles the state: a click from on writes off, keeps the window and runs no recorder.
	// A click from off writes on and runs the jump line with the told socket, this session and the tmux path.
	f.setFollow(t, session, "on")
	f.removeRecord(t)
	windowBefore := f.currentWindow(t)
	f.click(t, 2, " follow ")
	waitUntil(t, 5*time.Second, "a click on the lit follow button never turned follow off", func() bool { return f.follow(t, session) == "off" })
	settle()
	if got := f.currentWindow(t); got != windowBefore {
		t.Errorf("a click on the lit follow button left window %q current, want %q", got, windowBefore)
	}
	if _, err := os.Stat(f.recordPath); err == nil {
		t.Errorf("a click on the lit follow button ran the recorder, want no jump")
	}
	f.click(t, 2, " follow ")
	waitUntil(t, 5*time.Second, "a click on the unlit follow button never turned follow on", func() bool { return f.follow(t, session) == "on" })
	args := f.awaitRecord(t)
	if want := wantFollowRecord(socketPath, session); !slices.Equal(args[:7], want) {
		t.Errorf("recorded arguments = %q, want %q followed by the tmux path", args, want)
	}
	if filepath.Base(args[7]) != filepath.Base(f.e.cfg.Tmux) || !filepath.IsAbs(args[7]) {
		t.Errorf("recorded tmux path = %q, want the absolute path of %q", args[7], f.e.cfg.Tmux)
	}

	// A run button switches the client to that session and leaves the follow state of both sessions as it was.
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

	// The jump line names the clicking client's session as one argument, however the name is spelled.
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
	odd := f.awaitRecord(t)
	if odd[5] != oddSession {
		t.Errorf("recorded session = %q, want %q intact (full record %q)", odd[5], oddSession, odd)
	}
}

func TestBindings_AltLeftRightRunTheSwitchCommandWithTheToldPaths(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	f := newBindingsFixture(t)
	socketPath := strings.TrimSpace(mustTmuxOutput(t, f.e, "display-message", "-p", "#{socket_path}"))
	f.setFollow(t, f.e.SessionName(), "on")

	for _, step := range []struct{ key, direction string }{
		{"\x1b[1;3C", "--next"},
		{"\x1b[1;3D", "--prev"},
	} {
		if err := os.Remove(f.recordPath); err != nil && !os.IsNotExist(err) {
			t.Fatalf("remove stale record: %v", err)
		}
		f.send(t, step.key)
		waitUntil(t, recorderDeadline, "the recorder never ran for "+step.direction, func() bool {
			_, err := os.Stat(f.recordPath)
			return err == nil
		})
		var args []string
		waitUntil(t, recorderDeadline, "the recorder never finished writing", func() bool {
			raw, err := os.ReadFile(f.recordPath)
			args = strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
			return err == nil && len(args) == 9
		})
		want := []string{"reed", "switch", step.direction, "--socket", socketPath, "--client", f.client, "--tmux"}
		if !slices.Equal(args[:8], want) {
			t.Errorf("recorded arguments = %q, want %q followed by the tmux path", args, want)
		}
		if filepath.Base(args[8]) != filepath.Base(f.e.cfg.Tmux) || !filepath.IsAbs(args[8]) {
			t.Errorf("recorded tmux path = %q, want the absolute path of %q", args[8], f.e.cfg.Tmux)
		}
	}
	f.assertFollow(t, "on")
}

// TestWithOpLock_RepinsBindingsAnOlderBuildPinned pins that the op lock re-pins the status formats and bindings.
// It does so before its step, when the server's build stamp is missing or older than the running build.
// A stamp of the same or a newer build leaves them alone, as does a running binary with no VCS stamp.
// The stamp is server-global, so each row runs on a server of its own.
func TestWithOpLock_RepinsBindingsAnOlderBuildPinned(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()

	commitTime := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	running := buildvcs.Identity{Revision: "474fb6680aaaabbbbccccddddeeeeffff0000111", Time: commitTime}
	older := buildvcs.Identity{Revision: "675728800aaaabbbbccccddddeeeeffff0000111", Time: commitTime.Add(-time.Hour)}
	newer := buildvcs.Identity{Revision: "999999999aaaabbbbccccddddeeeeffff0000111", Time: commitTime.Add(time.Hour)}
	const runningStamp = "2026-10-15T12:00:00Z 474fb6680aaa"
	tests := []struct {
		name  string
		build buildvcs.Identity
		// stamp is the stamp pinned on the server before the op, none when empty.
		stamp string
		// wantStamp is the stamp the server holds after the op.
		wantStamp  string
		wantRepin  bool
		wantStamps int
	}{
		{"OlderBuildPinned", running, bindingsBuildStamp(older), runningStamp, true, 1},
		{"NoStamp", running, "", runningStamp, true, 1},
		{"OwnBuildPinned", running, runningStamp, runningStamp, false, 0},
		{"NewerBuildPinned", running, bindingsBuildStamp(newer), bindingsBuildStamp(newer), false, 0},
		{"UnstampedRunning", buildvcs.Identity{}, bindingsBuildStamp(older), bindingsBuildStamp(older), false, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newOwnServerEngine(t)
			e.build = tt.build
			if tt.stamp != "" {
				if err := e.tmux.run("set-option", "-g", bindingsBuildOption, tt.stamp); err != nil {
					t.Fatalf("pin the build stamp: %v", err)
				}
			}
			fake := recordTmuxCalls(t, e)
			stampFormat := "#{" + bindingsBuildOption + "}"

			bindKeysBeforeStep := -1
			err := e.withOpLock(func() error {
				bindKeysBeforeStep = fake.Count("bind-key")
				return nil
			})
			if err != nil {
				t.Fatalf("withOpLock() = %v; want nil", err)
			}

			if got := bindKeysBeforeStep > 0; got != tt.wantRepin {
				t.Errorf("withOpLock issued %d bind-key calls before its step; want a re-pin %v", bindKeysBeforeStep, tt.wantRepin)
			}
			if got := fake.Count("bind-key"); got != bindKeysBeforeStep {
				t.Errorf("withOpLock issued %d bind-key calls in all, %d before its step; want none after it", got, bindKeysBeforeStep)
			}
			stamps := 0
			for _, call := range fake.ArgvFor("set-option") {
				if slices.Contains(call, bindingsBuildOption) {
					stamps++
				}
			}
			if stamps != tt.wantStamps {
				t.Errorf("withOpLock wrote the build stamp %d times; want %d", stamps, tt.wantStamps)
			}
			reads := 0
			for _, call := range fake.ArgvFor("display-message") {
				if call[len(call)-1] == stampFormat {
					reads++
				}
			}
			wantReads := 0
			if tt.build.Revision != "" {
				wantReads = 1
			}
			if reads != wantReads {
				t.Errorf("withOpLock read the build stamp %d times; want %d", reads, wantReads)
			}
			var formatPins [][]string
			for _, call := range fake.Calls() {
				if call[0] == "bind-key" {
					break
				}
				if call[0] == "set-option" && slices.ContainsFunc(statusFormatPinArgvs(), func(pin []string) bool { return slices.Equal(pin, call) }) {
					formatPins = append(formatPins, call)
				}
			}
			wantFormatPins := [][]string(nil)
			if tt.wantRepin {
				wantFormatPins = statusFormatPinArgvs()
			}
			if !slices.EqualFunc(formatPins, wantFormatPins, slices.Equal[[]string]) {
				t.Errorf("withOpLock issued the status format pins %q before the first bind-key; want %q", formatPins, wantFormatPins)
			}
			if got := optionValue(t, e, "-gqv", bindingsBuildOption); got != tt.wantStamp {
				t.Errorf("the server's build stamp = %q after the op; want %q", got, tt.wantStamp)
			}
		})
	}
}

// recorderDeadline bounds how long a test waits for the recorder script a binding spawns through tmux.
// The spawn goes through a tmux server shared with the package's other parallel tests.
// Under that load it can take longer than a few seconds.
const recorderDeadline = 30 * time.Second

// TestBindings_ButtonClickRunsTheVerbInTheRunDirectory clicks a button and asserts what the pinned line runs.
// It checks the run directory and the arguments and environment.
// A failing verb must leave the pane out of view mode.
// The executable is swapped for a script that exits 3.
// The script records its working directory, whether the strand name variables are set, and its arguments.
func TestBindings_ButtonClickRunsTheVerbInTheRunDirectory(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	f := newBindingsFixture(t)
	beamDir := t.TempDir()
	recordPath := filepath.Join(t.TempDir(), "record")
	scriptPath := filepath.Join(t.TempDir(), "lym-button-recorder")
	// The bar's state jobs also run this script, as `slack bar` and `fabric sync-status`, and it records nothing for those.
	script := "#!/bin/sh\ncase \"$1\" in slack|fabric) exit 0;; esac\n{ pwd; echo \"strand=${LYM_STRAND_NAME+set}\"; echo \"parent=${LYM_PARENT+set}\"; printf '%s\\n' \"$@\"; } > " + recordPath + "\nexit 3\n"
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write recorder script: %v", err)
	}

	var holder struct {
		Buttons yaml.Node `yaml:"buttons"`
	}
	if err := yaml.Unmarshal([]byte("buttons:\n  task:\n    - {label: HALT, run: 'true'}\n    - {label: AGENT, run: 'true', window: agents}\n"), &holder); err != nil {
		t.Fatalf("decode buttons: %v", err)
	}
	f.e.cfg.Buttons = holder.Buttons
	f.e.geom.Buttons = func() (ButtonContext, error) {
		return ButtonContext{
			Place: ButtonPlaceTask,
			Beam: func() (ButtonBeam, error) {
				return ButtonBeam{Anchor: beamDir, Name: "beam", PrimeAnchor: t.TempDir()}, nil
			},
		}, nil
	}
	f.e.executablePath = func() (string, error) { return scriptPath, nil }
	if err := f.e.withOpLock(func() error {
		f.e.pinGeometryOptionsLocked(f.strandWindow, "")
		return nil
	}); err != nil {
		t.Fatalf("re-run the geometry pins: %v", err)
	}

	rowText := func(target string) string {
		return styleDirective.ReplaceAllString(f.display(t, target, "#{T:status-format[2]}"), "")
	}
	if got := rowText(f.alpha.PaneID); !strings.Contains(got, "HALT") || !strings.Contains(got, "AGENT") {
		t.Errorf("line 3 in a strand's own window = %q, want HALT and AGENT", got)
	}
	if got := rowText(f.strandWindow); !strings.Contains(got, "HALT") || strings.Contains(got, "AGENT") {
		t.Errorf("line 3 in the shell window = %q, want HALT and not AGENT", got)
	}

	socketPath := strings.TrimSpace(mustTmuxOutput(t, f.e, "display-message", "-p", "#{socket_path}"))
	f.click(t, 2, "HALT")
	var lines []string
	waitUntil(t, recorderDeadline, "the recorder never finished writing", func() bool {
		raw, err := os.ReadFile(recordPath)
		lines = strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
		return err == nil && len(lines) >= 14
	})
	gotDir, _ := filepath.EvalSymlinks(lines[0])
	wantDir, _ := filepath.EvalSymlinks(beamDir)
	if gotDir != wantDir {
		t.Errorf("the verb started in %q, want the beam's anchor %q", gotDir, wantDir)
	}
	if lines[1] != "strand=" || lines[2] != "parent=" {
		t.Errorf("caller identity = %q and %q, want neither variable set", lines[1], lines[2])
	}
	args := lines[3:]
	want := []string{"reed", "button", "--socket", socketPath, "--tmux"}
	wantTail := []string{"--session", f.e.SessionName(), "--range", "lymbtn0", "--client", f.client}
	if len(args) != len(want)+1+len(wantTail) || !slices.Equal(args[:len(want)], want) || !slices.Equal(args[len(want)+1:], wantTail) {
		t.Errorf("recorded arguments = %q, want %q, the tmux path, then %q", args, want, wantTail)
	}
	if len(args) > len(want) && (filepath.Base(args[len(want)]) != filepath.Base(f.e.cfg.Tmux) || !filepath.IsAbs(args[len(want)])) {
		t.Errorf("recorded tmux path = %q, want the absolute path of %q", args[len(want)], f.e.cfg.Tmux)
	}

	settle()
	if got := f.display(t, f.activePane(t), "#{pane_in_mode}"); got != "0" {
		t.Errorf("pane_in_mode after the verb exited 3 = %q, want 0", got)
	}

	// A click whose run directory is gone must not open view mode either: the failed directory change writes to stderr.
	if err := os.Remove(recordPath); err != nil {
		t.Fatalf("remove the record: %v", err)
	}
	if err := os.Remove(beamDir); err != nil {
		t.Fatalf("remove the run directory: %v", err)
	}
	f.click(t, 2, "HALT")
	waitUntil(t, recorderDeadline, "the recorder never ran after the run directory was removed", func() bool {
		_, err := os.Stat(recordPath)
		return err == nil
	})
	settle()
	if got := f.display(t, f.activePane(t), "#{pane_in_mode}"); got != "0" {
		t.Errorf("pane_in_mode after a click with a gone run directory = %q, want 0", got)
	}

	f.setFollow(t, f.e.SessionName(), "on")
	f.click(t, 2, "follow")
	waitUntil(t, 5*time.Second, "the follow click never toggled follow", func() bool {
		return f.follow(t, f.e.SessionName()) == "off"
	})
}
