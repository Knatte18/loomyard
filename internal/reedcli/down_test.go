// down_test.go pins the wait `reed down` makes for the hub's watchdog lock.
// The lock is real and the clock is fake, so no test waits out the production bound.

package reedcli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// It captures the process-global logger, so it is not parallel.
func TestDownCmd_WaitsForTheWatchdogOnlyWhenItEndedTheServer(t *testing.T) {
	tiergate.Require(t, 0)
	const releaseAfter = 200 * time.Millisecond
	tests := []struct {
		name string
		down reedengine.DownResult
		// downErr is what Down returns.
		downErr error
		// noScratchDir leaves the hub without the directory the lock lies in.
		noScratchDir bool
		// held has the lock held when the down starts, and released has its holder release it after releaseAfter.
		held, released bool
		wantErr        string
		// wantWait is how long the down waits, give or take one attempt at the lock.
		wantWait  time.Duration
		wantWarns int
		// endErr is what the pre-step seam returns, and ended what it answers.
		endErr error
		ended  []runproc.Ended
		// wantEnded is the expected ended_processes, empty when nil;
		// a refusing seam leaves Down uncalled, others call it once.
		wantEnded []any
	}{
		{
			name: "ended the server, lock free",
			down: reedengine.DownResult{Session: "alpha", EndedServer: true},
		},
		{
			name:         "ended the server, no scratch directory",
			down:         reedengine.DownResult{Session: "alpha", EndedServer: true},
			noScratchDir: true,
		},
		{
			name:     "ended the server, lock held then released",
			down:     reedengine.DownResult{Session: "alpha", EndedServer: true},
			held:     true,
			released: true,
			wantWait: releaseAfter,
		},
		{
			name:      "ended the server, lock always held",
			down:      reedengine.DownResult{Session: "alpha", EndedServer: true},
			held:      true,
			wantWait:  10 * time.Second,
			wantWarns: 1,
		},
		{
			name: "left a sibling",
			down: reedengine.DownResult{Session: "alpha"},
			held: true,
		},
		{
			name:    "Down error",
			downErr: errors.New("tmux unavailable"),
			held:    true,
			wantErr: "tmux unavailable",
		},
		{
			name:    "refusing seam leaves the session up",
			down:    reedengine.DownResult{Session: "alpha", EndedServer: true},
			held:    true,
			endErr:  errors.New("the run is running and unpaused"),
			wantErr: "the run is running and unpaused",
		},
		{
			name:  "seam ended two processes",
			down:  reedengine.DownResult{Session: "alpha"},
			ended: []runproc.Ended{{PID: 11, Role: runproc.RoleDriver}, {PID: 12, Role: runproc.RoleBatten}},
			wantEnded: []any{
				map[string]any{"pid": float64(11), "role": runproc.RoleDriver},
				map[string]any{"pid": float64(12), "role": runproc.RoleBatten},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := logcapture.Capture(t)
			hub := t.TempDir()
			scratch := fabriclayout.HubScratchDir(hub)
			if !tt.noScratchDir {
				if err := os.MkdirAll(scratch, 0o755); err != nil {
					t.Fatalf("mkdir scratch: %v", err)
				}
			}
			lockPath := filepath.Join(scratch, WatchdogLockFileName)

			strands := &fakeStrandOps{down: tt.down, downErr: tt.downErr}
			c := &reedCLI{
				strands: strands,
				endProcesses: func(context.Context) ([]runproc.Ended, error) {
					return tt.ended, tt.endErr
				},
				hubPath: hub,
			}
			var out bytes.Buffer
			synctest.Test(t, func(t *testing.T) {
				if tt.held {
					watchdog, err := lock.AcquireWriteLock(lockPath)
					if err != nil {
						t.Fatalf("AcquireWriteLock() = %v", err)
					}
					if tt.released {
						time.AfterFunc(releaseAfter, func() { _ = watchdog.Release() })
					} else {
						defer watchdog.Release()
					}
				}
				cmd := c.downCmd()
				cmd.SetOut(&out)
				started := time.Now()
				if err := cmd.Execute(); err != nil {
					t.Fatalf("Execute: %v", err)
				}
				const attempt = 50 * time.Millisecond
				if waited := time.Since(started); waited < tt.wantWait || waited > tt.wantWait+attempt {
					t.Errorf("down waited %v, want %v", waited, tt.wantWait)
				}
			})

			if tt.wantErr != "" {
				envelope.RequireErr(t, out.String(), tt.wantErr)
			} else {
				env := envelope.RequireOK(t, out.String())
				if env.Raw["session"] != tt.down.Session {
					t.Errorf("envelope session = %v, want %q", env.Raw["session"], tt.down.Session)
				}
				wantEnded := tt.wantEnded
				if wantEnded == nil {
					wantEnded = []any{}
				}
				if got := env.Raw["ended_processes"]; !reflect.DeepEqual(got, wantEnded) {
					t.Errorf("ended_processes = %#v, want %#v", got, wantEnded)
				}
			}
			wantDownCalls := 1
			if tt.endErr != nil {
				wantDownCalls = 0
			}
			if strands.downCalls != wantDownCalls {
				t.Errorf("Down calls = %d, want %d", strands.downCalls, wantDownCalls)
			}
			warns := strings.Count(logs.String(), "gave up waiting for the watchdog")
			if warns != tt.wantWarns {
				t.Errorf("Warn lines = %d, want %d; log = %q", warns, tt.wantWarns, logs.String())
			}
			if tt.wantWarns > 0 && (!strings.Contains(logs.String(), hub) || !strings.Contains(logs.String(), lockPath)) {
				t.Errorf("Warn = %q, want it to name hub %q and lock path %q", logs.String(), hub, lockPath)
			}
			if held, err := lock.Held(lockPath); err != nil || held {
				t.Errorf("Held() after the down = %v, %v; want the down to keep no lock", held, err)
			}
		})
	}
}
