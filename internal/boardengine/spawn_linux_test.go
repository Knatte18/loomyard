// spawn_linux_test.go tests the registration of the detached board sync child in the owner record.
// It also tests where the child writes its standard error.

package boardengine

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSpawnSync_RegistersUnderTheHubOwner(t *testing.T) {
	// Not parallel: it replaces package variables, sets the environment and captures the process-wide logger.
	tiergate.Require(t, 0)
	// ls refuses the pusher's flags on its standard error and exits.
	refusing, err := exec.LookPath("ls")
	if err != nil {
		t.Skip("no ls binary on PATH")
	}
	previous := syncExecutable
	syncExecutable = func() (string, error) { return refusing, nil }
	spawnUnderTest = true
	t.Cleanup(func() { syncExecutable, spawnUnderTest = previous, false })

	tests := []struct {
		name    string
		blocked bool
		// skipEnv, when set, names the variable set to "1" for the call.
		skipEnv string
		// hosted installs a hosted start for the call.
		hosted bool
	}{
		{name: "HostedStartSpawnsNone", hosted: true},
		{name: "RegistersUnderTheHubOwner"},
		{name: "UnwritableRecordDirStillSpawns", blocked: true},
		{name: "SkipGitSpawnsNone", skipEnv: "FABRIC_SKIP_GIT"},
		{name: "SkipPushSpawnsNone", skipEnv: "FABRIC_SKIP_PUSH"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hub := t.TempDir()
			board := fabriclayout.BoardDir(hub)
			if err := os.MkdirAll(board, 0o755); err != nil {
				t.Fatal(err)
			}
			buf := logcapture.Capture(t)

			if tt.hosted {
				var started []string
				t.Cleanup(InstallHostedBoardPusher(func(boardPath string) error {
					started = append(started, boardPath)
					return nil
				}))
				if err := SpawnSync(board); err != nil {
					t.Fatalf("SpawnSync() = %v; want nil", err)
				}
				if !slices.Equal(started, []string{board}) {
					t.Errorf("hosted starts = %q; want %q", started, board)
				}
				if _, err := os.Stat(fabriclayout.RunProcDir(hub)); !os.IsNotExist(err) {
					t.Errorf("os.Stat(%s) = %v; want no record directory, since no child was spawned", fabriclayout.RunProcDir(hub), err)
				}
				return
			}

			if tt.skipEnv != "" {
				t.Setenv(tt.skipEnv, "1")
				if err := SpawnSync(board); err != nil {
					t.Fatalf("SpawnSync() = %v; want nil", err)
				}
				if _, err := os.Stat(fabriclayout.RunProcDir(hub)); !os.IsNotExist(err) {
					t.Errorf("os.Stat(%s) = %v; want no record directory, since no child was spawned", fabriclayout.RunProcDir(hub), err)
				}
				return
			}

			if tt.blocked {
				if err := os.MkdirAll(fabriclayout.HubScratchDir(hub), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(fabriclayout.RunProcDir(hub), nil, 0o644); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					var status syscall.WaitStatus
					_, _ = syscall.Wait4(-1, &status, 0, nil)
				})
				if err := SpawnSync(board); err != nil {
					t.Fatalf("SpawnSync() = %v; want nil", err)
				}
				if got := strings.Count(buf.String(), "the pusher is not registered"); got != 1 {
					t.Errorf("log = %q; want one registration warning", buf.String())
				}
				return
			}

			if err := SpawnSync(board); err != nil {
				t.Fatalf("SpawnSync() = %v; want nil", err)
			}
			ownerDir := filepath.Join(fabriclayout.RunProcDir(hub), runproc.HubOwner)
			records, err := filepath.Glob(filepath.Join(ownerDir, "*.json"))
			if err != nil {
				t.Fatal(err)
			}
			if len(records) != 1 {
				t.Fatalf("hub owner holds %d record files; want 1", len(records))
			}
			data, err := os.ReadFile(records[0])
			if err != nil {
				t.Fatal(err)
			}
			var rec runproc.Record
			if err := json.Unmarshal(data, &rec); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				var status syscall.WaitStatus
				_, _ = syscall.Wait4(rec.PID, &status, 0, nil)
			})
			if rec.Role != runproc.RoleSync || rec.PID <= 0 {
				t.Errorf("record = %+v; want role %q and a pid", rec, runproc.RoleSync)
			}
			wantArgs := []string{"loom", "pusher", "--worktree", board, "--board", "--round-window"}
			if len(rec.Argv) == 0 || !slices.Equal(rec.Argv[1:], wantArgs) {
				t.Errorf("record argv = %q; want %q after the binary", rec.Argv, wantArgs)
			}
			stderrPath := filepath.Join(fabriclayout.HubScratchDir(hub), "pusher", "board.stderr")
			var content []byte
			var readErr error
			written := pollkit.Until(10*time.Second, 5*time.Millisecond, func() bool {
				content, readErr = os.ReadFile(stderrPath)
				return strings.Contains(string(content), fabriclayout.PusherWorktreeFlag)
			})
			if !written {
				t.Errorf("stderr file = %q, %v; want the child's refusal of the pusher's flags", content, readErr)
			}
		})
	}
}
