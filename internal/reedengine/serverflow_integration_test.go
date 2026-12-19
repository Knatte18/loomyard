// serverflow_integration_test.go drives reed's tmux server against real servers.
// It covers the boot and its configs, stop and down, the pane generation stamps, and the pane listings and reconcile.
// The decisions behind those outcomes are pinned offline by the server tests of this package.

package reedengine

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// TestServer_RealTmux drives the tmux server against real sessions, one subtest per scenario:
// the shell pins the test kit's config shares with reed, the boot guard and the reed.tmux_conf boot;
// stop server, down's force kill of hangup-immune pane children, and down ending the server only with no session left;
// the generation stamps of real sessions, the server-wide pane listing and a server that is not running;
// the list reconcile, the reconcile across sessions and a boot by a test binary.
func TestServer_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()

	runBound(t, onPOSIX, "KitConfigShellPins", kitConfigSharesShellPins)
	runBound(t, onLinux, "BootGuard", bootGuardSourcesOnlyOnACandidate)
	runBound(t, onLinux, "BootTmuxConf", bootSourcesTheTmuxConf)
	runBound(t, onPOSIX, "StopServer", stopServerReachesTheServerByTheHubPath)
	runBound(t, onPOSIX, "DownForceKill", downForceKillsHangupImmuneChildren)
	t.Run("DownEndsServer", downEndsTheServerOnlyWithNoSessionLeft)
	t.Run("GenerationStamps", adoptionReadsTheStampsOfRealSessions)
	t.Run("ServerPaneListing", serverListingReadsEachStrandsLiveness)
	t.Run("ServerPaneListingNoServer", serverListingReadsNoServerAsNoPane)
	t.Run("ListReconcile", listReconcileBreaksAStrandOutOfTheShellWindow)
	t.Run("ReconcileAcrossSessions", reconcileKeepsABindingFoundInAnotherSession)
	runBound(t, onPOSIX, "BootByTestBinary", bootByATestBinaryPinsNoLine)
}

// kitConfigSharesShellPins checks that the kit's shell option names match the names reed pins per session.
// It starts no server.
func kitConfigSharesShellPins(t *testing.T) {
	t.Parallel()
	const shell = "/bin/sh"
	kitOnly := map[string]bool{"exit-empty": true, "@lym_test_server": true}
	var kitShellOptions []string
	for _, line := range strings.Split(strings.TrimSpace(tmuxkit.ConfigText(shell)), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 4 || fields[0] != "set" || fields[1] != "-g" {
			t.Fatalf("kit config line %q, want `set -g <option> <value>`", line)
		}
		switch {
		case fields[3] == strconv.Quote(shell):
			kitShellOptions = append(kitShellOptions, fields[2])
		case !kitOnly[fields[2]]:
			t.Errorf("kit config sets %q, want only the shell options and %v", fields[2], kitOnly)
		}
	}

	var reedShellOptions []string
	for _, argv := range shellOptionArgvs("target", shell) {
		reedShellOptions = append(reedShellOptions, argv[3])
	}
	if strings.Join(kitShellOptions, ",") != strings.Join(reedShellOptions, ",") {
		t.Errorf("kit config pins %v to the shell, reed pins %v per session, want the same options", kitShellOptions, reedShellOptions)
	}
}

// writeTmuxConf writes an operator tmux config with the given lines into a temp directory and returns its path.
func writeTmuxConf(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "operator.conf")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("write operator tmux config: %v", err)
	}
	return path
}

// tmuxConfEngine builds the engine of worktree under hubDir with reed.tmux_conf set to confPath.
// It captures the engine's warnings.
func tmuxConfEngine(t *testing.T, hubDir, worktree, confPath string) (*Engine, *bytes.Buffer) {
	t.Helper()
	e := newHubEngine(t, hubDir, worktree, func(cfg *Config) { cfg.TmuxConf = confPath })
	shortenWaits(e)
	var warnings bytes.Buffer
	e.warnOut = &warnings
	return e, &warnings
}

// optionValue reads one option of e's server through show-options, with the scope flags given.
func optionValue(t *testing.T, e *Engine, args ...string) string {
	t.Helper()
	out, err := e.tmux.output(append([]string{"show-options"}, args...)...)
	if err != nil {
		t.Fatalf("show-options %v: %v", args, err)
	}
	return strings.TrimSpace(out)
}

// sessionOption reads one option of e's own session.
func sessionOption(t *testing.T, e *Engine, option string) string {
	t.Helper()
	return optionValue(t, e, "-qv", "-t", exactSessionWindowTarget(e.SessionName()), option)
}

// bootConcurrently runs Up on every engine at once, registers the shared key afterwards, and returns each Up's error.
func bootConcurrently(t *testing.T, engines ...*Engine) []error {
	t.Helper()
	errs := make([]error, len(engines))
	var wg sync.WaitGroup
	for i, e := range engines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = e.Up()
		}()
	}
	wg.Wait()
	tmuxkit.KillOnCleanup(t, engines[0].cfg.Tmux, engines[0].Socket())
	return errs
}

// bootGuardSourcesOnlyOnACandidate pins on one real server that only a candidate boot sources the operator file.
// A boot that joined the server it saw before its spawn sources nothing; a boot that did not see it sources the file.
func bootGuardSourcesOnlyOnACandidate(t *testing.T) {
	t.Parallel()
	conf := writeTmuxConf(t, "set -g @operator_marker yes")
	e := newOwnServerEngine(t)

	if err := e.guardBootSessionLocked(e.serverIdentityLocked(), conf); err != nil {
		t.Fatalf("guardBootSessionLocked() on the seen server = %v, want nil", err)
	}
	if got := optionValue(t, e, "-gqv", "@operator_marker"); got != "" {
		t.Errorf("@operator_marker = %q, want unset: a boot that joined the seen server sources nothing", got)
	}
	if got := optionValue(t, e, "-gqv", "destroy-unattached"); got != "off" {
		t.Errorf("global destroy-unattached = %q, want off: every guard pins it", got)
	}

	if err := e.guardBootSessionLocked("0 0", conf); err != nil {
		t.Fatalf("guardBootSessionLocked() on an unseen server = %v, want nil", err)
	}
	if got := optionValue(t, e, "-gqv", "@operator_marker"); got != "yes" {
		t.Errorf("@operator_marker = %q, want yes: a candidate boot sources the file", got)
	}
}

// bootSourcesTheTmuxConf boots reed with an operator file named by reed.tmux_conf.
// Every boot goes into a server reed starts itself.
// Each subtest builds its own hub, and so its own socket and server, which lets them run side by side.
// It runs on Linux only, since the status bar's session row is expanded for a client attached through the pty harness.
func bootSourcesTheTmuxConf(t *testing.T) {
	t.Parallel()

	t.Run("FileOptionsStandPinsAndGuardsWinAndTheFileIsSourcedOnceAcrossConcurrentBoots", func(t *testing.T) {
		t.Parallel()
		// The file-created session comes first, so it starts before the file sets a default command that ends at once.
		// The error line sits between valid lines: tmux runs the rest of the file and the boot only warns.
		conf := writeTmuxConf(t,
			"new-session -d -s operator",
			"set -g @before yes",
			"set -g prefix C-a",
			"set -g escape-time 7",
			"set -ag @operator_list x",
			"set -g mouse off",
			"set -g remain-on-exit off",
			"set -g default-command /bin/false",
			"set -g exit-unattached on",
			"set -g destroy-unattached on",
			"set -g no-such-option x",
			"set -g @after yes",
		)
		hubDir := t.TempDir()
		first, firstWarnings := tmuxConfEngine(t, hubDir, "first", conf)
		second, secondWarnings := tmuxConfEngine(t, hubDir, "second", conf)
		for i, err := range bootConcurrently(t, first, second) {
			if err != nil {
				t.Fatalf("concurrent Up() #%d: %v", i, err)
			}
		}

		for option, want := range map[string]string{
			"@before": "yes", "@after": "yes", "prefix": "C-a", "escape-time": "7", "@operator_list": "x",
			"mouse": first.cfg.Mouse, "remain-on-exit": "on", "destroy-unattached": "off",
		} {
			if got := optionValue(t, first, "-gqv", option); got != want {
				t.Errorf("global %s = %q, want %q", option, got, want)
			}
		}
		if got := optionValue(t, first, "-sqv", "exit-unattached"); got != "off" {
			t.Errorf("exit-unattached = %q, want off", got)
		}
		wantShell, err := ResolveShellPath(first.cfg.Shell)
		if err != nil {
			t.Fatalf("ResolveShellPath: %v", err)
		}
		for _, e := range []*Engine{first, second} {
			if got := sessionOption(t, e, "default-command"); got != wantShell {
				t.Errorf("session %s default-command = %q, want %q", e.SessionName(), got, wantShell)
			}
			if got := sessionOption(t, e, "destroy-unattached"); got != "off" {
				t.Errorf("session %s destroy-unattached = %q, want off", e.SessionName(), got)
			}
		}
		if got := firstWarnings.String() + secondWarnings.String(); !strings.Contains(got, conf) {
			t.Errorf("warnOut of both boots = %q, want the sourcing boot's warning to carry %q", got, conf)
		}

		listed, err := ListSessions(first.cfg.Tmux, first.Socket())
		if err != nil {
			t.Fatalf("ListSessions: %v", err)
		}
		want := []string{first.SessionName(), second.SessionName()}
		slices.Sort(listed)
		slices.Sort(want)
		if !slices.Equal(listed, want) {
			t.Errorf("ListSessions = %v, want only reed's sessions %v: the file-created session is hidden", listed, want)
		}
		// The session loop needs a client to expand against: tmux's server exits on `#{S:}` without one.
		startInPTY(t, append([]string{first.cfg.Tmux}, first.AttachArgv(120, 30)...), 120, 30)
		waitForClientAttached(t, first, 15*time.Second)
		client := strings.TrimSpace(mustTmuxOutput(t, first, "list-clients", "-F", "#{client_name}"))
		bar := mustTmuxOutput(t, first, "display-message", "-c", client, "-p", "#{T:status-format[1]}")
		if !strings.Contains(bar, first.SessionName()) || strings.Contains(bar, "operator") {
			t.Errorf("status-format[1] = %q, want a button for %q and none for the file-created session", bar, first.SessionName())
		}

		for _, e := range []*Engine{first, second} {
			if _, err := e.Down(); err != nil {
				t.Fatalf("Down() of %s: %v", e.SessionName(), err)
			}
		}
		if _, err := ListSessions(first.cfg.Tmux, first.Socket()); !IsNoServer(err) {
			t.Errorf("ListSessions after both Down calls error = %v, want no server: the file's session keeps none alive", err)
		}
	})

	t.Run("FileEndingTheSessionFailsTheBootAndLeavesNoServer", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			lines func(session string) []string
		}{
			{"UntargetedDestroyUnattached", func(string) []string { return []string{"set destroy-unattached on"} }},
			{"KillSessionBesideAFileCreatedSession", func(session string) []string {
				return []string{"new-session -d -s operator", "kill-session -t " + exactSessionTarget(session)}
			}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				conf := writeTmuxConf(t)
				e, _ := tmuxConfEngine(t, t.TempDir(), "worktree", conf)
				if err := os.WriteFile(conf, []byte(strings.Join(tt.lines(e.SessionName()), "\n")+"\n"), 0o644); err != nil {
					t.Fatalf("write operator tmux config: %v", err)
				}
				_, err := e.Up()
				_, listErr := ListSessions(e.cfg.Tmux, e.Socket())
				// Registered only after the check: the kit pre-starts a server of its own on registration.
				tmuxkit.KillOnCleanup(t, e.cfg.Tmux, e.Socket())
				if err == nil {
					t.Fatal("Up() = nil, want an error: the file ends the session")
				}
				for _, want := range []string{"tmux_conf", tmuxConfEnv, conf} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("Up() error = %q, want it to name %q", err, want)
					}
				}
				if !IsNoServer(listErr) {
					t.Errorf("ListSessions after the refused boot error = %v, want no server running", listErr)
				}
			})
		}
	})

	t.Run("ParseErrorBootsAppliesNothingAndWarns", func(t *testing.T) {
		t.Parallel()
		conf := writeTmuxConf(t, "set -g @before yes", "this-is-not-a-command", "set -g @after yes")
		e, warnings := tmuxConfEngine(t, t.TempDir(), "worktree", conf)
		if err := bootOwnServer(t, e); err != nil {
			t.Fatalf("Up(): %v", err)
		}
		for _, option := range []string{"@before", "@after"} {
			if got := optionValue(t, e, "-gqv", option); got != "" {
				t.Errorf("%s = %q, want unset: a parse error applies nothing", option, got)
			}
		}
		if !strings.Contains(warnings.String(), conf) {
			t.Errorf("warnOut = %q, want it to carry %q", warnings.String(), conf)
		}
	})
}

// stopServerReachesTheServerByTheHubPath stops a live server through StopServer, then asks again with none live.
func stopServerReachesTheServerByTheHubPath(t *testing.T) {
	t.Parallel()
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Skipf("tmux not found: %v", err)
	}

	// The hub's directory never exists: the server is reached by the hub's path alone.
	hub := filepath.Join(t.TempDir(), "gone-hub")
	key := ServerName(hub)
	tmuxkit.KillOnCleanup(t, tmux, key)

	stopped, err := StopServer(tmux, hub)
	if err != nil || !stopped {
		t.Fatalf("StopServer() = %v, %v; want true, nil for a live server", stopped, err)
	}
	if _, err := os.Lstat(filepath.Join(socketDirFromEnv(), key)); !os.IsNotExist(err) {
		t.Errorf("socket file of %s after the stop: err = %v; want it removed", key, err)
	}

	stopped, err = StopServer(tmux, hub)
	if err != nil || stopped {
		t.Errorf("second StopServer() = %v, %v; want false, nil with no live server", stopped, err)
	}
}

// forceKillReapTimeout is the reap timeout the force-kill scenario gives Down in place of the production one.
// The payload forks its late child as the hangup lands, well inside this window.
const forceKillReapTimeout = 1500 * time.Millisecond

// downForceKillsHangupImmuneChildren pins that Down force-kills a pane child that survives the hangup.
// The payload runs a descendant that catches SIGHUP, so only Down's force-kill can reap it;
// Down must block until it is gone.
// On the hangup that descendant forks a late child that ignores SIGHUP.
// A pane shell does the same when down lands just after a strand's command was typed.
// The late child starts after Down's snapshot of the pane subtrees.
// Only the reap of the pane session's remaining members reaches it.
func downForceKillsHangupImmuneChildren(t *testing.T) {
	t.Parallel()
	e := newColdScratchEngine(t)
	shortenWaits(e)
	e.reapTimeout = forceKillReapTimeout

	dir := t.TempDir()
	readyFile := filepath.Join(dir, "ready")
	lateFile := filepath.Join(dir, "late.pid")
	script := filepath.Join(dir, "immune.sh")
	// The handler ignores SIGHUP from then on, so the late child it forks inherits the ignore.
	// The first sleep keeps wait blocked until the hangup; the late child keeps it blocked after.
	// The immune shell records its own pid, so the test names it without asking the code under test.
	body := fmt.Sprintf("trap 'trap \"\" HUP; sleep 300 & echo $! > %s' HUP\necho $$ > %s\nsleep 300 &\nwhile :; do wait; done\n", lateFile, readyFile)
	if err := os.WriteFile(script, []byte(body), 0o644); err != nil {
		t.Fatalf("write the payload script: %v", err)
	}
	// exec on the outer sleep keeps the immune shell's parent pid stable,
	// so the immune shell stays inside the pane's descendant closure Down snapshots.
	if _, err := e.AddStrand(AddSpec{
		NameOverride: "immune",
		Cmd:          fmt.Sprintf("bash -c 'bash %s & exec sleep 300'", script),
		Display:      render.Display{Anchor: render.AnchorOwnWindow},
	}); err != nil {
		t.Fatalf("AddStrand(immune) = %v, want nil", err)
	}
	// Without this wait, Down can land before the pane shell runs the payload at all,
	// and the test passes with nothing immune to reap.
	// The redirect creates the file before the pid is written, so wait for a whole pid rather than for the file.
	var immunePID int
	waitUntil(t, 10*time.Second, "the payload records its pid", func() bool {
		raw, err := os.ReadFile(readyFile)
		if err != nil {
			return false
		}
		immunePID, err = strconv.Atoi(strings.TrimSpace(string(raw)))
		return err == nil && immunePID > 0
	})

	pids := e.paneProcessTreePIDsLocked()
	if len(pids) == 0 {
		t.Fatalf("the session reported no pane process subtree")
	}
	if !proc.IsAlive(immunePID) {
		t.Fatalf("hangup-immune shell pid %d not running before Down", immunePID)
	}
	if _, err := os.Stat(lateFile); err == nil {
		t.Fatalf("late child already forked before Down; want it forked on the hangup, after Down's snapshot")
	}

	if _, err := e.Down(); err != nil {
		t.Fatalf("Down() = %v, want nil", err)
	}
	if proc.IsAlive(immunePID) {
		t.Errorf("hangup-immune shell pid %d still running after Down returned; want it force-killed", immunePID)
	}
	for _, pid := range pids {
		if proc.IsAlive(pid) {
			t.Errorf("pane subtree pid %d still running after Down returned; want it force-killed", pid)
		}
	}
	raw, err := os.ReadFile(lateFile)
	if err != nil {
		t.Fatalf("read the late child's pid: %v; want the immune shell to have forked it on the hangup", err)
	}
	latePID, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatalf("parse the late child's pid %q: %v", raw, err)
	}
	if proc.IsAlive(latePID) {
		t.Errorf("late pane session member pid %d still running after Down returned; want it reaped beyond the snapshot", latePID)
	}
}

// downEndsTheServerOnlyWithNoSessionLeft pins against a real server what Down ends.
// With a sibling session alive it kills only its own session, leaves the server and writes no stop.
// Once no session remains it ends the server and writes the discover stop.
// Down kills servers, so the scenario owns its server.
func downEndsTheServerOnlyWithNoSessionLeft(t *testing.T) {
	t.Parallel()
	e := newOwnServerEngine(t)
	shortenWaits(e)
	startSessionNamed(t, e, "sibling")
	signalPath := filepath.Join(t.TempDir(), DiscoverSignalFileName)
	e.geom.DiscoverSignalPath = signalPath

	result, err := e.Down()

	if err != nil || result.EndedServer {
		t.Fatalf("Down() with a sibling = (%+v, %v), want the server kept", result, err)
	}
	if err := e.tmux.run("has-session", "-t", exactSessionTarget(e.SessionName())); err == nil {
		t.Errorf("session %s is still live after Down, want it killed", e.SessionName())
	}
	if err := e.tmux.run("has-session", "-t", exactSessionTarget("sibling")); err != nil {
		t.Errorf("sibling session after Down: %v; want it left alone", err)
	}
	if _, err := os.Stat(signalPath); !os.IsNotExist(err) {
		t.Errorf("stat %s error = %v; want no discover stop while the server lives on", signalPath, err)
	}

	if err := e.tmux.run("kill-session", "-t", exactSessionTarget("sibling")); err != nil {
		t.Fatalf("kill-session sibling: %v", err)
	}
	result, err = e.Down()

	if err != nil || !result.EndedServer {
		t.Fatalf("Down() with no session left = (%+v, %v), want the server ended", result, err)
	}
	if _, err := ListSessions(e.cfg.Tmux, e.Socket()); !IsNoServer(err) {
		t.Errorf("ListSessions after the last Down error = %v, want no server running", err)
	}
	if content, err := os.ReadFile(signalPath); err != nil || string(content) != DiscoverStopMarker {
		t.Errorf("read %s = %q, %v; want exactly %q", signalPath, content, err, DiscoverStopMarker)
	}
}

// adoptionReadsTheStampsOfRealSessions guards adoption of a recorded pane generation.
// It uses the stamps of real sessions to keep wrong bindings out.
// A binding from a previous session incarnation would report live:true and block resume.
// A renamed worktree or a hand-copied .lym would double-launch every strand or target another worktree's live panes.
// The steps run in order on one session beside a second one, and the last ends the engine's own session,
// so the subtests do not run in parallel.
func adoptionReadsTheStampsOfRealSessions(t *testing.T) {
	t.Parallel()
	e := newSharedServerEngine(t)
	live := readSessionGeneration(t, e, e.SessionName())
	otherName, _ := openSecondSession(t, e)
	other := readSessionGeneration(t, e, otherName)
	staleStamp := func(g PaneGeneration) PaneGeneration {
		g.Created = "1787000000"
		return g
	}
	gone := staleStamp(live)
	gone.SessionName += "-orig"

	tests := []struct {
		name     string
		recorded PaneGeneration
		// killOwnSession ends the engine's own session, so the probe has nothing to read.
		killOwnSession bool
		wantErr        bool
		wantCleared    bool
		// wantStampKept says the state still carries its recorded stamp; otherwise it carries the engine's live one.
		wantStampKept bool
	}{
		{name: "AnUnstampedStateAdoptsTheLiveGenerationWithoutClearing"},
		{name: "AMatchingStampKeepsTheBindings", recorded: live},
		{name: "AStampFromAnEarlierIncarnationOfTheSameSessionClearsTheBindings", recorded: staleStamp(live), wantCleared: true},
		{name: "AStampNamingASessionThatNoLongerExistsClearsTheBindings", recorded: gone, wantCleared: true},
		{name: "AStampNamingADifferentSessionThatIsStillLiveRefusesTheOperation", recorded: other, wantErr: true},
		{name: "ANamesakeSessionOfAnotherIncarnationIsNotMistakenForTheOrphan", recorded: staleStamp(other), wantCleared: true},
		{name: "AProbeFailureLeavesTheBindingsAsLoaded", recorded: staleStamp(live), killOwnSession: true, wantStampKept: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.killOwnSession {
				mustTmuxOutput(t, e, "kill-session", "-t", exactSessionTarget(e.SessionName()))
			}
			st := &ReedState{
				SelvagePaneID:  "%1",
				Strands:        []Strand{{GUID: "a", PaneID: "%2"}},
				PaneGeneration: tt.recorded,
			}

			err := e.adoptPaneGenerationLocked(st)

			if tt.wantErr {
				if err == nil {
					t.Fatal("adoptPaneGenerationLocked() = nil; want an error naming the still-live recorded session")
				}
				for _, want := range []string{"STILL RUNNING", "kill-session"} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("adoptPaneGenerationLocked() error = %v; want it to contain %q", err, want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("adoptPaneGenerationLocked() = %v; want nil", err)
			}
			wantSelvage, wantStrandPane := "%1", "%2"
			if tt.wantCleared {
				wantSelvage, wantStrandPane = "", ""
			}
			if st.SelvagePaneID != wantSelvage || findStrandPaneID(st.Strands, "a") != wantStrandPane {
				t.Errorf("bindings = (SelvagePaneID=%q, strand a=%q); want (%q, %q)",
					st.SelvagePaneID, findStrandPaneID(st.Strands, "a"), wantSelvage, wantStrandPane)
			}
			wantStamp := live
			if tt.wantStampKept {
				wantStamp = tt.recorded
			}
			if st.PaneGeneration != wantStamp {
				t.Errorf("PaneGeneration = %+v; want %+v", st.PaneGeneration, wantStamp)
			}
		})
	}
}

// openDeadPaneWindow opens a window whose only pane has exited and stays listed as dead.
func openDeadPaneWindow(t *testing.T, e *Engine) (windowID, paneID string) {
	t.Helper()
	windowID, paneID = openPaneWindow(t, e, foregroundPaneCommand)
	setWindowOption(t, e, windowID, "remain-on-exit", "on")
	process, err := os.FindProcess(panePID(t, e, paneID))
	if err != nil {
		t.Fatalf("find the pane process: %v", err)
	}
	if err := process.Kill(); err != nil {
		t.Fatalf("kill the pane process: %v", err)
	}
	waitUntil(t, 10*time.Second, "pane "+paneID+" never read dead", func() bool {
		return paneField(t, e, paneID, "#{pane_dead}") == "1"
	})
	return windowID, paneID
}

// serverListingReadsEachStrandsLiveness pins each strand's liveness and the incarnation stamp of one server-wide listing.
func serverListingReadsEachStrandsLiveness(t *testing.T) {
	t.Parallel()
	e := newSharedServerEngine(t)
	fake := recordTmuxCalls(t, e)
	// tmux reports a pane's age in real time; the stub puts every pane past the launch grace.
	e.paneAge = func(int) (time.Duration, bool) { return 31 * time.Second, true }

	selvage := firstPaneOf(t, e)
	shellWindowPane := splitPane(t, e, selvage, foregroundPaneCommand)
	_, otherWindowPane := openPaneWindow(t, e, foregroundPaneCommand)
	ownWindowID, ownPane := openPaneWindow(t, e, foregroundPaneCommand)
	deadWindowID, deadPane := openDeadPaneWindow(t, e)
	shellOnlyWindowID, shellOnlyPane := openPaneWindow(t, e, "")
	titleWindowID, titledPane := openPaneWindow(t, e, "")
	emptyTitleWindowID, untitledPane := openPaneWindow(t, e, "")
	for _, window := range []string{ownWindowID, deadWindowID, shellOnlyWindowID, titleWindowID, emptyTitleWindowID} {
		setWindowOption(t, e, window, ownWindowOption, "1")
	}
	mustTmuxOutput(t, e, "select-pane", "-t", titledPane, "-T", "ly pair impl")
	mustTmuxOutput(t, e, "select-pane", "-t", untitledPane, "-T", "")
	for _, pane := range []string{shellOnlyPane, titledPane, untitledPane} {
		waitForPaneCommand(t, e, pane, filepath.Base(e.cfg.Shell))
	}
	_, otherSessionPane := openSecondSession(t, e)
	st := &ReedState{
		SelvagePaneID: selvage,
		Strands: []Strand{
			{GUID: "shell-window", PaneID: shellWindowPane},
			{GUID: "other-window", PaneID: otherWindowPane},
			{GUID: "own", PaneID: ownPane, Display: ownWindow},
			{GUID: "dead", PaneID: deadPane, Display: ownWindow},
			{GUID: "shell-only", PaneID: shellOnlyPane, Display: ownWindow},
			{GUID: "other-session", PaneID: otherSessionPane, Display: ownWindow},
			{GUID: "unbound", Display: ownWindow},
			{GUID: "title-with-spaces", PaneID: titledPane, Display: ownWindow},
			{GUID: "empty-title", PaneID: untitledPane, Display: ownWindow},
		},
	}

	listing, err := e.ListServerPanes()
	if err != nil {
		t.Fatalf("ListServerPanes() = %v", err)
	}

	want := []StrandLiveness{
		{GUID: "shell-window", Live: true, PanePID: panePID(t, e, shellWindowPane)},
		{GUID: "other-window"},
		{GUID: "own", Live: true, PanePID: panePID(t, e, ownPane)},
		{GUID: "dead"},
		{GUID: "shell-only", PanePID: panePID(t, e, shellOnlyPane)},
		{GUID: "other-session"},
		{GUID: "unbound"},
		{GUID: "title-with-spaces", PanePID: panePID(t, e, titledPane)},
		{GUID: "empty-title", PanePID: panePID(t, e, untitledPane)},
	}
	if diff := cmp.Diff(want, listing.SessionStrands(e.SessionName(), st)); diff != "" {
		t.Errorf("SessionStrands(%s) mismatch (-want +got):\n%s", e.SessionName(), diff)
	}
	wantAbsent := []StrandLiveness{{GUID: "shell-window"}, {GUID: "own"}}
	absentState := &ReedState{Strands: []Strand{{GUID: "shell-window", PaneID: shellWindowPane}, {GUID: "own", PaneID: ownPane, Display: ownWindow}}}
	if diff := cmp.Diff(wantAbsent, listing.SessionStrands(e.SessionName()+"-absent", absentState)); diff != "" {
		t.Errorf("SessionStrands(absent) mismatch (-want +got):\n%s", diff)
	}
	if got := listing.SessionStrands(e.SessionName(), nil); got != nil {
		t.Errorf("SessionStrands(nil state) = %+v; want nil", got)
	}
	// The stamp a probe reads from the session names the listing's incarnation, and any other stamp clears every binding.
	st.PaneGeneration = readSessionGeneration(t, e, e.SessionName())
	if diff := cmp.Diff(want, listing.SessionStrands(e.SessionName(), st)); diff != "" {
		t.Errorf("SessionStrands(stamped state) mismatch (-want +got):\n%s", diff)
	}
	st.PaneGeneration.Created += "9"
	cleared := make([]StrandLiveness, len(st.Strands))
	for i, s := range st.Strands {
		cleared[i] = StrandLiveness{GUID: s.GUID}
	}
	if diff := cmp.Diff(cleared, listing.SessionStrands(e.SessionName(), st)); diff != "" {
		t.Errorf("SessionStrands(state of another incarnation) mismatch (-want +got):\n%s", diff)
	}
	if got := fake.Count(serverListVerb); got != 1 {
		t.Errorf("server-wide pane listings = %d; want 1", got)
	}

	// With no shell pane recorded the listing's own flags name the strands' window:
	// the current window first, then the window carrying the strands marker.
	unrecorded := &ReedState{Strands: []Strand{{GUID: "shell-window", PaneID: shellWindowPane}, {GUID: "other-window", PaneID: otherWindowPane}}}
	assertJudged := func(what string, want []StrandLiveness) {
		t.Helper()
		listing, err := e.ListServerPanes()
		if err != nil {
			t.Fatalf("ListServerPanes() = %v", err)
		}
		if diff := cmp.Diff(want, listing.SessionStrands(e.SessionName(), unrecorded)); diff != "" {
			t.Errorf("SessionStrands(%s) mismatch (-want +got):\n%s", what, diff)
		}
	}
	assertJudged("current window", []StrandLiveness{
		{GUID: "shell-window", Live: true, PanePID: panePID(t, e, shellWindowPane)},
		{GUID: "other-window"},
	})
	setWindowOption(t, e, windowOfPane(t, e, otherWindowPane), "@lym_strands", "1")
	assertJudged("marked window", []StrandLiveness{
		{GUID: "shell-window"},
		{GUID: "other-window", Live: true, PanePID: panePID(t, e, otherWindowPane)},
	})
}

// serverListingReadsNoServerAsNoPane pins that a server that is not running lists no pane.
// The cases are a server killed after it started and a socket nothing ever started on.
func serverListingReadsNoServerAsNoPane(t *testing.T) {
	t.Parallel()
	base := newSharedServerEngine(t)
	killedKey := tmuxkit.Socket(t, base.cfg.Tmux)
	if err := engineOnSocket(base, killedKey).tmux.run("kill-server"); err != nil {
		t.Fatalf("kill-server: %v", err)
	}
	// kill-server returns before the server exits, and a listing that reaches the dying server fails otherwise.
	waitUntil(t, 10*time.Second, "the killed server never read as no server", func() bool {
		_, err := ListSessions(base.cfg.Tmux, killedKey)
		return err != nil && IsNoServer(err)
	})

	for _, key := range []string{killedKey, base.geom.SocketKey + "-absent"} {
		listing, err := engineOnSocket(base, key).ListServerPanes()
		if err != nil {
			t.Fatalf("ListServerPanes() on socket %s = %v; want nil", key, err)
		}
		st := &ReedState{Strands: []Strand{{GUID: "g", PaneID: "%2"}}}
		if diff := cmp.Diff([]StrandLiveness{{GUID: "g"}}, listing.SessionStrands("worktree", st)); diff != "" {
			t.Errorf("SessionStrands() on socket %s mismatch (-want +got):\n%s", key, diff)
		}
	}
}

// listReconcileBreaksAStrandOutOfTheShellWindow drives the shared reconcile listing.
// It runs against a real session: with no shell pane recorded and no window marked nothing moves.
// With the shell pane recorded, the strand pane left in the shell window moves out into a window of its own,
// and the listings returned are the ones tmux gives after the move.
// A listing that fails because the session ended is returned as an error, and nothing further is asked of tmux.
func listReconcileBreaksAStrandOutOfTheShellWindow(t *testing.T) {
	t.Parallel()
	e := newSharedServerEngine(t)
	first := strings.Fields(mustTmuxOutput(t, e, "display-message", "-p", "-t", exactSessionWindowTarget(e.SessionName()), "#{pane_id} #{window_id}"))
	selvage, shellWindow := first[0], first[1]
	strandPane := strings.TrimSpace(mustTmuxOutput(t, e, "split-window", "-d", "-P", "-F", "#{pane_id}", "-t", shellWindow))
	// The anchor and group an older binary left; a moved strand reads own-window with no group afterwards.
	st := &ReedState{
		SelvagePaneID: selvage,
		Strands:       []Strand{{GUID: "s1", Name: "s1", PaneID: strandPane, Display: render.Display{Anchor: render.Anchor("legacy"), Window: "g"}}},
	}
	real := e.tmux
	calls := recordTmuxCalls(t, e)

	// A viewer's window that nothing names as the shell window never has its panes broken out.
	unnamed := &ReedState{Strands: []Strand{{GUID: "s0", PaneID: selvage}, {GUID: "s1", PaneID: strandPane}}}
	if _, _, err := e.listReconcilePanesLocked(unnamed); err != nil {
		t.Fatalf("listReconcilePanesLocked(no shell window) error = %v", err)
	}
	if breaks := calls.ArgvFor("break-pane"); len(breaks) != 0 {
		t.Fatalf("break-pane calls with no shell window = %v, want none", breaks)
	}

	live, windows, err := e.listReconcilePanesLocked(st)
	if err != nil {
		t.Fatalf("listReconcilePanesLocked() error = %v", err)
	}

	breaks := calls.ArgvFor("break-pane")
	if len(breaks) != 1 {
		t.Fatalf("break-pane calls = %v, want one", breaks)
	}
	if source := breaks[0][slices.Index(breaks[0], "-s")+1]; source != strandPane {
		t.Errorf("break-pane source = %q, want the strand pane %q", source, strandPane)
	}
	if target := breaks[0][slices.Index(breaks[0], "-t")+1]; target != shellWindow {
		t.Errorf("break-pane target = %q, want the shell window %q", target, shellWindow)
	}
	if display := st.Strands[0].Display; display.Anchor != render.AnchorOwnWindow || display.Window != "" {
		t.Errorf("strand display = %+v, want own-window with no group", display)
	}
	window := windowOfPane(t, e, strandPane)
	if window == shellWindow {
		t.Errorf("moved pane %s is still in the shell window %s", strandPane, shellWindow)
	}
	if own := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", window, "#{@lym_own}")); own != "1" {
		t.Errorf("moved pane %s window %s @lym_own = %q, want 1", strandPane, window, own)
	}

	var gotLive []string
	for _, p := range live {
		gotLive = append(gotLive, p.ID)
	}
	if want := []string{selvage}; !slices.Equal(gotLive, want) {
		t.Errorf("returned panes = %v, want %v", gotLive, want)
	}
	var gotWindowPanes []string
	for _, w := range windows {
		gotWindowPanes = append(gotWindowPanes, w.PaneID)
	}
	sessionPanes := sessionPaneIDs(t, e)
	slices.Sort(gotWindowPanes)
	slices.Sort(sessionPanes)
	if !slices.Equal(gotWindowPanes, sessionPanes) {
		t.Errorf("returned window panes = %v, want every pane tmux lists for the session %v", gotWindowPanes, sessionPanes)
	}

	// The session ends right after tmux answers the first session-wide listing, which the recorded shell pane asks for.
	// The first call below therefore fails at the shell window's pane listing, and the second at the session-wide one.
	var endSession sync.Once
	calls.answerFunc(sessionListVerb, func(args []string) (string, error) {
		out, err := real.output(args...)
		endSession.Do(func() {
			if killErr := real.run("kill-session", "-t", exactSessionTarget(e.SessionName())); killErr != nil {
				t.Errorf("kill-session error = %v", killErr)
			}
		})
		return out, err
	})
	for _, want := range [][]string{{sessionListVerb, "list-panes"}, {sessionListVerb}} {
		callsBefore := len(calls.Sequence())
		if _, _, err := e.listReconcilePanesLocked(st); err == nil {
			t.Errorf("listReconcilePanesLocked(session ending) = nil error, want the failed listing returned after %v", want)
		}
		if got := calls.Sequence()[callsBefore:]; !slices.Equal(got, want) {
			t.Errorf("tmux calls with the session ending = %v, want %v", got, want)
		}
	}
}

// reconcileKeepsABindingFoundInAnotherSession pins that reconcile keeps a strand's binding.
// When the server-wide listing finds an own-window strand's pane in another session, reconcile kills nothing.
// It clears the binding when that lookup fails.
func reconcileKeepsABindingFoundInAnotherSession(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		// arrange returns the engine to reconcile on and the pane id the strand binds.
		arrange  func(t *testing.T) (*Engine, string)
		wantKept bool
	}{
		{
			name: "FoundInAnotherSession",
			arrange: func(t *testing.T) (*Engine, string) {
				e := newSharedServerEngine(t)
				_, otherPane := openSecondSession(t, e)
				return e, otherPane
			},
			wantKept: true,
		},
		{
			name: "LookupFails",
			arrange: func(t *testing.T) (*Engine, string) {
				base := newSharedServerEngine(t)
				return engineOnSocket(base, base.geom.SocketKey+"-absent"), "%5"
			},
			wantKept: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e, paneID := tt.arrange(t)
			fake := recordTmuxCalls(t, e)
			wantPaneID := ""
			if tt.wantKept {
				wantPaneID = paneID
			}

			st := &ReedState{Strands: []Strand{ownWindowTestStrand("o", paneID)}}
			killed, err := e.reconcileLocked(st, nil, nil)
			if err != nil {
				t.Fatalf("reconcileLocked: %v", err)
			}
			if len(killed) != 0 {
				t.Errorf("killed = %v, want none", killed)
			}
			if got := findStrandPaneID(st.Strands, "o"); got != wantPaneID {
				t.Errorf("strand PaneID = %q, want %q", got, wantPaneID)
			}
			if got := fake.Count(serverListVerb); got != 1 {
				t.Errorf("server-wide lookups = %d, want 1", got)
			}
			if got := fake.Count("kill-pane"); got != 0 {
				t.Errorf("kill-pane calls = %d, want none", got)
			}
		})
	}
}

// bootByATestBinaryPinsNoLine pins that a server booted by this test binary holds no lym line.
// The engine resolves its executable to this binary.
// A pinned follow or toggle line would run `<this binary> slack toggle`, and with it the whole suite, at a click.
func bootByATestBinaryPinsNoLine(t *testing.T) {
	t.Parallel()
	e := newIntegrationEngine(t, "off")
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up(): %v", err)
	}

	for _, option := range []string{slackToggleCommandOption, followCommandOption} {
		got, err := e.tmux.output("show-options", "-gqv", option)
		if err != nil {
			t.Fatalf("show-options -gqv %s: %v", option, err)
		}
		if got = strings.TrimSpace(got); got != "" {
			t.Errorf("show-options -gqv %s after a boot by the test binary = %q; want it unset", option, got)
		}
	}
}

// bootReadsNoOperatorConfig boots reed under a HOME that holds its own `.tmux.conf`.
// That file sets a marker option and creates a session.
// The key is registered with the kit only after the boot, so reed starts the server itself;
// a probe or spawn that read the config would leave the marker set or the config's session alive.
// It reads no operator config, pins the resolved shell on the session,
// and a pane split into the session starts that shell, which a login-shell pane would not report.
// It sets HOME, which is process-global state the tmux server inherits and no injection replaces.
func bootReadsNoOperatorConfig(t *testing.T) {
	home := t.TempDir()
	operatorConfig := "set -g @operator_marker yes\nnew-session -d -s operator\n"
	if err := os.WriteFile(filepath.Join(home, ".tmux.conf"), []byte(operatorConfig), 0o644); err != nil {
		t.Fatalf("write operator tmux config: %v", err)
	}
	t.Setenv("HOME", home)

	e := newHubEngine(t, t.TempDir(), "worktree", nil)
	cfg := e.cfg

	if err := bootOwnServer(t, e); err != nil {
		t.Fatalf("Up(): %v", err)
	}

	marker, err := e.tmux.output("show-options", "-gqv", "@operator_marker")
	if err != nil {
		t.Fatalf("show-options -gqv @operator_marker: %v", err)
	}
	if got := strings.TrimSpace(marker); got != "" {
		t.Errorf("@operator_marker = %q, want it unset: the server read the operator's ~/.tmux.conf", got)
	}

	wantShell, err := ResolveShellPath(cfg.Shell)
	if err != nil {
		t.Fatalf("ResolveShellPath: %v", err)
	}
	target := exactSessionWindowTarget(e.SessionName())
	for _, option := range []string{"default-shell", "default-command"} {
		out, err := e.tmux.output("show-options", "-qv", "-t", target, option)
		if err != nil {
			t.Fatalf("show-options -qv %s: %v", option, err)
		}
		if got := strings.TrimSpace(out); got != wantShell {
			t.Errorf("session %s = %q, want the resolved shell %q", option, got, wantShell)
		}
	}

	out, err := e.tmux.output("split-window", "-d", "-P", "-F", "#{pane_start_command}", "-t", target)
	if err != nil {
		t.Fatalf("split-window: %v", err)
	}
	if got := strings.Trim(strings.TrimSpace(out), `"`); got != wantShell {
		t.Errorf("pane_start_command = %q, want the resolved shell %q: the pane started a login shell", got, wantShell)
	}
}

// capabilityProbeLeavesNoSocket probes a hub with no server running.
// The transient server `list-commands` starts must never stand on the hub's socket;
// a sibling worktree's concurrent boot could reach it while it exits,
// and the probe's own socket file must be gone afterwards.
// It scans the socket directory every test in the binary shares, which a parallel probe would litter mid-scan.
func capabilityProbeLeavesNoSocket(t *testing.T) {
	e := newHubEngine(t, t.TempDir(), "worktree", nil)
	if err := e.probeCapabilityLocked(); err != nil {
		t.Fatalf("probeCapabilityLocked() = %v, want nil", err)
	}

	if _, err := ListSessions(e.cfg.Tmux, e.Socket()); !IsNoServer(err) {
		t.Errorf("ListSessions on the hub socket after the probe error = %v, want no server running", err)
	}
	socketDir := socketDirFromEnv()
	if _, err := os.Lstat(filepath.Join(socketDir, e.Socket())); !os.IsNotExist(err) {
		t.Errorf("hub socket file after the probe: Lstat error = %v, want it absent", err)
	}
	entries, err := os.ReadDir(socketDir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read socket dir: %v", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "lym-p") {
			t.Errorf("socket dir holds %q after the probe, want no probe socket left", entry.Name())
		}
	}
}

// recordingTmux writes a stand-in tmux that records every invocation.
// It returns the stand-in's path and a reader of the recorded calls.
// The stand-in appends one argument per line to a log, then a "--" line.
func recordingTmux(t *testing.T) (tmuxPath string, calls func() [][]string) {
	t.Helper()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "calls.log")
	tmuxPath = filepath.Join(dir, "tmux")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" >> '" + logPath + "'\nprintf -- '--\\n' >> '" + logPath + "'\n"
	if err := os.WriteFile(tmuxPath, []byte(script), 0o755); err != nil {
		t.Fatalf("WriteFile tmux stand-in: %v", err)
	}
	return tmuxPath, func() [][]string {
		data, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatalf("ReadFile calls log: %v", err)
		}
		var recorded [][]string
		var current []string
		for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
			if line == "--" {
				recorded = append(recorded, current)
				current = nil
				continue
			}
			current = append(current, line)
		}
		return recorded
	}
}

// toggleOutcomeShowsOnTheClickingClient pins the tmux calls that show a toggle's outcome on the clicking client's bar.
// A message is shown on the clicking client first for ten seconds, with every # and % doubled,
// and the bar redraw follows in every case.
// The outcome is shown through a tmux command built on the spot, so only a spawned stand-in shows the calls.
// It sets the process-global version probe.
func toggleOutcomeShowsOnTheClickingClient(t *testing.T) {
	setTmuxVersionProbeForTest(t, func(string) (string, error) { return "tmux 3.6", nil })

	const socketPath, client = "/tmp/tmux-1000/sock", "/dev/pts/7"
	redraw := []string{"-S", socketPath, "refresh-client", "-S", "-t", client}
	tests := []struct {
		name    string
		message string
		want    func() [][]string
	}{
		{"EmptyMessageOnlyRedraws", "", func() [][]string { return [][]string{redraw} }},
		{"MessageIsShownThenRedrawn", "slack on", func() [][]string {
			return [][]string{{"-S", socketPath, "display-message", "-d", "10000", "-c", client, "slack on"}, redraw}
		}},
		{"HashAndPercentInTheMessageAreDoubled", "#3 is 50% done", func() [][]string {
			return [][]string{{"-S", socketPath, "display-message", "-d", "10000", "-c", client, "##3 is 50%% done"}, redraw}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmuxPath, calls := recordingTmux(t)

			ShowToggleOutcome(tmuxPath, socketPath, client, tt.message)

			if got, want := calls(), tt.want(); !slices.EqualFunc(got, want, slices.Equal[[]string]) {
				t.Errorf("ShowToggleOutcome(%q) tmux calls = %q; want %q", tt.message, got, want)
			}
		})
	}
}
