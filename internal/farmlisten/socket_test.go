// socket_test.go drives a listener's unix socket with no farm connected.

package farmlisten_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// askedLease is what one RequestFarmLease call returned.
type askedLease struct {
	lease *gateslot.FarmLease
	err   error
}

// askLease requests a lease of one slot over socket and returns the outcome to come.
func askLease(ctx context.Context, socket string) <-chan askedLease {
	outcome := make(chan askedLease, 1)
	go func() {
		lease, err := gateslot.RequestFarmLease(ctx, socket, farmwire.LeaseRequest{Slots: 1, Tier: "unit"})
		outcome <- askedLease{lease, err}
	}()
	return outcome
}

// outcomeOf waits for what a call running aside returns.
func outcomeOf[T any](t *testing.T, outcome <-chan T) T {
	t.Helper()
	select {
	case got := <-outcome:
		return got
	case <-time.After(time.Minute):
		t.Fatal("the call never returned")
	}
	var none T
	return none
}

// requireRefusal fails the test unless err is a farm refusal that names every one of wants.
func requireRefusal(t *testing.T, err error, wants ...string) {
	t.Helper()
	var refusal *gateslot.FarmRefusal
	if !errors.As(err, &refusal) {
		t.Fatalf("error = %v; want a *gateslot.FarmRefusal", err)
	}
	for _, want := range wants {
		if !strings.Contains(refusal.Reason, want) {
			t.Errorf("Reason = %q; want it to name %q", refusal.Reason, want)
		}
	}
}

func TestSocket(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("ALeaseOfAnotherProtocolIsRefused", func(t *testing.T) {
		t.Parallel()
		paths := farmkit.ShortPaths(t)
		startOnFreePort(t, paths)
		conn, err := net.Dial("unix", paths.Socket)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })

		err = json.NewEncoder(conn).Encode(farmwire.SocketMessage{
			Kind: farmwire.FrameLeaseRequest, Protocol: 1, LeaseRequest: &farmwire.LeaseRequest{},
		})
		if err != nil {
			t.Fatal(err)
		}
		var message farmwire.SocketMessage
		if err := json.NewDecoder(conn).Decode(&message); err != nil {
			t.Fatal(err)
		}

		answer := message.LeaseAnswer
		if answer == nil || answer.Granted || !strings.Contains(answer.Refusal, "protocol 1") ||
			!strings.Contains(answer.Refusal, "protocol "+strconv.Itoa(farmwire.ProtocolVersion)) {
			t.Errorf("answer = %+v; want a refusal naming protocols 1 and %d", answer, farmwire.ProtocolVersion)
		}
	})

	t.Run("ALeaseWithNoFarmIsRefused", func(t *testing.T) {
		t.Parallel()
		paths := farmkit.ShortPaths(t)
		startOnFreePort(t, paths)

		got := outcomeOf(t, askLease(context.Background(), paths.Socket))

		requireRefusal(t, got.err, "no farm is connected")
	})

	t.Run("AChangedDrainFileBringsTheNextReadSooner", func(t *testing.T) {
		t.Parallel()
		paths := farmkit.ShortPaths(t)
		file := filepath.Join(t.TempDir(), "gate.yaml")
		var drain atomic.Bool
		fired := make(chan time.Time)
		close(fired)
		var waits atomic.Int64
		startOnFreePort(t, paths, func(opts *farmlisten.Options) {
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

	t.Run("ADeadListenersSocketFileIsReplaced", func(t *testing.T) {
		t.Parallel()
		paths := farmkit.ShortPaths(t)
		if err := os.MkdirAll(filepath.Dir(paths.Socket), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(paths.Socket, nil, 0o644); err != nil {
			t.Fatal(err)
		}

		startOnFreePort(t, paths)

		requireRefusal(t, outcomeOf(t, askLease(context.Background(), paths.Socket)).err, "no farm is connected")
		if runtime.GOOS == "windows" {
			return
		}
		if info, err := os.Stat(paths.Socket); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("stat of the socket = %v, %v; want mode 0600", info, err)
		}
	})
}
