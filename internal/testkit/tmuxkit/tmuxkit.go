// Package tmuxkit starts the hermetic tmux servers a test drives, each on a `-L` key it registers for the run.
//
// A package that uses it runs its TestMain through `testmain.Main`, so `TMUX_TMPDIR` names a private directory.
// Every server under that directory is killed once the package's tests have run.
// Socket hands a single test a unique `-L` key and, when the test ends, kills its server and removes its socket file.
// KillOnCleanup does the same for a key the test did not mint.
// PackageServer hands one shared server to every test of the package that names its own sessions.
// The end-of-package sweep kills that server; PackageServer kills none and asserts nothing about the whole session set.
// Socket, KillOnCleanup and PackageServer each first start a hermetic server on the key from the kit's own tmux config,
// so no server a test uses reads `~/.tmux.conf`, starts login-shell panes or exits when it has no session.
// The config marks its servers with the user option `@lym_test_server`, as no stale holder.
// The code under test starts a server itself in two cases:
// after a test's own `down` or `kill-server` on its key, or when a test registers its key after that code's boot.
// Such a server reads no `~/.tmux.conf` either and pins the same two shell options per session,
// so the kit's server differs from it only by the two extra lines, `exit-empty off` and the marker.
// Every server start counts as a tmux server in the run's cost.
// ReleaseOnCleanup frees a fixture hub's directory from the processes a server left in it, which matters on Windows.
//
// It is exempt from the Testkit Invariant's `os/exec` ban, bounded to starting `tmux` servers on its own keys.
// On Windows it also runs PowerShell, through execkit, to find the processes that hold a hub.
// A test binary killed by a panic or timeout skips the end-of-package sweep and leaves its servers;
// Socket's cleanup still covers ordinary test failures.
package tmuxkit

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/testkit/costkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

const (
	// configFileName is the file name of the kit's tmux config in the directory `TMUX_TMPDIR` names.
	configFileName = "lym-test-tmux.conf"

	// testServerOption is the tmux option that, set to "on", marks a test server as no stale holder.
	testServerOption = "@lym_test_server"

	// startServerWait bounds the start of a server, so a server that stopped answering cannot hang the test binary.
	startServerWait = 30 * time.Second

	// startOutputWait bounds the wait for the output of a start that has ended or was killed.
	startOutputWait = 5 * time.Second
)

var (
	// packageServerOnce guards the start of the package's shared server.
	packageServerOnce sync.Once
	// packageServerKey is the `-L` key of the package's shared server, empty until that server has started.
	packageServerKey string

	configOnce sync.Once
	configPath string
	configErr  error
)

// Socket returns a unique `-L` key for one test, with a hermetic server already running on it.
// It registers the server's teardown in t.Cleanup through KillOnCleanup.
// tmux is the binary to run.
func Socket(t *testing.T, tmux string) string {
	t.Helper()
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatalf("tmuxkit: random socket key: %v", err)
	}
	key := "lymtest-" + hex.EncodeToString(b[:])
	KillOnCleanup(t, tmux, key)
	return key
}

// PackageServer returns the `-L` key of one hermetic server shared by every test of the package that calls it, started on first use.
// It is for a test that names its own sessions, kills no server and asserts nothing about the server's whole session set.
// It registers no cleanup: the end-of-package sweep kills every server under the run's socket directory.
// tmux is the binary to run.
func PackageServer(t *testing.T, tmux string) string {
	t.Helper()
	packageServerOnce.Do(func() {
		var b [8]byte
		if _, err := rand.Read(b[:]); err != nil {
			t.Fatalf("tmuxkit: random socket key: %v", err)
		}
		key := "lympkg-" + hex.EncodeToString(b[:])
		testmain.RegisterKey(key)
		if err := startServer(tmux, key); err != nil {
			t.Fatalf("tmuxkit: %v", err)
		}
		packageServerKey = key
	})
	if packageServerKey == "" {
		t.Fatal("tmuxkit: the package server failed to start in an earlier test")
	}
	return packageServerKey
}

// KillOnCleanup pre-starts a hermetic server on the `-L` key key and registers the key.
// When the test ends, it runs a `kill-server` on the key, removes the key's socket file
// and kills every process its panes' sessions still hold.
// It is for a key a test did not mint itself, such as the server name key of a fixture hub.
// The server reads the kit's own config instead of `~/.tmux.conf`, starts non-login panes and survives having no session.
// The removed file is the one path for key under the current `TMUX_TMPDIR`'s per-user directory,
// and it is removed only when the socket no longer accepts connections.
// tmux is the binary to run.
func KillOnCleanup(t *testing.T, tmux, key string) {
	t.Helper()
	testmain.RegisterKey(key)
	t.Cleanup(func() { testmain.KillServer(tmux, key) })
	if err := startServer(tmux, key); err != nil {
		t.Fatalf("tmuxkit: %v", err)
	}
}

// ConfigText returns the kit's tmux config for shell.
// Under it a pane's shell starts without the login flag,
// a server with no session stays alive,
// and the server is marked as no stale holder.
func ConfigText(shell string) string {
	return fmt.Sprintf("set -g default-shell %q\nset -g default-command %q\nset -g exit-empty off\nset -g %s on\n", shell, shell, testServerOption)
}

// serverConfig writes the kit's tmux config once per test binary, under the directory `TMUX_TMPDIR` names.
// It returns the config's path.
// The config is for the shell `$SHELL` names, else `sh`.
func serverConfig() (string, error) {
	configOnce.Do(func() {
		dir := os.Getenv("TMUX_TMPDIR")
		if dir == "" {
			configErr = errors.New("TMUX_TMPDIR unset: the package's TestMain does not run through testmain.Main")
			return
		}
		shell := os.Getenv("SHELL")
		if shell == "" {
			shell = "sh"
		}
		configPath = filepath.Join(dir, configFileName)
		if err := os.WriteFile(configPath, []byte(ConfigText(shell)), 0o600); err != nil {
			configErr = fmt.Errorf("write tmux config: %w", err)
		}
	})
	return configPath, configErr
}

// startServer starts a tmux server on the `-L` key key from the kit's config, never reading `~/.tmux.conf`, with no session.
// On a key whose server already runs, it changes nothing.
// Every session and pane on the key inherits the server's environment,
// which is the test process's less the variables no pane may inherit.
// It does nothing on Windows.
func startServer(tmux, key string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	config, err := serverConfig()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), startServerWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, tmux, "-f", config, "-L", key, "start-server")
	cmd.WaitDelay = startOutputWait
	cmd.Dir = filepath.Dir(config)
	cmd.Env = ServerEnviron(os.Environ())
	costkit.CountTmuxServer()
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("start tmux server on %q: %w\n%s", key, err, out)
	}
	return nil
}

// ServerEnviron returns environ without the variables no pane may inherit from the process that starts the server.
// Those are the engines' variables, the trace id, the agent name variables of the enclosing strand,
// and the mark of a run's own process.
func ServerEnviron(environ []string) []string {
	clean := make([]string, 0, len(environ))
	for _, entry := range environ {
		key, _, _ := strings.Cut(entry, "=")
		switch {
		// The engine filter copies the scrub the engines declare.
		// This package cannot import the engines, because their tests import the kit.
		// The kit's external tests pin the two copies together.
		case key == "CLAUDECODE", key == "CLAUDE_CONFIG_DIR", strings.HasPrefix(key, "CLAUDE_CODE_"), strings.HasPrefix(key, "CODEX_"):
		case key == "LYM_TRACE_ID", key == agentname.StrandNameEnv, key == agentname.ParentEnv, key == "LYM_RUN_PROCESS":
		default:
			clean = append(clean, entry)
		}
	}
	return clean
}
