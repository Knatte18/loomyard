// overlay_test.go pins ListSessions' parsing half and the argv it sends against TmuxCmd's execHook seam.
// No live tmux server runs.
// It drives the answers a real tmux cannot be made to give: an unrelated failure and a listing with stray whitespace.
// It also pins the exact kill-session call of the reap seam and the exec seam's EAGAIN retry.
// The answers a real tmux gives to these calls are proven by overlay_integration_test.go.

package reedengine

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestListSessions(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name    string
		out     string
		hookErr error
		want    []string
		wantErr bool
		// wantNoServer is whether IsNoServer admits the error.
		wantNoServer bool
	}{
		{
			name:    "unrelated tmux failure",
			hookErr: errors.New("error connecting to /tmp/tmux-1000/lym-hub (Permission denied)"),
			wantErr: true,
		},
		{
			name: "trailing whitespace and trailing newline",
			out:  "alpha  \n  beta\n\n",
			want: []string{"alpha", "beta"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// listSessionsVia runs ListSessions' parsing half through TmuxCmd's execHook seam.
			// No real server is needed.
			cmd := TmuxCmd{tmuxPath: "tmux", socket: "test-socket"}
			fake := installFakeTmuxOn(t, &cmd)
			fake.answer("list-sessions", tt.out, tt.hookErr)

			got, err := listSessionsVia(cmd)
			if seq := fake.Sequence(); len(seq) != 1 || seq[0] != "list-sessions" {
				t.Fatalf("tmux calls = %v, want exactly one list-sessions", seq)
			}
			if captured := fake.CapturedFor("list-sessions"); !captured[0] {
				t.Fatalf("list-sessions called with capture=false, want true (list-sessions always captures)")
			}
			wantArgv := []string{"list-sessions", "-f", "#{||:#{!=:#{@lym_tmux_conf_claimed},sourced},#{@lym_reed_session}}", "-F", "#{session_name}"}
			if runtime.GOOS == "windows" {
				wantArgv = []string{"list-sessions", "-F", "#{session_name}"}
			}
			if gotArgv := fake.LastArgv("list-sessions"); !slices.Equal(gotArgv, wantArgv) {
				t.Fatalf("list-sessions argv = %q, want %q", gotArgv, wantArgv)
			}
			if tt.wantErr {
				if err == nil {
					t.Fatalf("listSessionsVia() error = nil, want non-nil")
				}
				if got := IsNoServer(err); got != tt.wantNoServer {
					t.Errorf("IsNoServer(%v) = %v; want %v", err, got, tt.wantNoServer)
				}
				return
			}
			if err != nil {
				t.Fatalf("listSessionsVia() unexpected error: %v", err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("listSessionsVia() = %v; want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("listSessionsVia()[%d] = %q; want %q", i, got[i], tt.want[i])
				}
			}
		})
	}

	// Both halves of the filter split are pinned on every host: the reed-session filter off Windows, none on Windows.
	argvRows := []struct {
		name string
		goos string
		want []string
	}{
		{"argv on linux filters to reed sessions", "linux", []string{"list-sessions", "-f", "#{||:#{!=:#{@lym_tmux_conf_claimed},sourced},#{@lym_reed_session}}", "-F", "#{session_name}"}},
		{"argv on windows lists every session", "windows", []string{"list-sessions", "-F", "#{session_name}"}},
	}
	for _, tt := range argvRows {
		t.Run(tt.name, func(t *testing.T) {
			if got := listSessionsArgv(tt.goos, "#{session_name}"); !slices.Equal(got, tt.want) {
				t.Errorf("listSessionsArgv(%q) = %q, want %q", tt.goos, got, tt.want)
			}
		})
	}
}

//testtiming:keep pins the exact kill-session argv with the exact-match target and that it runs uncaptured; its covering tests run this code without asserting it
func TestReapSessionKill(t *testing.T) {
	tiergate.Require(t, 0)
	cmd := TmuxCmd{tmuxPath: "tmux", socket: "test-socket"}
	fake := installFakeTmuxOn(t, &cmd)

	if err := reapSessionKill(cmd, "myworktree"); err != nil {
		t.Fatalf("reapSessionKill() unexpected error: %v", err)
	}
	calls := fake.Calls()
	if len(calls) != 1 {
		t.Fatalf("reapSessionKill() made %d tmux calls; want 1: %v", len(calls), calls)
	}
	if fake.CapturedFor("kill-session")[0] {
		t.Errorf("reapSessionKill() routed through output (capture=true); want run (capture=false)")
	}
	gotArgs := calls[0]
	want := []string{"kill-session", "-t", "=myworktree"}
	if len(gotArgs) != len(want) {
		t.Fatalf("reapSessionKill() args = %v; want %v", gotArgs, want)
	}
	for i := range want {
		if gotArgs[i] != want[i] {
			t.Errorf("reapSessionKill() args[%d] = %q; want %q", i, gotArgs[i], want[i])
		}
	}
}

// TestTmuxExecRetriesEAGAIN pins the exec seam's retry.
// A tmux the host could not start for EAGAIN is tried again after a doubling wait, up to execAgainAttempts tries.
// Any other failure, a tmux that ran and exited nonzero included, is returned at once.
func TestTmuxExecRetriesEAGAIN(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	forkAgain := &os.PathError{Op: "fork/exec", Path: "/usr/bin/tmux", Err: syscall.EAGAIN}
	exited := errors.New("exit status 1: can't find pane: %9")
	tests := []struct {
		name string
		// failures are the errors the first calls return, in order; every later call succeeds.
		failures   []error
		wantCalls  int
		wantErr    error
		wantPauses []time.Duration
	}{
		{"succeeds at once", nil, 1, nil, nil},
		{"EAGAIN then success", []error{forkAgain, forkAgain}, 3, nil, []time.Duration{execAgainFirstDelay, 2 * execAgainFirstDelay}},
		{"EAGAIN on every attempt", []error{forkAgain, forkAgain, forkAgain, forkAgain, forkAgain}, execAgainAttempts, forkAgain, []time.Duration{execAgainFirstDelay, 2 * execAgainFirstDelay, 4 * execAgainFirstDelay}},
		{"nonzero exit is not retried", []error{exited}, 1, exited, nil},
	}
	for _, tt := range tests {
		for _, capture := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/capture=%v", tt.name, capture), func(t *testing.T) {
				t.Parallel()
				cmd := TmuxCmd{tmuxPath: "tmux", socket: "test-socket"}
				var pauses []time.Duration
				cmd.pause = func(d time.Duration) { pauses = append(pauses, d) }
				fake := installFakeTmuxOn(t, &cmd)
				calls := 0
				fake.answerFunc("kill-pane", func([]string) (string, error) {
					calls++
					if calls <= len(tt.failures) {
						return "", tt.failures[calls-1]
					}
					return "", nil
				})

				var err error
				if capture {
					_, err = cmd.output("kill-pane", "-t", "%9")
				} else {
					err = cmd.run("kill-pane", "-t", "%9")
				}
				if !errors.Is(err, tt.wantErr) {
					t.Errorf("tmux kill-pane error = %v; want %v", err, tt.wantErr)
				}
				if calls != tt.wantCalls {
					t.Errorf("tmux kill-pane calls = %d; want %d", calls, tt.wantCalls)
				}
				if !slices.Equal(pauses, tt.wantPauses) {
					t.Errorf("pauses = %v; want %v", pauses, tt.wantPauses)
				}
			})
		}
	}

	// This pins the hook seam only.
	// The real exec path rebuilds its reader per attempt, and a test cannot make a real fork fail with EAGAIN.
	t.Run("runStdin hands a retry the same stdin", func(t *testing.T) {
		t.Parallel()
		wantStdin := []byte("pasted text")
		var seen [][]byte
		cmd := TmuxCmd{tmuxPath: "tmux", socket: "test-socket"}
		cmd.pause = func(time.Duration) {}
		cmd.execHook = func(_ bool, stdin []byte, _ ...string) (string, error) {
			seen = append(seen, stdin)
			if len(seen) == 1 {
				return "", forkAgain
			}
			return "", nil
		}
		if err := cmd.runStdin(wantStdin, "load-buffer", "-"); err != nil {
			t.Fatalf("runStdin() error = %v; want nil", err)
		}
		if len(seen) != 2 {
			t.Fatalf("exec calls = %d; want 2", len(seen))
		}
		for i, got := range seen {
			if !slices.Equal(got, wantStdin) {
				t.Errorf("stdin of call %d = %q; want %q", i+1, got, wantStdin)
			}
		}
	})
}
