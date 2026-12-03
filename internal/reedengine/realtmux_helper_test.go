// realtmux_helper_test.go holds the fixtures that bind an Engine to a session on a real tmux server.
// The tier2 tests that read what tmux answers use them.
// It also holds the recorder that logs the calls such an engine makes.

package reedengine

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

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
