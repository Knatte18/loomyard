//go:build linux

// attach_integration_test.go drives ClientAttached and AttachArgv against a real tmux with real attached clients.
// It pins the client check, the window the attach selects and the warning for a client of another size.
// The clients are attached through the pty harness that attachgeometry_integration_test.go defines.

package reedengine

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// sessionClientNames returns the names of the clients attached to e's session, as tmux lists them.
func sessionClientNames(t *testing.T, e *Engine) []string {
	t.Helper()
	return strings.Fields(mustTmuxOutput(t, e, "list-clients", "-t", exactSessionTarget(e.SessionName()), "-F", "#{client_name}"))
}

// attachClientAt attaches one more client with a terminal of cols by rows to e's session.
// It returns the name tmux gives the client once it is listed.
// The client stays attached until the test ends.
func attachClientAt(t *testing.T, e *Engine, cols, rows int) string {
	t.Helper()
	before := sessionClientNames(t, e)
	startInPTY(t, []string{e.cfg.Tmux, "-L", e.Socket(), "attach-session", "-t", exactSessionTarget(e.SessionName())}, cols, rows)
	var name string
	waitUntil(t, 15*time.Second, "no new client ever attached to session "+e.SessionName(), func() bool {
		for _, client := range sessionClientNames(t, e) {
			if !slices.Contains(before, client) {
				name = client
				return true
			}
		}
		return false
	})
	return name
}

// TestClientAttached_RealTmux pins that ClientAttached reports a real attached client, none, and a session that is gone.
func TestClientAttached_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	tests := []struct {
		name    string
		prepare func(t *testing.T, e *Engine)
		want    bool
	}{
		{"OneClientAttached", func(t *testing.T, e *Engine) { attachOneClientPerSession(t, e, e.SessionName()) }, true},
		{"NoClients", func(t *testing.T, e *Engine) {}, false},
		{"MissingSession", func(t *testing.T, e *Engine) {
			mustTmuxOutput(t, e, "kill-session", "-t", exactSessionTarget(e.SessionName()))
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newSharedServerEngine(t)
			tt.prepare(t, e)

			got, err := e.ClientAttached()

			if err != nil {
				t.Fatalf("ClientAttached() error = %v; want nil", err)
			}
			if got != tt.want {
				t.Errorf("ClientAttached() = %v; want %v", got, tt.want)
			}
		})
	}
}

// TestAttachArgv_RealTmuxSelectsTheRelevantWindow pins the window selection AttachArgv appends to the bare argv:
// `; select-window -t <window>` for the newest live agent window, else the lowest-index overview, else nothing.
// Beside another attached client the selection is kept only while the follow state reads on.
// An unset state reads on.
// The steps run in order on one booted session, with agents added and then killed.
// The subtests therefore do not run in parallel.
func TestAttachArgv_RealTmuxSelectsTheRelevantWindow(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newIntegrationEngine(t, "off")
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	const cols, rows = 80, 24
	session := exactSessionWindowTarget(e.SessionName())
	selecting := func(window string) []string {
		return append(wantBareAttachArgv(e), ";", "select-window", "-t", window)
	}
	assertArgv := func(t *testing.T, cols, rows int, want []string) {
		t.Helper()
		if got := e.AttachArgv(cols, rows); !slices.Equal(got, want) {
			t.Errorf("AttachArgv(%d, %d) = %v, want %v", cols, rows, got, want)
		}
	}
	setFollow := func(value string) {
		t.Helper()
		if value == "" {
			mustTmuxOutput(t, e, "set-option", "-u", "-t", session, followSessionOption)
			return
		}
		mustTmuxOutput(t, e, "set-option", "-t", session, followSessionOption, value)
	}
	addStrand := func(name string, display render.Display) Strand {
		t.Helper()
		s, err := e.AddStrand(AddSpec{NameOverride: name, Cmd: "sleep 300", Display: display})
		if err != nil {
			t.Fatalf("AddStrand(%s): %v", name, err)
		}
		return s
	}
	// killAgent ends the strand's process; the booted session keeps the dead pane.
	killAgent := func(s Strand) {
		t.Helper()
		mustTmuxOutput(t, e, "respawn-pane", "-k", "-t", s.PaneID, "true")
		waitUntil(t, 15*time.Second, "the pane of "+s.Name+" never died", func() bool {
			return strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", s.PaneID, "#{pane_dead}")) == "1"
		})
	}
	lowestIndexWindow := func(windows ...string) string {
		t.Helper()
		best, bestIndex := "", -1
		for _, window := range windows {
			index, err := strconv.Atoi(strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", window, "#{window_index}")))
			if err != nil {
				t.Fatalf("window index of %s: %v", window, err)
			}
			if best == "" || index < bestIndex {
				best, bestIndex = window, index
			}
		}
		return best
	}

	t.Run("NeitherAgentNorOverviewAppendsNothing", func(t *testing.T) {
		assertArgv(t, cols, rows, wantBareAttachArgv(e))
	})

	status := addStrand("status", render.Display{Anchor: render.AnchorOverview, Order: 1})
	runs := addStrand("runs", render.Display{Anchor: render.AnchorOverview, Order: 0})
	alpha := addStrand("alpha", render.Display{Anchor: render.AnchorOwnWindow})
	beta := addStrand("beta", render.Display{Anchor: render.AnchorOwnWindow})
	alphaWindow := windowOfPane(t, e, alpha.PaneID)
	betaWindow := windowOfPane(t, e, beta.PaneID)

	t.Run("NewestLiveAgent", func(t *testing.T) {
		assertArgv(t, cols, rows, selecting(betaWindow))
	})

	t.Run("UnknownClientSizeStillSelectsTheRelevantWindow", func(t *testing.T) {
		assertArgv(t, 0, 0, selecting(betaWindow))
	})

	attachClientAt(t, e, 100, 30)

	t.Run("AnotherClientWithFollowOffAppendsNothing", func(t *testing.T) {
		setFollow("off")
		assertArgv(t, cols, rows, wantBareAttachArgv(e))
	})

	t.Run("AnotherClientWithFollowUnsetSelectsTheRelevantWindow", func(t *testing.T) {
		setFollow("")
		assertArgv(t, cols, rows, selecting(betaWindow))
	})

	t.Run("AnotherClientWithFollowOnSelectsTheRelevantWindow", func(t *testing.T) {
		setFollow("on")
		assertArgv(t, cols, rows, selecting(betaWindow))
	})

	t.Run("NewestAgentDeadFallsBackToTheOlderLiveAgent", func(t *testing.T) {
		killAgent(beta)
		assertArgv(t, cols, rows, selecting(alphaWindow))
	})

	t.Run("NoLiveAgentFallsBackToTheLowestIndexOverview", func(t *testing.T) {
		killAgent(alpha)
		overview := lowestIndexWindow(windowOfPane(t, e, status.PaneID), windowOfPane(t, e, runs.PaneID))
		assertArgv(t, cols, rows, selecting(overview))
	})
}

// TestAttachArgv_RealTmuxMultiClientWarning pins the warning raised for each attached client of another size:
// none for a client of the same size, one line for a client of another size, and one line per differing client of three.
// In every case the argv is the bare argv, because no window is relevant.
// The clients accumulate on one booted session and the logger is captured process-wide, so it does not call t.Parallel.
func TestAttachArgv_RealTmuxMultiClientWarning(t *testing.T) {
	tiergate.Require(t, 2)
	e := newIntegrationEngine(t, "off")
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	const (
		cols, rows = 80, 24
		warning    = "reed: another client is attached"
	)
	buf := logcapture.CaptureVerbose(t)
	warningLines := func() []string {
		var lines []string
		for _, line := range strings.Split(buf.String(), "\n") {
			if strings.Contains(line, warning) {
				lines = append(lines, line)
			}
		}
		return lines
	}
	namesClient := func(line, client string) bool {
		return regexp.MustCompile(regexp.QuoteMeta(client) + `\b`).MatchString(line)
	}
	attachAndWarn := func(clientCols, clientRows int) (client string, lines []string) {
		client = attachClientAt(t, e, clientCols, clientRows)
		buf.Reset()
		assertBareArgv(t, e, e.AttachArgv(cols, rows))
		return client, warningLines()
	}

	sameSize, lines := attachAndWarn(80, 24)
	if len(lines) != 0 {
		t.Fatalf("a client of the told size %s logged %q, want no multi-client warning", sameSize, lines)
	}

	different, lines := attachAndWarn(100, 40)
	if len(lines) != 1 {
		t.Fatalf("one differing client %s logged %q, want exactly 1 warning line", different, lines)
	}
	for _, want := range []string{"clientWidth=100", "clientHeight=40"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("warning line %q lacks %q", lines[0], want)
		}
	}
	if !namesClient(lines[0], different) {
		t.Errorf("warning line %q lacks the differing client %s", lines[0], different)
	}

	third, lines := attachAndWarn(90, 30)
	if len(lines) != 2 {
		t.Fatalf("two differing clients logged %q, want exactly 2 warning lines", lines)
	}
	for _, client := range []string{different, third} {
		if !slices.ContainsFunc(lines, func(line string) bool { return namesClient(line, client) }) {
			t.Errorf("warning lines %q lack the differing client %s", lines, client)
		}
	}
	if slices.ContainsFunc(lines, func(line string) bool { return namesClient(line, sameSize) }) {
		t.Errorf("warning lines %q name the matching client %s", lines, sameSize)
	}
}
