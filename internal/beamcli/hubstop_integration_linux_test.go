// hubstop_integration_linux_test.go drives the hub stop over real processes that serve the whole hub.
// A second stop during a running one starts nothing.

package beamcli

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hibernateengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedcli"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/tenderengine"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
	"github.com/Knatte18/lymnet/farmlisten"
)

func TestHubStop_EndsEveryProcessThatServesTheHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// The listener binds unix sockets below the hub, so the hub's path stays short.
	h := hubforge.CopyHub(hubforge.WithShortTempDir(t), hubforge.Shape{Anchor: "."})
	farmOn := []yamlengine.KV{{Key: gateslot.FarmEnabledKey, Value: "true"}}
	if err := configengine.Set(fabricengine.ConfigDirs(h.Location), gateslot.ConfigSpec(), configengine.LayerDefault, farmOn); err != nil {
		t.Fatalf("turn the farm on: %v", err)
	}
	lym := lymbin.Build(t)
	scratch := fabriclayout.HubScratchDir(h.Path)
	board := fabriclayout.PusherFlags{Worktree: h.BoardDir(), Board: true}
	boardLock := fabriclayout.PusherStatePath(h.Path, board, ".lock")
	pair := fabriclayout.PusherFlags{Worktree: h.PrimeWorktree()}
	pairLock := fabriclayout.PusherStatePath(h.Path, pair, ".lock")
	relayLock := filepath.Join(scratch, lymdirs.SlackDirName, slackengine.RelayLockFileName)
	// A relay and a pusher of the real binary would call Slack and push, so a child of this test holds their locks.
	services := []struct {
		name, lockPath string
		cmd            *exec.Cmd
		// role and argv are the record the process's spawner keeps of it, empty for a process that keeps its own or none.
		role string
		argv []string
	}{
		{name: "the Slack relay", lockPath: relayLock, cmd: lockHolder(relayLock), role: runproc.RoleSlackRelay},
		{name: "the board's pusher", lockPath: boardLock, cmd: lockHolder(boardLock), role: runproc.RoleSync, argv: fabriclayout.PusherCommand(board)},
		{name: "a records pusher", lockPath: pairLock, cmd: lockHolder(pairLock), role: runproc.RolePush, argv: fabriclayout.PusherCommand(pair)},
		{name: "the creel daemon", lockPath: hubgeom.CreelLockPath(h.Path), cmd: execkit.Command(lym, "creel", "daemon", "--hub-path", h.Path)},
		{name: "the farm listener", lockPath: farmlisten.NewPaths(scratch).Lock, cmd: execkit.Command(lym, "gate", "farm", "listen")},
	}
	for _, service := range services {
		cmd := service.cmd
		cmd.Dir = h.PrimeWorktree()
		cmd.Env = append(cmd.Environ(), standalonestate.StateHomeEnv+"="+t.TempDir())
		proc.Detach(cmd)
		if err := cmd.Start(); err != nil {
			t.Fatalf("start %s: %v", service.name, err)
		}
		exited := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(exited)
		}()
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			<-exited
		})
		if service.role != "" {
			record := runproc.ChildRecord(cmd.Process.Pid, service.role, append([]string{lym}, service.argv...))
			if err := runproc.Register(fabriclayout.RunProcDir(h.Path), runproc.HubOwner, record); err != nil {
				t.Fatalf("register %s: %v", service.name, err)
			}
		}
		pollkit.WaitFor(t, time.Minute, 50*time.Millisecond, service.name+" to hold its lock", func() bool {
			held, err := lock.Held(service.lockPath)
			return err == nil && held
		})
	}

	running, acquired, err := acquireHubStopLock(h.Path)
	if err != nil || !acquired {
		t.Fatalf("acquireHubStopLock() = %v, %v; want the lock", acquired, err)
	}
	for _, args := range [][]string{{"stop", "--all"}, {"stop", "--all", "--" + stopDetachedFlag}} {
		var out bytes.Buffer
		clihelp.ExecuteIn(Command(), h.PrimeWorktree(), &out, args)
		result, _ := envelope.RequireOK(t, out.String()).Raw["result"].(map[string]any)
		if result["already_under_way"] == nil {
			t.Errorf("lym beam %v during a hub stop = %s; want it to say that one is under way", args, out.String())
		}
	}
	if err := running.Release(); err != nil {
		t.Fatalf("release the hub stop's lock: %v", err)
	}

	// The steps that reach tmux and the machine's sessions do nothing here; every other step is the real one.
	steps := hubStopStepsFor(context.Background(), h.Location, "", &stopProgress{show: func(string) {}})
	steps.pause = func() (hibernateengine.HubPause, error) { return hibernateengine.HubPause{}, nil }
	steps.worktrees = func() ([]*lymcwd.Location, []*lymcwd.Location, error) { return nil, nil, nil }
	steps.downSession = func(*lymcwd.Location) (reedcli.DownReport, error) { return reedcli.DownReport{}, nil }
	steps.beamDown = func(*lymcwd.Location) (orchcli.BeamDownReport, error) { return orchcli.BeamDownReport{}, nil }
	steps.reap = func() (tenderengine.ReapReport, error) { return tenderengine.ReapReport{}, nil }

	report := runHubStop(h.Location, steps)

	if len(report.Failures) != 0 {
		t.Errorf("runHubStop() failures = %q; want none", report.Failures)
	}
	for _, service := range services {
		if held, err := lock.Held(service.lockPath); err != nil || held {
			t.Errorf("Held() of the lock of %s after the stop = %v, %v; want the process ended", service.name, held, err)
		}
	}
}

// lockHolder returns the command of a child of this test binary that holds the lock at path until it is ended.
func lockHolder(path string) *exec.Cmd {
	cmd := execkit.Command(os.Args[0])
	cmd.Env = append(os.Environ(), holdLockEnv+"="+path)
	return cmd
}
