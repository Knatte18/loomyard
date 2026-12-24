// faketmux_test.go holds the one scripted tmux fake for what real tmux cannot be driven into: an injected failure,
// an answer it never gives, or a check of only the calls the engine sends; use it, not a hand-written recording closure.
// A case that reads what tmux answers runs in tier2 against a real server, where the fake only records the calls.

package reedengine

import (
	"errors"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// sessionListVerb is the verb name the fake gives the session-wide pane listing (list-panes -s),
// so the per-window list-panes calls stay countable apart from it.
const sessionListVerb = "list-panes-session"

// serverListVerb is the verb name the fake gives the server-wide pane listing (list-panes -a),
// so a test scripts it apart from the session listings; unscripted, it answers empty, which reads as found nowhere.
const serverListVerb = "list-panes-all"

// markerListVerb is the verb name the fake gives the session's window listing in the strand marker format (list-windows),
// so that listing stays countable and scriptable apart from the plain window listing.
const markerListVerb = "list-windows-marker"

// callVerb names the verb a call is scripted and counted under.
func callVerb(args []string) string {
	if args[0] == "list-panes" && containsArg(args, "-s") {
		return sessionListVerb
	}
	if args[0] == "list-panes" && containsArg(args, "-a") {
		return serverListVerb
	}
	if args[0] == "list-windows" && args[len(args)-1] == strandsMarkerFormat {
		return markerListVerb
	}
	return args[0]
}

// fakeStrandWindow is the window id the fake's derived session listing places every pane in,
// and so the target the window seam resolves while the engine's state records a listed pane.
const fakeStrandWindow = "@0"

// liveBoxFormat is the display-message format of the live window-size query.
const liveBoxFormat = "#{window_width} #{window_height}"

// tmuxAnswer is the scripted result of one tmux call: its output and its error.
type tmuxAnswer struct {
	out string
	err error
}

// fakeTmux answers every tmux round trip from per-verb scripts and logs each call's argv.
// An unscripted verb answers empty with no error.
// The session-wide listing (list-panes -s) is its own verb, sessionListVerb.
// Unscripted, it answers the plain list-panes script.
// When the call asks for sessionPaneWindowFormat, the script renders each pane as a member of fakeStrandWindow.
// It is safe for one goroutine to script and read it while another drives the engine.
type fakeTmux struct {
	t *testing.T

	mu        sync.Mutex
	verbs     map[string]tmuxAnswer
	formats   map[string]tmuxAnswer
	funcs     map[string]func(args []string) (string, error)
	forbidden map[string]bool
	calls     [][]string
	captures  []bool
	stdins    [][]byte
	real      *TmuxCmd

	// windowPanes, when set, answers the session-wide window-pane listing.
	windowPanes *tmuxAnswer
}

// installFakeTmux installs a fresh fakeTmux on e's tmux seam.
func installFakeTmux(t *testing.T, e *Engine) *fakeTmux {
	t.Helper()
	return installFakeTmuxOn(t, &e.tmux)
}

// installFakeTmuxOn installs a fresh fakeTmux on a bare TmuxCmd.
func installFakeTmuxOn(t *testing.T, cmd *TmuxCmd) *fakeTmux {
	t.Helper()
	f := &fakeTmux{
		t:         t,
		verbs:     map[string]tmuxAnswer{},
		formats:   map[string]tmuxAnswer{},
		funcs:     map[string]func(args []string) (string, error){},
		forbidden: map[string]bool{},
	}
	cmd.execHook = f.exec
	return f
}

// forwardTo sends every call no script answers to a real TmuxCmd,
// so an integration test still hits its live server while the fake logs the calls on the way past.
func (f *fakeTmux) forwardTo(real TmuxCmd) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.real = &real
}

// answerFunc scripts verb's answer as a function of the call's argv.
// Use it when the answer depends on the target or on a side effect between calls.
// It takes precedence over every other answer for verb, and runs outside the fake's lock,
// so it may call the fake's own readers.
func (f *fakeTmux) answerFunc(verb string, fn func(args []string) (string, error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.funcs[verb] = fn
}

// answer scripts verb's answer from now on, replacing any earlier one.
func (f *fakeTmux) answer(verb, out string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.verbs[verb] = tmuxAnswer{out, err}
}

// answerFormat scripts a display-message answer keyed by its trailing format string.
// A matching format takes precedence over the plain display-message answer; other formats keep that answer.
func (f *fakeTmux) answerFormat(format, out string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.formats[format] = tmuxAnswer{out, err}
}

// answerWindowPanes scripts the session-wide window-pane listing from now on.
// It replaces the default listing, which is derived from the list-panes script.
func (f *fakeTmux) answerWindowPanes(out string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.windowPanes = &tmuxAnswer{out, err}
}

// mustNotCall fails the test, at the call, whenever one of verbs runs.
func (f *fakeTmux) mustNotCall(verbs ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, v := range verbs {
		f.forbidden[v] = true
	}
}

// Calls returns every call's argv, in order.
func (f *fakeTmux) Calls() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([][]string, len(f.calls))
	copy(out, f.calls)
	return out
}

// Sequence returns the verb of every call, in order, keeping only the listed verbs when any are given.
func (f *fakeTmux) Sequence(only ...string) []string {
	var out []string
	for _, c := range f.Calls() {
		if len(only) == 0 || containsArg(only, callVerb(c)) {
			out = append(out, callVerb(c))
		}
	}
	return out
}

// ArgvFor returns the argv of every call to verb, in order.
func (f *fakeTmux) ArgvFor(verb string) [][]string {
	var out [][]string
	for _, c := range f.Calls() {
		if callVerb(c) == verb {
			out = append(out, c)
		}
	}
	return out
}

// LastArgv returns the argv of the last call to verb, or nil when verb never ran.
func (f *fakeTmux) LastArgv(verb string) []string {
	calls := f.ArgvFor(verb)
	if len(calls) == 0 {
		return nil
	}
	return calls[len(calls)-1]
}

// CapturedFor reports, per call to verb in order, whether the call captured stdout or discarded it.
func (f *fakeTmux) CapturedFor(verb string) []bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []bool
	for i, c := range f.calls {
		if callVerb(c) == verb {
			out = append(out, f.captures[i])
		}
	}
	return out
}

// StdinFor returns, per call to verb in order, the standard input bytes the call carried as a string;
// empty for a call that carried none.
func (f *fakeTmux) StdinFor(verb string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for i, c := range f.calls {
		if callVerb(c) == verb {
			out = append(out, string(f.stdins[i]))
		}
	}
	return out
}

// SetHookCalls returns the argv of every set-hook call naming hook, in order.
func (f *fakeTmux) SetHookCalls(hook string) [][]string {
	var out [][]string
	for _, c := range f.ArgvFor("set-hook") {
		if containsArg(c, hook) {
			out = append(out, c)
		}
	}
	return out
}

// unseenClearPinCount returns how many unseen-clear hook pins one pinning of the geometry options issues:
// one wherever set-hook exists, none on Windows.
func unseenClearPinCount() int {
	if runtime.GOOS == "windows" {
		return 0
	}
	return 1
}

// assertUnseenClearHookPinned fails unless fake recorded exactly one unseen-clear hook pin, or none on Windows.
// Each pin must sit on e's session and carry the hook's own command.
func assertUnseenClearHookPinned(t *testing.T, e *Engine, fake *fakeTmux) {
	t.Helper()
	want := []string{"set-hook", "-t", exactSessionWindowTarget(e.SessionName()), unseenClearHookName, unseenClearHookCommand}
	calls := fake.SetHookCalls(unseenClearHookName)
	if len(calls) != unseenClearPinCount() {
		t.Fatalf("session-window-changed set-hook calls = %v, want %d", calls, unseenClearPinCount())
	}
	for _, call := range calls {
		if !slices.Equal(call, want) {
			t.Errorf("session-window-changed set-hook argv = %v, want %v", call, want)
		}
	}
}

// Count reports how many calls ran verb.
func (f *fakeTmux) Count(verb string) int {
	return len(f.ArgvFor(verb))
}

// exec logs one tmux call and returns its answer.
// args is the call's argv, stdin its standard input, and capture reports whether its output is wanted.
func (f *fakeTmux) exec(capture bool, stdin []byte, args ...string) (string, error) {
	verb := callVerb(args)
	f.mu.Lock()
	f.calls = append(f.calls, append([]string{}, args...))
	f.captures = append(f.captures, capture)
	f.stdins = append(f.stdins, stdin)
	forbidden := f.forbidden[verb]
	fn := f.funcs[verb]
	real := f.real
	ans, ok := f.verbs[verb]
	if verb == sessionListVerb && !ok && real == nil {
		ans, ok = f.verbs["list-panes"], true
		switch args[len(args)-1] {
		case sessionPaneWindowFormat:
			ans = tmuxAnswer{out: sessionListingOf(ans.out)}
		case windowPaneFormat:
			if f.windowPanes != nil {
				ans = *f.windowPanes
			} else {
				ans = tmuxAnswer{out: windowPaneListingOf(ans.out)}
			}
		}
	}
	if verb == "display-message" {
		if byFormat, found := f.formats[args[len(args)-1]]; found {
			ans, ok = byFormat, true
		}
	}
	f.mu.Unlock()

	if forbidden {
		f.t.Errorf("tmux %s was called with %v, want it never called", verb, args)
		return "", errors.New("tmux " + verb + " must not be called")
	}
	if fn != nil {
		return fn(append([]string{}, args...))
	}
	if !ok {
		if real != nil {
			if stdin != nil {
				return "", real.runStdin(stdin, args...)
			}
			if capture {
				return real.output(args...)
			}
			return "", real.run(args...)
		}
		return "", nil
	}
	return ans.out, ans.err
}

// sessionListingOf renders a per-window list-panes answer as the session-wide listing.
// It places every pane in the fake's strand window.
func sessionListingOf(windowListing string) string {
	out := ""
	for _, line := range strings.Split(windowListing, "\n") {
		if fields := strings.Fields(line); len(fields) > 0 {
			out += fields[0] + " " + fakeStrandWindow + "\n"
		}
	}
	return out
}

// windowPaneListingOf renders each pane of a per-window list-panes answer as one window-pane line.
// Each line sits in the fake's strand window, is not own, has no group, and keeps the dead flag, pid and title.
func windowPaneListingOf(windowListing string) string {
	out := ""
	for _, line := range strings.Split(windowListing, "\n") {
		fields := strings.SplitN(strings.TrimSpace(line), " ", 7)
		if len(fields) < 6 {
			continue
		}
		title := ""
		if len(fields) == 7 {
			title = " " + fields[6]
		}
		out += fakeStrandWindow + " 0 - " + fields[0] + " " + fields[1] + " " + fields[5] + title + "\n"
	}
	return out
}

// encodeLivePanes renders live in the wire format list-panes prints.
// A fake server's answer then parses the same way a real one does.
// A pane with either command set gets the tail field of title, current command and start command;
// a pane with neither writes the six leading fields alone, with no title.
func encodeLivePanes(live []LivePane) string {
	out := ""
	for _, p := range live {
		dead := "0"
		if p.Dead {
			dead = "1"
		}
		out += p.ID + " " + dead + " " + strconv.Itoa(p.Top) + " " + strconv.Itoa(p.Width) + " " + strconv.Itoa(p.Height) + " " + strconv.Itoa(p.PID)
		if p.CurrentCommand != "" || p.StartCommand != "" {
			out += " " + p.Title + paneTailSeparator + p.CurrentCommand + paneTailSeparator + p.StartCommand
		}
		out += "\n"
	}
	return out
}
