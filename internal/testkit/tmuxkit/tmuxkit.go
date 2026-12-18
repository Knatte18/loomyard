// Package tmuxkit starts the hermetic tmux servers a test drives, each on a `-L` key it registers for the run.
//
// The package's TestMain runs through the test main kit, which points `TMUX_TMPDIR` at a private directory.
// That kit sweeps every server under the directory once the tests have run.
// Socket hands a single test a unique `-L` key and, when the test ends, kills its server and removes its socket file.
// KillOnCleanup does the same for a key the test did not mint.
// PackageServer hands one shared server to every test of the package that names its own sessions.
// The end-of-package sweep kills that server; PackageServer kills none and asserts nothing about the whole session set.
// Socket, KillOnCleanup and PackageServer each first start a hermetic server on the key from the kit's own tmux config,
// so no server a test uses reads `~/.tmux.conf`, starts login-shell panes or exits when it has no session.
// The config marks its servers with the user option `@lym_test_server`.
// Reed's stale-holder probe reads that option to leave such a server alone.
// A server reed starts itself reads no `~/.tmux.conf` either and pins the same two shell options per session,
// so the kit's server differs from reed's own only by the two extra lines, `exit-empty off` and the marker.
// Reed starts a server itself in two cases:
// after a test's own `down` or `kill-server` on its key, or when a test registers its key after reed's boot.
// Every server start counts as a tmux server in the run's cost.
//
// It is exempt from the Testkit Invariant's `os/exec` ban, bounded to starting `tmux` servers on its own keys.
// A test binary killed by a panic or timeout skips the end-of-package sweep and leaves its servers;
// Socket's cleanup still covers ordinary test failures.
package tmuxkit

import (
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

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/testkit/costkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

const (
	// configFileName is the kit's tmux config, written once per test binary into the directory `TMUX_TMPDIR` names.
	configFileName = "lym-test-tmux.conf"

	// testServerOption is the tmux option the kit sets to "on" so reed's stale-holder probe spares a test server.
	testServerOption = "@lym_test_server"
)

var (
	// packageServerOnce guards the start of the key PackageServer hands out.
	packageServerOnce sync.Once
	// packageServerKey is the `-L` key of the package's shared server, empty until PackageServer starts it.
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
// In t.Cleanup it runs a `kill-server` on the key and removes the key's socket file,
// and it kills every process its panes' sessions still hold.
// It is the helper for a key a test did not mint itself, such as a `reedengine.ServerName` key of a fixture hub.
// The server reads the kit's own config instead of `~/.tmux.conf` and starts non-login panes.
// It survives having no session, and a start failure fails the test.
// The cleanup removes the one path for key under the current `TMUX_TMPDIR`'s per-user directory, never a glob,
// and it removes only a socket that no longer accepts connections.
// tmux is the binary to run.
func KillOnCleanup(t *testing.T, tmux, key string) {
	t.Helper()
	testmain.RegisterKey(key)
	t.Cleanup(func() { testmain.KillServer(tmux, key) })
	if err := startServer(tmux, key); err != nil {
		t.Fatalf("tmuxkit: %v", err)
	}
}

// ConfigText is the kit's tmux config for shell.
// `default-shell` and an equal `default-command` start a pane's shell without the login flag;
// `exit-empty off` keeps a server with no session alive,
// and the marker option tells reed's stale-holder probe to leave the server alone.
func ConfigText(shell string) string {
	return fmt.Sprintf("set -g default-shell %q\nset -g default-command %q\nset -g exit-empty off\nset -g %s on\n", shell, shell, testServerOption)
}

// serverConfig writes the kit's tmux config once per test binary, under the directory `TMUX_TMPDIR` names.
// It returns the config's path.
// The config is ConfigText for `$SHELL`, else `sh`.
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
// On a key whose server already runs, the start is a client command that changes nothing.
// The server is the process every session and pane on the key inherits its environment from, so its environment is the test process's less what reed's own server spawn strips.
// It does nothing on Windows.
func startServer(tmux, key string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	config, err := serverConfig()
	if err != nil {
		return err
	}
	cmd := exec.Command(tmux, "-f", config, "-L", key, "start-server")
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
// The engine filter copies the scrub the engines declare.
// This package cannot import the engines, because their tests import the kit.
// The kit's external tests pin the two copies together.
func ServerEnviron(environ []string) []string {
	clean := make([]string, 0, len(environ))
	for _, entry := range environ {
		key, _, _ := strings.Cut(entry, "=")
		switch {
		case key == "CLAUDECODE", key == "CLAUDE_CONFIG_DIR", strings.HasPrefix(key, "CLAUDE_CODE_"), strings.HasPrefix(key, "CODEX_"):
		case key == "LYM_TRACE_ID", key == agentname.StrandNameEnv, key == agentname.ParentEnv, key == "LYM_RUN_PROCESS":
		default:
			clean = append(clean, entry)
		}
	}
	return clean
}
