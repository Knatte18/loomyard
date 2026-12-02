//go:build !windows

// serverconfig_integration_test.go proves against a real tmux server that reed's own server reads no operator config and that its strand panes start non-login shells.
// It also pins the shell options reed's session pins share with the test kit's server config, and that the capability probe's transient server stays off the hub's socket.

package reedengine

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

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

// TestBoot_ReadsNoOperatorConfigAndStartsNonLoginPanes boots reed under a HOME whose `.tmux.conf` sets a marker option and creates a session of its own.
// The key is registered with the kit only after the boot, so reed starts the server itself; a probe or spawn that read the config would leave the marker set or the config's session alive.
// It reads no operator config, pins the resolved shell on the session, and a pane split into the session starts that shell, which a login-shell pane would not report.
//
// The second step checks that the kit's shell option names match the names reed pins per session.
// It sets HOME, which is process-global state, so it does not run in parallel.
func TestBoot_ReadsNoOperatorConfigAndStartsNonLoginPanes(t *testing.T) {
	tiergate.Require(t, 2)
	t.Run("ReadsNoOperatorConfigAndStartsNonLoginPanes", func(t *testing.T) {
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
	})

	t.Run("KitConfigSharesReedsShellPins", func(t *testing.T) {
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
	})
}

// TestProbeCapabilityLocked_RunsVersionThenListCommandsThroughTmuxCmd pins that the probe runs tmux through TmuxCmd.
// TmuxCmd carries the -L socket, so the probe stays off the operator's global default socket.
// A probe that shelled out to the configured binary directly would make no call the recorder sees.
func TestProbeCapabilityLocked_RunsVersionThenListCommandsThroughTmuxCmd(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newSharedServerEngine(t)
	fake := recordTmuxCalls(t, e)

	if err := e.probeCapabilityLocked(); err != nil {
		t.Fatalf("probeCapabilityLocked() = %v, want nil", err)
	}

	if got, want := fake.Sequence(), []string{"-V", "list-commands"}; !slices.Equal(got, want) {
		t.Errorf("probe tmux calls = %q, want %q", got, want)
	}
}

// TestProbeCapability_LeavesTheHubSocketAndNoProbeSocketBehind probes a hub with no server running.
// The transient server `list-commands` starts must never stand on the hub's socket;
// a sibling worktree's concurrent boot could reach it while it exits,
// and the probe's own socket file must be gone afterwards.
//
// Not parallel: it scans the socket directory every test in the binary shares, which a parallel probe would litter mid-scan.
func TestProbeCapability_LeavesTheHubSocketAndNoProbeSocketBehind(t *testing.T) {
	tiergate.Require(t, 2)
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
