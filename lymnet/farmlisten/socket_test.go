// socket_test.go drives a listener's unix socket with no farm connected.

package farmlisten_test

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// requireRefusal fails the test unless err is a farm refusal that names every one of wants.
func requireRefusal(t *testing.T, err error, wants ...string) {
	t.Helper()
	reason := farmkit.RefusalReason(err)
	if reason == "" {
		t.Fatalf("error = %v; want a *farmlisten.FarmRefusal", err)
	}
	for _, want := range wants {
		if !strings.Contains(reason, want) {
			t.Errorf("Reason = %q; want it to name %q", reason, want)
		}
	}
}

func TestSocket(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	t.Run("ALeaseWithNoFarmIsRefused", func(t *testing.T) {
		t.Parallel()
		paths := farmkit.ShortPaths(t)
		listen(t, paths)

		got := outcomeOf(t, askLease(context.Background(), paths.Socket))

		requireRefusal(t, got.Err, "no farm is connected")
	})

	t.Run("AHoldRefusesNewRunsAndAnswersOnceTheActiveOnesEnded", func(t *testing.T) {
		t.Parallel()
		paths := listening(t)
		serveRuns(connectFarm(t, paths.Farms, "septim", 1))
		waitState(t, paths, func(s farmlisten.State) bool { return len(s.Farms) == 1 })
		granted := outcomeOf(t, askLease(context.Background(), paths.Socket))
		if granted.Err != nil {
			t.Fatalf("RequestFarmLease() error = %v", granted.Err)
		}
		t.Cleanup(func() { granted.Lease.Release() })
		request := farmwire.RunRequest{
			Tier: "unit", Commands: []farmwire.TierCommand{{Line: "true", Dir: granted.Lease.Answer().Tree}},
			TimeoutSeconds: 600, GraceSeconds: 5, PipeWaitDelay: 5 * time.Second,
		}
		run := func(tree func(io.Writer) error) error {
			_, _, err := granted.Lease.Run(context.Background(), request, tree, io.Discard)
			return err
		}
		treeEnds, ran := make(chan struct{}), make(chan error, 1)
		go func() { ran <- run(func(io.Writer) error { <-treeEnds; return nil }) }()
		waitState(t, paths, func(s farmlisten.State) bool { return s.ActiveRuns == 1 })

		held := make(chan func(), 1)
		go func() {
			resume, err := farmlisten.HoldRuns(t.Context(), paths, time.Minute)
			if err != nil {
				t.Errorf("HoldRuns() error = %v", err)
				resume = func() {}
			}
			held <- resume
		}()
		// A lease asked before the hold is in is still granted.
		leaseRefusal := func() string {
			got := outcomeOf(t, askLease(context.Background(), paths.Socket))
			if got.Err == nil {
				got.Lease.Release()
			}
			return farmkit.RefusalReason(got.Err)
		}
		waitState(t, paths, func(farmlisten.State) bool { return strings.Contains(leaseRefusal(), "restarts") })
		select {
		case <-held:
			t.Fatal("HoldRuns() returned while a run was active")
		default:
		}

		close(treeEnds)
		if err := outcomeOf(t, ran); err != nil {
			t.Errorf("Run() of the run asked before the hold: error = %v; want it to go on", err)
		}
		resume := outcomeOf(t, held)
		requireRefusal(t, run(func(io.Writer) error { return nil }), "restarts")
		resume()
		waitState(t, paths, func(farmlisten.State) bool { return leaseRefusal() == "" })
	})

	t.Run("AHoldOnAListenerThatNeverAnswersEndsByItsRecord", func(t *testing.T) {
		t.Parallel()
		paths := farmkit.ShortPaths(t)
		// A stopped listener still holds its lock and has left a record.
		_, stop := listen(t, paths)
		stop()
		lock, free, err := filelock.TryAcquire(paths.Lock)
		if err != nil || !free {
			t.Fatalf("TryAcquire() of the listener lock = %v, %v; want it free", free, err)
		}
		t.Cleanup(func() { _ = lock.Release() })
		// The kernel completes the connection, and no process ever reads it, as with a stopped listener.
		silent, err := net.Listen("unix", paths.Socket)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { silent.Close() })

		held := make(chan error, 1)
		go func() {
			_, err := farmlisten.HoldRuns(t.Context(), paths, time.Millisecond)
			held <- err
		}()

		if err := outcomeOf(t, held); err != nil {
			t.Errorf("HoldRuns() error = %v; want nil, since the record counts no active run", err)
		}
	})

	t.Run("AChangedDrainFileBringsTheNextReadSooner", func(t *testing.T) {
		t.Parallel()
		paths := farmkit.ShortPaths(t)
		file := filepath.Join(t.TempDir(), "gate.yaml")
		var drain atomic.Bool
		fired := make(chan time.Time)
		close(fired)
		var waits atomic.Int64
		listen(t, paths, func(opts *farmlisten.Options) {
			opts.Draining = func() (bool, string) { return drain.Load(), "the file changed" }
			opts.DrainFiles = []string{file}
			// Each turn of the drain wait asks for a floor and then a period: every floor is over at once, and no period is.
			opts.DrainAfter = func(time.Duration) <-chan time.Time {
				if waits.Add(1)%2 == 1 {
					return fired
				}
				return nil
			}
		})

		drain.Store(true)

		waitState(t, paths, func(s farmlisten.State) bool {
			if s.Draining {
				return true
			}
			// Written anew at every look, since the watch may start after the first write.
			if err := os.WriteFile(file, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			return false
		})
	})

	t.Run("ADeadListenersSocketFilesAreReplaced", func(t *testing.T) {
		t.Parallel()
		paths := farmkit.ShortPaths(t)
		if err := os.MkdirAll(filepath.Dir(paths.Socket), 0o700); err != nil {
			t.Fatal(err)
		}
		sockets := []string{paths.Socket, string(paths.Farms)}
		for _, socket := range sockets {
			if err := os.WriteFile(socket, nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}

		listen(t, paths)

		requireRefusal(t, outcomeOf(t, askLease(context.Background(), paths.Socket)).Err, "no farm is connected")
		if runtime.GOOS == "windows" {
			return
		}
		for _, socket := range sockets {
			if info, err := os.Stat(socket); err != nil || info.Mode().Perm() != 0o600 {
				t.Errorf("stat of the socket %s = %v, %v; want mode 0600", socket, info, err)
			}
		}
	})
}
