//go:build !windows

// tmuxkit_integration_test.go pins, against a real tmux,
// where the kit's servers stand, how they are set up and what their cleanup removes.

package tmuxkit

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// socketFile returns the path of the socket file tmux creates for the `-L` key key under the directory base.
func socketFile(base, key string) string {
	return filepath.Join(base, "tmux-"+strconv.Itoa(os.Getuid()), key)
}

// requireTmux returns the path of the tmux binary on PATH, and skips t when there is none.
func requireTmux(t *testing.T) string {
	t.Helper()
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux not on PATH")
	}
	return tmux
}

// hasServer reports whether a server with a session runs on the `-L` key key.
func hasServer(tmux, key string) bool {
	return execkit.Command(tmux, "-L", key, "has-session").Run() == nil
}

func TestSocket_KillsServerAtCleanup(t *testing.T) {
	tiergate.Require(t, 2)
	tmux := requireTmux(t)

	tests := []struct {
		name string
		key  func(t *testing.T) string
	}{
		{"minted by Socket", func(t *testing.T) string { return Socket(t, tmux) }},
		{"chosen by the test", func(t *testing.T) string {
			key := "lymchosen-" + strconv.Itoa(os.Getpid())
			KillOnCleanup(t, tmux, key)
			return key
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var key string
			t.Run("owner", func(t *testing.T) {
				key = tt.key(t)
				if out, err := execkit.Command(tmux, "-L", key, "new-session", "-d", "-s", "kit").CombinedOutput(); err != nil {
					t.Fatalf("start server: %v\n%s", err, out)
				}
				if !hasServer(tmux, key) {
					t.Fatal("server not running after new-session")
				}
				if _, err := os.Stat(socketFile(os.Getenv("TMUX_TMPDIR"), key)); err != nil {
					t.Fatalf("socket file missing while the server runs: %v", err)
				}
			})

			if hasServer(tmux, key) {
				t.Errorf("server on key %q survived the owning test's cleanup", key)
			}
			if _, err := os.Lstat(socketFile(os.Getenv("TMUX_TMPDIR"), key)); !os.IsNotExist(err) {
				t.Errorf("socket file of key %q survived the owning test's cleanup: %v", key, err)
			}
		})
	}
}

func TestSocket_LandsUnderMainDirectory(t *testing.T) {
	tiergate.Require(t, 2)
	tmux := requireTmux(t)
	tmpdir := os.Getenv("TMUX_TMPDIR")
	if tmpdir == "" {
		t.Fatal("TMUX_TMPDIR unset: the package's TestMain does not run through Main")
	}

	key := Socket(t, tmux)
	if out, err := execkit.Command(tmux, "-L", key, "new-session", "-d", "-s", "kit").CombinedOutput(); err != nil {
		t.Fatalf("start server: %v\n%s", err, out)
	}

	if _, err := os.Stat(socketFile(tmpdir, key)); err != nil {
		t.Errorf("socket not under Main's directory: %v", err)
	}
	// The default socket directory is under the literal /tmp, since TMPDIR names the run's own directory here.
	if _, err := os.Stat(socketFile("/tmp", key)); err == nil {
		t.Errorf("socket %q also landed in the default directory", key)
	}
}

// HOME and the variables set through t.Setenv are process-global state, so the test does not call t.Parallel.
func TestSocket_StartsHermeticNonLoginServer(t *testing.T) {
	tiergate.Require(t, 2)
	tmux := requireTmux(t)

	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".tmux.conf"), []byte("set -g @operator_marker leaked\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	leaked := []string{"CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", logger.TraceIDEnv, agentname.StrandNameEnv, agentname.ParentEnv}
	for _, name := range leaked {
		t.Setenv(name, "leaked")
	}
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "sh"
	}

	key := Socket(t, tmux)
	run := func(args ...string) string {
		t.Helper()
		out, err := execkit.Command(tmux, append([]string{"-L", key}, args...)...).Output()
		if err != nil {
			t.Fatalf("tmux %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}

	for option, want := range map[string]string{
		"@operator_marker": "",
		"default-command":  shell,
		"default-shell":    shell,
		"exit-empty":       "off",
		testServerOption:   "on",
	} {
		if got := run("show-options", "-gqv", option); got != want {
			t.Errorf("option %s = %q; want %q", option, got, want)
		}
	}

	run("new-session", "-d", "-s", "kit")
	if got := run("split-window", "-d", "-P", "-F", "#{pane_start_command}", "-t", "kit"); got != shell {
		t.Errorf("split pane start command = %q; want %q, which a login-shell pane leaves empty", got, shell)
	}

	for _, line := range strings.Split(run("show-environment", "-g"), "\n") {
		name, _, _ := strings.Cut(line, "=")
		if slices.Contains(leaked, name) {
			t.Errorf("server environment carries %q", line)
		}
	}
}

func TestPackageServer_OneKeyPerBinary(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	tmux := requireTmux(t)

	first := PackageServer(t, tmux)
	if second := PackageServer(t, tmux); second != first {
		t.Errorf("second call returned key %q; want the first call's %q", second, first)
	}
	if out, err := execkit.Command(tmux, "-L", first, "list-sessions").CombinedOutput(); err != nil && !strings.Contains(string(out), "no sessions") {
		t.Errorf("package server does not answer list-sessions: %v\n%s", err, out)
	}
	if !testmain.Registered(first) {
		t.Errorf("package server key %q is not registered", first)
	}
}
