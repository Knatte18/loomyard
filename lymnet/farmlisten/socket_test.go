// socket_test.go drives a listener's unix socket with no farm connected.

package farmlisten_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmlisten"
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
