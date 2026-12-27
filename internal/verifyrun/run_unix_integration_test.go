//go:build !windows

// run_unix_integration_test.go holds the verify-run tests that rest on POSIX process groups and signals.

package verifyrun

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// expiringContext is a context whose deadline passes when expire is called, reporting context.DeadlineExceeded after it.
// It lets a test expire the context on an event instead of after a fixed time.
type expiringContext struct {
	context.Context
	done chan struct{}
	once sync.Once
}

// newExpiringContext returns a context that has not expired.
func newExpiringContext() *expiringContext {
	return &expiringContext{Context: context.Background(), done: make(chan struct{})}
}

// Done implements context.Context; the channel closes when expire is called.
func (c *expiringContext) Done() <-chan struct{} {
	return c.done
}

// Err implements context.Context; it returns context.DeadlineExceeded after expire is called, and nil before.
func (c *expiringContext) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

// expire passes the context's deadline; calls after the first change nothing.
func (c *expiringContext) expire() {
	c.once.Do(func() { close(c.done) })
}

func TestRun_ExpiryKillsBackgroundedDescendant(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name string
		trap string
		// delay is how long after the SIGTERM the SIGKILL goes out.
		// run may return right after the SIGKILL, so a descendant that must be gone by then gets time to exit first.
		delay            time.Duration
		wantMarker       bool
		wantGoneOnReturn bool
	}{
		{"a descendant exiting on SIGTERM is gone when run returns", `trap "echo term > $MARKER; exit 0" TERM`, time.Minute, true, true},
		{"a descendant ignoring SIGTERM is killed after the delay", `trap "" TERM`, 200 * time.Millisecond, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			pidFile := filepath.Join(dir, "descendant.pid")
			marker := filepath.Join(dir, "term.marker")
			// The backgrounded descendant holds the output pipe.
			command := "sh -c '" + tt.trap + "; sleep 60 & echo $$ > " + pidFile + "; wait' & wait"
			ctx := newExpiringContext()
			defer ctx.expire()
			expired := make(chan time.Time, 1)
			go func() {
				// The expiry fires after the bound too, so a missing pid file fails the test below and does not hang it.
				for until := time.Now().Add(10 * time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
					if _, err := os.Stat(pidFile); err == nil {
						break
					}
				}
				expired <- time.Now()
				ctx.expire()
			}()

			code, err := run(ctx, command, dir, append(os.Environ(), "MARKER="+marker), &bytes.Buffer{}, tt.delay)
			returned := time.Now()
			if !errors.Is(err, context.DeadlineExceeded) || code != -1 {
				t.Fatalf("run = (%d, %v); want (-1, context.DeadlineExceeded)", code, err)
			}
			if elapsed := returned.Sub(<-expired); !tt.wantGoneOnReturn && elapsed < tt.delay {
				t.Errorf("run took %s after the expiry; want at least the wait delay %s", elapsed, tt.delay)
			}

			pid := waitForPidFile(t, pidFile)
			deadline := time.Now().Add(5 * time.Second)
			for !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
				if tt.wantGoneOnReturn || time.Now().After(deadline) {
					_ = syscall.Kill(pid, syscall.SIGKILL)
					t.Fatalf("descendant %d still alive after run returned", pid)
				}
				time.Sleep(20 * time.Millisecond)
			}
			_, markerErr := os.Stat(marker)
			if tt.wantMarker != (markerErr == nil) {
				t.Errorf("trap marker present = %v; want %v", markerErr == nil, tt.wantMarker)
			}
		})
	}
}
