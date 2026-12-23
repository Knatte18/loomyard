// realtmux_helper_test.go holds the fixtures that bind an Engine to a session on a real tmux server.
// The tier2 tests that read what tmux answers use them.
// It also holds the server starts, the pane and window probes and the recorder of the calls such an engine makes.

package reedengine

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

const (
	bindingsClientCols = 120
	bindingsClientRows = 30
)

// ownWindow places a strand in a window of its own.
var ownWindow = render.Display{Anchor: render.AnchorOwnWindow}

// foregroundPaneCommand keeps a pane running a process that is not its shell.
const foregroundPaneCommand = "exec sleep 300"

// scrubProbeEnv is set by the cold-boot test and named in its engine's scrub.
// That makes the scrub's stripping of it observable.
const scrubProbeEnv = "LYM_REED_SCRUB_PROBE"

// seedReedConfig writes the minimal on-disk config structure for LoadConfig.
func seedReedConfig(t *testing.T, tmpDir string) {
	t.Helper()
	lymDir := filepath.Join(tmpDir, lymdirs.LymDirName)
	if err := os.Mkdir(lymDir, 0o755); err != nil {
		t.Fatalf("mkdir _lym: %v", err)
	}
	configDir := configengine.ConfigDir(tmpDir)
	if err := os.Mkdir(configDir, 0o755); err != nil {
		t.Fatalf("mkdir _lym/config: %v", err)
	}
	configFile := configengine.ConfigFile(tmpDir, "reed")
	if err := os.WriteFile(configFile, []byte(ConfigTemplate()), 0o644); err != nil {
		t.Fatalf("write config file: %v", err)
	}
}

// waitUntil polls cond every 20ms until it reports true or timeout elapses.
func waitUntil(t *testing.T, timeout time.Duration, msg string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: condition never became true within %s", msg, timeout)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// newSharedServerEngine builds an Engine bound to a fresh session it opens on the package's shared tmux server.
// The session is named after the engine's own temp worktree, whose base name is unique,
// so no other test reaches it, and cleanup kills it.
// The session is 100 by 21 and runs the configured shell.
// Sharing the server keeps the tier fast.
// A test on it kills no server and asserts nothing about the server's whole session set.
// It neither reads nor sets a server-global option other tests depend on.
// A test that must boots its own server.
// It skips the test when the configured multiplexer binary is absent.
func newSharedServerEngine(t *testing.T) *Engine {
	t.Helper()
	hubDir := t.TempDir()
	// The session takes the worktree's base name, so the base name must differ between the tests sharing the server.
	worktreeDir, err := os.MkdirTemp(hubDir, "worktree-")
	if err != nil {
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
	geom := Geometry{
		SocketKey:     tmuxkit.PackageServer(t, cfg.Tmux),
		SessionName:   SessionName(worktreeDir),
		AnchorPath:    worktreeDir,
		PaneCwd:       worktreeDir,
		WorktreeRoot:  worktreeDir,
		LogsDir:       filepath.Join(hubDir, "logs"),
		HubPath:       hubDir,
		WorktreeName:  filepath.Base(worktreeDir),
		NameShortname: "tc",
		NameSlug:      "tslug",
	}
	e := New(cfg, geom, testScrub)
	if err := e.tmux.run("new-session", "-d", "-s", geom.SessionName, "-x", "100", "-y", "21", "-c", worktreeDir, cfg.Shell); err != nil {
		t.Fatalf("new-session %s: %v", geom.SessionName, err)
	}
	t.Cleanup(func() {
		// Best-effort: a test may have ended the session itself.
		_ = e.tmux.run("kill-session", "-t", exactSessionTarget(geom.SessionName))
	})
	return e
}

// newIntegrationEngine builds an Engine rooted at a fresh t.TempDir() hub, with Config.Mouse overridden to mouse.
// It registers a t.Cleanup that always kills the scratch server, so no server leaks across test runs.
// It skips the test when the configured multiplexer binary is absent.
// The test validates whatever binary is configured, so an absent one leaves nothing to validate.
func newIntegrationEngine(t *testing.T, mouse string) *Engine {
	t.Helper()

	hubDir := t.TempDir()
	worktreeDir := filepath.Join(hubDir, "worktree")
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
	// Override the template-resolved default with this case's value.
	// It does not rely on the LYM_REED_MOUSE environment variable.
	cfg.Mouse = mouse

	geom := Geometry{
		SocketKey:     ServerName(hubDir),
		SessionName:   SessionName(worktreeDir),
		AnchorPath:    worktreeDir,
		PaneCwd:       worktreeDir,
		WorktreeRoot:  worktreeDir,
		LogsDir:       filepath.Join(hubDir, "logs"),
		HubPath:       hubDir,
		WorktreeName:  filepath.Base(worktreeDir),
		NameShortname: "tc",
		NameSlug:      "tslug",
	}
	e := New(cfg, geom, testScrub)

	// Always torn down, on success or failure: a scratch server that leaks leaves a stray process behind.
	tmuxkit.KillOnCleanup(t, cfg.Tmux, geom.SocketKey)
	return e
}

// newColdScratchEngine builds an *Engine rooted at a fresh t.TempDir(), against the LoadConfig-resolved cfg.
// It runs on its own scratch socket, derived from the temp dir's hash.
// A leaked scratch server therefore can never collide with a real hub server or another test's socket.
// It self-skips when the configured multiplexer binary is absent.
// It registers a t.Cleanup that tears down the engine's sessions and server on every path, including a failed run.
func newColdScratchEngine(t *testing.T) *Engine {
	t.Helper()
	tmpDir := t.TempDir()
	seedReedConfig(t, tmpDir)

	cfg, err := LoadConfig(configengine.Dirs{Anchor: tmpDir}, "reed")
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if _, err := exec.LookPath(cfg.Tmux); err != nil {
		t.Skipf("configured multiplexer binary %q not found: %v", cfg.Tmux, err)
	}

	hub := filepath.Dir(tmpDir)
	geom := Geometry{
		SocketKey:     ServerName(hub),
		SessionName:   SessionName(tmpDir),
		AnchorPath:    tmpDir,
		PaneCwd:       tmpDir,
		WorktreeRoot:  tmpDir,
		LogsDir:       filepath.Join(hub, "logs"),
		WorktreeName:  filepath.Base(tmpDir),
		HubPath:       hub,
		NameShortname: "tc",
		NameSlug:      "tslug",

		DiscoverSignalPath: filepath.Join(hub, DiscoverSignalFileName),
	}
	e := New(cfg, geom, EnvScrub{Names: append([]string{scrubProbeEnv}, testScrub.Names...), Prefixes: testScrub.Prefixes})

	// Registered before the Down cleanup so it runs after it.
	// The kill-server guards against a leaked scratch server when a failed test never reaches a clean teardown,
	// and it removes the server's socket file.
	tmuxkit.KillOnCleanup(t, cfg.Tmux, geom.SocketKey)
	t.Cleanup(func() {
		// Best-effort: Down may already have nothing left to tear down.
		// The test may have torn it down itself, or never booted on a failure path.
		_, _ = e.Down()
	})

	return e
}

// newHubEngine builds the engine for the worktree directory named worktree under hubDir.
// It loads the worktree's seeded reed.yaml, passes it to configure, and uses the geometry of a hub-mode worktree.
// It registers no key with the kit, and skips the test when the configured multiplexer binary is absent.
func newHubEngine(t *testing.T, hubDir, worktree string, configure func(cfg *Config)) *Engine {
	t.Helper()
	worktreeDir := filepath.Join(hubDir, worktree)
	if err := os.MkdirAll(worktreeDir, 0o755); err != nil {
		t.Fatalf("mkdir worktree dir: %v", err)
	}
	seedReedConfig(t, worktreeDir)
	cfg, err := LoadConfig(configengine.Dirs{Anchor: worktreeDir}, "reed")
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if configure != nil {
		configure(&cfg)
	}
	if _, err := exec.LookPath(cfg.Tmux); err != nil {
		t.Skipf("configured multiplexer binary %q not found: %v", cfg.Tmux, err)
	}
	geom := Geometry{
		SocketKey:     ServerName(hubDir),
		SessionName:   SessionName(worktreeDir),
		AnchorPath:    worktreeDir,
		PaneCwd:       worktreeDir,
		WorktreeRoot:  worktreeDir,
		LogsDir:       filepath.Join(hubDir, "logs"),
		HubPath:       hubDir,
		WorktreeName:  filepath.Base(worktreeDir),
		NameShortname: "tc",
		NameSlug:      "tslug",
	}
	return New(cfg, geom, testScrub)
}

// bootOwnServer runs Up on e and returns its error.
// The key is registered with the kit only after the boot, so the server is reed's own and not the kit's pre-started one.
func bootOwnServer(t *testing.T, e *Engine) error {
	t.Helper()
	_, err := e.Up()
	tmuxkit.KillOnCleanup(t, e.cfg.Tmux, e.Socket())
	return err
}

// newOwnServerEngine builds the engine of a hub worktree on a server of its own that already holds the engine's session.
// The server is the kit's, so the test may set server-global options and end the server.
func newOwnServerEngine(t *testing.T) *Engine {
	t.Helper()
	e := newHubEngine(t, t.TempDir(), "worktree", nil)
	tmuxkit.KillOnCleanup(t, e.cfg.Tmux, e.Socket())
	if err := e.tmux.run("new-session", "-d", "-s", e.SessionName(), "-c", e.geom.PaneCwd); err != nil {
		t.Fatalf("new-session %s: %v", e.SessionName(), err)
	}
	return e
}

// engineOnSocket builds an Engine like base that addresses the -L socket key instead.
func engineOnSocket(base *Engine, key string) *Engine {
	geom := base.geom
	geom.SocketKey = key
	return New(base.cfg, geom, testScrub)
}

// shortenWaits gives e brief polls and a brief reap bound,
// so a test that boots and tears down a real server does not wait out the production durations.
// The reap bound stays generous enough for a pane child to exit after the hangup.
func shortenWaits(e *Engine) {
	e.reapTimeout = 3 * time.Second
	e.bootPollInterval = 10 * time.Millisecond
	e.socketGonePoll = 10 * time.Millisecond
}

// recordTmuxCalls installs a fakeTmux on e that scripts nothing and forwards every call to e's real server,
// so a test reads the calls the engine made while tmux itself answers them.
func recordTmuxCalls(t *testing.T, e *Engine) *fakeTmux {
	t.Helper()
	real := e.tmux
	fake := installFakeTmux(t, e)
	fake.forwardTo(real)
	return fake
}

// mustTmuxOutput runs one tmux command on the engine's server and fails the test on error.
func mustTmuxOutput(t *testing.T, e *Engine, args ...string) string {
	t.Helper()
	out, err := e.tmux.output(args...)
	if err != nil {
		t.Fatalf("tmux %v: %v", args, err)
	}
	return out
}

// windowOfPane returns the id of the window holding paneID, failing the test when tmux cannot say.
func windowOfPane(t *testing.T, e *Engine, paneID string) string {
	t.Helper()
	out, err := e.tmux.output("display-message", "-p", "-t", paneID, "#{window_id}")
	if err != nil {
		t.Fatalf("window of pane %q: %v", paneID, err)
	}
	return strings.TrimSpace(out)
}

// paneField reads one tmux format from target on e's server.
func paneField(t *testing.T, e *Engine, target, format string) string {
	t.Helper()
	return strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", target, format))
}

// panePID reads the process id tmux reports for paneID.
func panePID(t *testing.T, e *Engine, paneID string) int {
	t.Helper()
	pid, err := strconv.Atoi(paneField(t, e, paneID, "#{pane_pid}"))
	if err != nil {
		t.Fatalf("pane_pid of %s: %v", paneID, err)
	}
	return pid
}

// firstPaneOf returns the id of the pane the session's current window shows.
func firstPaneOf(t *testing.T, e *Engine) string {
	t.Helper()
	return paneField(t, e, exactSessionWindowTarget(e.SessionName()), "#{pane_id}")
}

// openPaneWindow opens a detached window in e's session and returns its window id and pane id.
// An empty command runs the configured shell.
func openPaneWindow(t *testing.T, e *Engine, command string) (windowID, paneID string) {
	t.Helper()
	args := []string{"new-window", "-d", "-P", "-F", "#{window_id} #{pane_id}", "-t", exactSessionWindowTarget(e.SessionName())}
	if command == "" {
		args = append(args, e.cfg.Shell)
	} else {
		args = append(args, command)
	}
	fields := strings.Fields(mustTmuxOutput(t, e, args...))
	if len(fields) != 2 {
		t.Fatalf("new-window answered %v; want a window id and a pane id", fields)
	}
	return fields[0], fields[1]
}

// splitPane splits targetPane without moving focus and returns the new pane's id.
func splitPane(t *testing.T, e *Engine, targetPane, command string) string {
	t.Helper()
	return strings.TrimSpace(mustTmuxOutput(t, e, "split-window", "-d", "-P", "-F", "#{pane_id}", "-t", targetPane, command))
}

// setWindowOption sets a window option on window.
func setWindowOption(t *testing.T, e *Engine, window, option, value string) {
	t.Helper()
	if err := e.tmux.run("set-option", "-w", "-t", window, option, value); err != nil {
		t.Fatalf("set-option %s %s: %v", window, option, err)
	}
}

// openSecondSession opens a detached session beside e's, named after it, and returns its name and pane id.
func openSecondSession(t *testing.T, e *Engine) (name, paneID string) {
	t.Helper()
	name = e.SessionName() + "-other"
	paneID = strings.TrimSpace(mustTmuxOutput(t, e, "new-session", "-d", "-P", "-F", "#{pane_id}", "-s", name, foregroundPaneCommand))
	t.Cleanup(func() {
		// Best-effort: a test may have ended the session itself.
		_ = e.tmux.run("kill-session", "-t", exactSessionTarget(name))
	})
	return name, paneID
}

// otherSessionPane opens a second session next to e's on the shared server and returns its pane id.
func otherSessionPane(t *testing.T, e *Engine) string {
	t.Helper()
	other := e.SessionName() + "-other"
	paneID := mustTmuxOutput(t, e, "new-session", "-d", "-s", other, "-P", "-F", "#{pane_id}")
	t.Cleanup(func() { _ = e.tmux.run("kill-session", "-t", exactSessionTarget(other)) })
	return strings.TrimSpace(paneID)
}

// startSessionNamed opens a detached session called name on e's server, which holds no session of its own yet.
func startSessionNamed(t *testing.T, e *Engine, name string) {
	t.Helper()
	if err := e.tmux.run("new-session", "-d", "-s", name, "-c", e.geom.PaneCwd); err != nil {
		t.Fatalf("new-session %s: %v", name, err)
	}
}

// waitForShellPrompt waits until the configured shell runs in the pane's foreground and has drawn on its screen.
func waitForShellPrompt(t *testing.T, e *Engine, paneID string) {
	t.Helper()
	// tmux reports the start command of a pane that has no foreground process yet, and then its own name until the exec.
	// Only output from the pane proves that the shell itself runs.
	waitUntil(t, 10*time.Second, "pane "+paneID+" never drew a prompt", func() bool {
		out, err := e.tmux.output("capture-pane", "-p", "-t", paneID)
		return err == nil && strings.TrimSpace(out) != ""
	})
	waitForPaneCommand(t, e, paneID, filepath.Base(e.cfg.Shell))
}

// waitForPaneCommand waits until tmux reports command as the pane's foreground process.
// The command must differ from the one the pane started with, which tmux also reports before the pane runs anything.
func waitForPaneCommand(t *testing.T, e *Engine, paneID, command string) {
	t.Helper()
	waitUntil(t, 10*time.Second, "pane "+paneID+" never ran "+command, func() bool {
		out, err := e.tmux.output("display-message", "-p", "-t", paneID, "#{pane_current_command}")
		return err == nil && strings.TrimSpace(out) == command
	})
}

// sessionPaneIDs returns the id of every pane in e's session, as tmux lists them.
func sessionPaneIDs(t *testing.T, e *Engine) []string {
	t.Helper()
	return strings.Fields(mustTmuxOutput(t, e, "list-panes", "-s", "-t", exactSessionTarget(e.SessionName()), "-F", "#{pane_id}"))
}

// readSessionGeneration reads session's stamp from tmux through the generation probe's format.
func readSessionGeneration(t *testing.T, e *Engine, session string) PaneGeneration {
	t.Helper()
	fields := strings.Split(paneField(t, e, exactSessionWindowTarget(session), paneGenerationFormat), "|")
	if len(fields) != 3 {
		t.Fatalf("generation of session %q = %v; want three fields", session, fields)
	}
	return PaneGeneration{SessionName: session, TmuxSessionID: fields[0], ServerPID: fields[1], Created: fields[2]}
}

// stateStrand reads guid's record from the persisted state.
func stateStrand(t *testing.T, e *Engine, guid string) (Strand, bool) {
	t.Helper()
	st, err := LoadState(e.stateDir())
	if err != nil || st == nil {
		t.Fatalf("LoadState = (%+v, %v), want a readable state", st, err)
	}
	return strandByGUID(st.Strands, guid)
}

// readOrEmpty returns path's content, or "" when it cannot be read yet.
func readOrEmpty(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

// ownWindowDisplay prints format for target through display-message on e's server.
func ownWindowDisplay(t *testing.T, e *Engine, target, format string) string {
	t.Helper()
	out, err := e.tmux.output("display-message", "-p", "-t", target, format)
	if err != nil {
		t.Fatalf("display-message %s %s: %v", target, format, err)
	}
	return strings.TrimSpace(out)
}

// ownWindowNumber reads the integer format of target.
func ownWindowNumber(t *testing.T, e *Engine, target, format string) int {
	t.Helper()
	n, err := strconv.Atoi(ownWindowDisplay(t, e, target, format))
	if err != nil {
		t.Fatalf("%s of %s: %v", format, target, err)
	}
	return n
}

// ownWindowPaneOrigin returns the left and top cell of pane.
func ownWindowPaneOrigin(t *testing.T, e *Engine, pane string) (left, top string) {
	t.Helper()
	fields := strings.Fields(ownWindowDisplay(t, e, pane, "#{pane_left} #{pane_top}"))
	if len(fields) != 2 {
		t.Fatalf("pane origin of %s = %v, want left and top", pane, fields)
	}
	return fields[0], fields[1]
}

// lymSleepStub writes a `lym` stub that sleeps for its first argument's seconds and returns its path.
func lymSleepStub(t *testing.T) string {
	t.Helper()
	stub := filepath.Join(t.TempDir(), "lym")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nsleep \"$1\"\n"), 0o755); err != nil {
		t.Fatalf("write lym stub: %v", err)
	}
	return stub
}

// openRawWindow opens a detached window in e's session through tmux directly, named name when it is not empty.
// It returns the window id and the id of its one pane.
func openRawWindow(t *testing.T, e *Engine, name string) (windowID, paneID string) {
	t.Helper()
	args := []string{"new-window", "-d", "-P", "-F", "#{window_id} #{pane_id}", "-t", exactSessionWindowTarget(e.SessionName())}
	if name != "" {
		args = append(args, "-n", name)
	}
	args = append(args, "sleep 300")
	fields := strings.Fields(mustTmuxOutput(t, e, args...))
	if len(fields) != 2 {
		t.Fatalf("new-window printed %q, want a window id and a pane id", fields)
	}
	return fields[0], fields[1]
}

// leaveCorpse ends the command of the pane paneID in the window windowID and keeps the dead pane in its window.
func leaveCorpse(t *testing.T, e *Engine, windowID, paneID string) {
	t.Helper()
	mustTmuxOutput(t, e, "set-option", "-w", "-t", windowID, "remain-on-exit", "on")
	mustTmuxOutput(t, e, "respawn-pane", "-k", "-t", paneID, "true")
	waitUntil(t, 10*time.Second, "pane "+paneID+" never died", func() bool {
		out, err := e.tmux.output("display-message", "-p", "-t", paneID, "#{pane_dead}")
		return err == nil && strings.TrimSpace(out) == "1"
	})
}
