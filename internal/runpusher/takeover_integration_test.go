//go:build !windows

// takeover_integration_test.go drives a takeover of a pusher lock a real process holds, over the production seams.

package runpusher

import (
	"bufio"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLockOrTakeOver_EndsOnlyAStalledHolderProcess(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name string
		// recorded has the holder write its holder record.
		recorded bool
		// staleRecord writes a holder record naming the holder's pid under another start time.
		staleRecord bool
		// asPusher registers the holder under a pusher's command line, and otherwise under another process's.
		asPusher bool
		// stderrElsewhere discards the holder's standard error and leaves other text in the target's stderr file.
		stderrElsewhere bool
		// inProcess marks the recorded holder as a pusher run in a process hosting its pushers.
		inProcess bool
		wantTaken bool
		// wantDeclined is the reason a holder that was not ended leaves in the owed entry.
		wantDeclined string
	}{
		{name: "TheRecordedHolder", recorded: true, wantTaken: true},
		{name: "AHolderWhoseStderrGoesElsewhere", recorded: true, stderrElsewhere: true, wantTaken: true},
		{name: "AHolderThatRecordedNothing", asPusher: true, wantTaken: true},
		{name: "ABystanderAStaleRecordNames", staleRecord: true, wantDeclined: reasonHolderNotEnded},
		{name: "AHostOfItsPushers", recorded: true, asPusher: true, inProcess: true, wantDeclined: reasonHolderInProcess},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			hub := t.TempDir()
			target := heldTarget(hub)

			child := execkit.Command(os.Args[0])
			child.Env = append(os.Environ(), holdLockEnv+"="+hub)
			if tt.recorded {
				child.Env = append(child.Env, recordHolderEnv+"=1")
			}
			if err := os.MkdirAll(filepath.Dir(stderrPath(target)), 0o755); err != nil {
				t.Fatal(err)
			}
			stderr, err := os.OpenFile(stderrPath(target), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
			if err != nil {
				t.Fatalf("open the holder's stderr file: %v", err)
			}
			defer stderr.Close()
			if !tt.stderrElsewhere {
				child.Stderr = stderr
			}
			proc.Detach(child)
			stdin, err := child.StdinPipe()
			if err != nil {
				t.Fatalf("StdinPipe() = %v; want nil", err)
			}
			stdout, err := child.StdoutPipe()
			if err != nil {
				t.Fatalf("StdoutPipe() = %v; want nil", err)
			}
			if err := child.Start(); err != nil {
				t.Fatalf("start the holder: %v", err)
			}
			line, readErr := bufio.NewReader(stdout).ReadString('\n')
			exited := make(chan struct{})
			go func() {
				_ = child.Wait()
				close(exited)
			}()
			t.Cleanup(func() {
				_ = stdin.Close()
				<-exited
			})
			if line != lockHeldLine {
				t.Fatalf("holder printed %q, %v; want %q", line, readErr, lockHeldLine)
			}
			// Written once the holder has the lock, since taking it empties the file.
			if tt.stderrElsewhere {
				if _, err := stderr.WriteString("a line of another pusher\n"); err != nil {
					t.Fatalf("write to the stderr file: %v", err)
				}
			}

			argv := []string{"lym", "reed", "watchdog"}
			if tt.asPusher {
				argv = append([]string{"lym"}, pusherRequest(target).Args...)
			}
			record := runproc.ChildRecord(child.Process.Pid, runproc.RolePush, argv)
			if err := runproc.Register(fabriclayout.RunProcDir(hub), runproc.HubOwner, record); err != nil {
				t.Fatalf("Register() = %v; want nil", err)
			}
			if tt.staleRecord {
				path := holderPath(target)
				stale := holderRecord{PID: child.Process.Pid, StartTime: "0"}
				if err := state.WriteJSON(path, path+pusherLockSuffix, stale); err != nil {
					t.Fatalf("write the stale holder record: %v", err)
				}
			}
			if tt.inProcess {
				path := holderPath(target)
				err := state.UpdateJSON(path, path+pusherLockSuffix, func(record holderRecord, _ bool) (holderRecord, error) {
					record.InProcess = true
					return record, nil
				})
				if err != nil {
					t.Fatalf("mark the holder record in process: %v", err)
				}
			}
			err = pushledger.Update(hub, ledgerKey(target), func(pushledger.Entry, bool) (pushledger.Entry, bool, error) {
				return pushledger.Entry{FirstOwed: time.Now()}, true, nil
			})
			if err != nil {
				t.Fatalf("seed the ledger entry: %v", err)
			}
			deps := NewDeps(t.Context(), target, fabricengine.PushTiming{})
			// Two hours on, the entry and every record written above are past the grace.
			deps.Now = func() time.Time { return time.Now().Add(2 * time.Hour) }

			release, acquired, err := lockOrTakeOver(deps)

			if err != nil || acquired != tt.wantTaken {
				t.Fatalf("lockOrTakeOver() = _, %v, %v; want acquired %v", acquired, err, tt.wantTaken)
			}
			if tt.wantTaken {
				release()
				select {
				case <-exited:
				case <-time.After(time.Minute):
					t.Error("the holder still runs after the takeover")
				}
				stacks, err := os.ReadFile(stalledStderrPath(target))
				if tt.stderrElsewhere {
					if !errors.Is(err, fs.ErrNotExist) {
						t.Errorf("kept stderr = %q, %v; want no kept file", stacks, err)
					}
					return
				}
				if err != nil || !strings.Contains(string(stacks), "SIGQUIT: quit") || !strings.Contains(string(stacks), ".holdPusherLock(") {
					t.Errorf("kept stderr = %q, %v; want the holder's goroutine stacks", stacks, err)
				}
				return
			}
			select {
			case <-exited:
				t.Error("a process that is no holder was ended")
			default:
			}
			entry, _, err := pushledger.Read(hub, ledgerKey(target))
			if err != nil || entry.Declined != tt.wantDeclined || entry.TakeoverFailedAt.IsZero() {
				t.Errorf("ledger entry = %+v, %v; want the failed takeover recorded", entry, err)
			}
		})
	}
}
