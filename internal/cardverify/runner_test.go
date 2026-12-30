// runner_test.go exercises Runner against real shell lines and a temp gate-slot pool.

package cardverify

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/tentrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// newPool returns a gate-slot pool in a temporary directory, with its limits given by limits.
func newPool(t *testing.T, limits func() (gateslot.Limits, error)) *gateslot.Pool {
	t.Helper()
	return &gateslot.Pool{Dir: filepath.Join(t.TempDir(), "gate"), Limits: limits, Poll: 10 * time.Millisecond}
}

// TestRunner does not call t.Parallel, because t.Setenv forbids it in the test and its ancestors.
// The subtests that call t.Setenv run first, in order, and the parallel ones resume after.
func TestRunner(t *testing.T) {
	tiergate.Require(t, 1)
	t.Run("a stale prebuilt-lym variable never reaches a line", func(t *testing.T) {
		t.Setenv(gateslot.PrebuiltLymEnv, "/stale/lym")
		runner := Runner{Worktree: t.TempDir()}
		if got := runner.RunLine(context.Background(), `test -z "$`+gateslot.PrebuiltLymEnv+`"`, io.Discard); got != "" {
			t.Fatalf("RunLine() = %q; want a pass", got)
		}
	})

	t.Run("the strand name and the session's own PATH entry never reach a line", func(t *testing.T) {
		t.Setenv(agentname.StrandNameEnv, "sh:slug:implementer")
		t.Setenv("PATH", "/home/user/.claude/rm-guard/0123abcd"+string(os.PathListSeparator)+os.Getenv("PATH"))
		const line = `test -z "$` + agentname.StrandNameEnv + `" && case "$PATH" in *rm-guard*) exit 1;; esac`
		pool := newPool(t, func() (gateslot.Limits, error) { return gateslot.Limits{Slots: 1}, nil })
		for name, runner := range map[string]Runner{"unslotted": {Worktree: t.TempDir()}, "slot-held": {Worktree: t.TempDir(), Slots: pool}} {
			if got := runner.RunLine(context.Background(), line, io.Discard); got != "" {
				t.Errorf("RunLine(%s) = %q; want a pass", name, got)
			}
		}
	})

	t.Run("a gate call takes no slot and no runner timeout bounds it", func(t *testing.T) {
		stubDir := t.TempDir()
		stub := "#!/bin/sh\nsleep 1\nexit 0\n"
		if err := os.WriteFile(filepath.Join(stubDir, "lym"), []byte(stub), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", stubDir+string(os.PathListSeparator)+os.Getenv("PATH"))
		pool := newPool(t, func() (gateslot.Limits, error) { return gateslot.Limits{}, errors.New("a gate call reads no limits") })
		runner := Runner{Worktree: t.TempDir(), Slots: pool, Timeout: 200 * time.Millisecond}

		if got := runner.RunLine(context.Background(), "lym gate test --wait ./x", io.Discard); got != "" {
			t.Errorf("RunLine(gate call) = %q; want a pass", got)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		if got := runner.RunLine(ctx, "lym gate test --wait ./x", io.Discard); got != "stopped at the caller's deadline" {
			t.Errorf("RunLine(gate call past the caller's deadline) = %q; want the caller's deadline named", got)
		}
		if got := runner.RunLine(context.Background(), "lym gate test ./x", io.Discard); !strings.Contains(got, "could not acquire a gate slot") {
			t.Errorf("RunLine(gate call without --wait) = %q; want it slot-held", got)
		}
	})

	t.Run("unslotted lines", func(t *testing.T) {
		t.Parallel()
		missing := filepath.Join(t.TempDir(), "nope")
		tests := []struct {
			name     string
			worktree string
			tent     *tentrun.Tent
			timeout  time.Duration
			line     string
			want     func(got string) bool
			wantDesc string
		}{
			{
				name:     "a passing line gives no failure",
				line:     "true",
				want:     func(got string) bool { return got == "" },
				wantDesc: "a pass",
			},
			{
				name:     "a non-zero line gives its exit code",
				line:     "exit 3",
				want:     func(got string) bool { return got == "exited 3" },
				wantDesc: `"exited 3"`,
			},
			{
				name:     "a line past the timeout is named",
				timeout:  200 * time.Millisecond,
				line:     "sleep 5",
				want:     func(got string) bool { return got == "timed out after 200ms" },
				wantDesc: `"timed out after 200ms"`,
			},
			{
				name:     "a missing worktree fails the line",
				worktree: missing,
				line:     "true",
				want:     func(got string) bool { return got != "" },
				wantDesc: "a failure",
			},
			{
				name: "a line that gets no tent never runs",
				tent: &tentrun.Tent{Dir: t.TempDir(), Command: func(context.Context, []string) ([]string, error) { return nil, errors.New("the camp is down") }},
				line: "true",
				want: func(got string) bool {
					return strings.HasPrefix(got, "did not run") && strings.Contains(got, "the camp is down")
				},
				wantDesc: "a line that did not run, with the cause",
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				worktree := tt.worktree
				if worktree == "" {
					worktree = t.TempDir()
				}
				runner := Runner{Worktree: worktree, Tent: tt.tent, Timeout: tt.timeout}
				if got := runner.RunLine(context.Background(), tt.line, io.Discard); !tt.want(got) {
					t.Errorf("RunLine() = %q; want %s", got, tt.wantDesc)
				}
			})
		}
	})

	t.Run("slot-held lines", func(t *testing.T) {
		t.Parallel()

		const requireHolderVars = `test -n "$` + gateslot.InheritEnv + `" && case "$GOFLAGS" in *"-p=6 -trimpath"*) true;; *) exit 9;; esac`
		tests := []struct {
			name        string
			limits      func() (gateslot.Limits, error)
			command     string
			timeout     time.Duration
			wantFailure string
		}{
			{
				name:    "the line sees its slot, the pool's tier0 parallel and -trimpath through HolderEnv",
				limits:  func() (gateslot.Limits, error) { return gateslot.Limits{Slots: 1, Tier0Parallel: 6}, nil },
				command: requireHolderVars,
			},
			{
				name:        "a line past the timeout once its slot is held is named",
				limits:      func() (gateslot.Limits, error) { return gateslot.Limits{Slots: 1}, nil },
				command:     "sleep 5",
				timeout:     200 * time.Millisecond,
				wantFailure: "timed out after 200ms",
			},
			{
				name:        "unusable limits are a failing line naming the cause",
				limits:      func() (gateslot.Limits, error) { return gateslot.Limits{}, errors.New("gate.yaml is unreadable") },
				command:     "true",
				wantFailure: "could not acquire a gate slot: read gate limits: gate.yaml is unreadable",
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				pool := newPool(t, tt.limits)
				waitDir := filepath.Join(t.TempDir(), "wait")
				runner := Runner{Worktree: t.TempDir(), Slots: pool, WaitDir: waitDir, Timeout: tt.timeout}

				if got := runner.RunLine(context.Background(), tt.command, io.Discard); got != tt.wantFailure {
					t.Errorf("RunLine() = %q; want %q", got, tt.wantFailure)
				}
				if entries, err := os.ReadDir(waitDir); err != nil || len(entries) != 0 {
					t.Errorf("wait directory = (%v, %v); want it to hold no record once the run returns", entries, err)
				}
				if holders, err := pool.Holders(); err != nil || len(holders) != 0 {
					t.Errorf("Holders() = (%v, %v); want the slot released", holders, err)
				}
			})
		}
	})

	t.Run("context, phase and process tree", func(t *testing.T) {
		t.Parallel()

		oneSlot := func() (gateslot.Limits, error) { return gateslot.Limits{Slots: 1}, nil }

		t.Run("a context cancelled in the slot wait fails the line and leaves the slot to its holder", func(t *testing.T) {
			t.Parallel()
			pool := newPool(t, oneSlot)
			held, err := pool.Acquire(context.Background(), gateslot.Holder{Worktree: t.TempDir(), Site: "test holder"})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = held.Release() })
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()

			got := Runner{Worktree: t.TempDir(), Slots: pool}.RunLine(ctx, "true", io.Discard)

			if !strings.Contains(got, "could not acquire a gate slot") {
				t.Errorf("RunLine() = %q; want a could not acquire a gate slot failure", got)
			}
			if holders, err := pool.Holders(); err != nil || len(holders) != 1 {
				t.Errorf("Holders() = (%v, %v); want the test's holder alone", holders, err)
			}
		})

		t.Run("a context cancelled while the line runs ends its process group", func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			pidFile := filepath.Join(dir, "sleeper.pid")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go func() {
				waitForPID(t, pidFile)
				cancel()
			}()

			// The sleeper outlasts the minute the test allows, so a line that waits on it fails however loaded the machine.
			start := time.Now()
			got := Runner{Worktree: dir}.RunLine(ctx, "sleep 300 & echo $! > "+pidFile+"; wait", io.Discard)

			if got == "" {
				t.Error("RunLine() passed; want a failure for the cancelled line")
			}
			if elapsed := time.Since(start); elapsed > time.Minute {
				t.Errorf("RunLine took %s; want it back after the cancel, not after the sleeper ends", elapsed)
			}
			waitUntilGone(t, waitForPID(t, pidFile))
		})

		t.Run("Phase reports the slot wait before the run for a slot-held line and the run alone otherwise", func(t *testing.T) {
			t.Parallel()
			tests := []struct {
				name  string
				slots *gateslot.Pool
				want  []bool
			}{
				{"slot-held", newPool(t, oneSlot), []bool{true, false}},
				{"unslotted", nil, []bool{false}},
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					t.Parallel()
					var seen []bool
					runner := Runner{Worktree: t.TempDir(), Slots: tt.slots, Phase: func(slotWait bool) { seen = append(seen, slotWait) }}
					if got := runner.RunLine(context.Background(), "true", io.Discard); got != "" {
						t.Fatalf("RunLine() = %q; want a pass", got)
					}
					if !slices.Equal(seen, tt.want) {
						t.Errorf("Phase saw %v; want %v", seen, tt.want)
					}
				})
			}
		})

		t.Run("Tied receives the process tree of the line's shell", func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			pidFile := filepath.Join(dir, "shell.pid")
			var tied proc.TreeRecord
			runner := Runner{Worktree: dir, Tied: func(record proc.TreeRecord) { tied = record }}

			if got := runner.RunLine(context.Background(), "echo $$ > "+pidFile, io.Discard); got != "" {
				t.Fatalf("RunLine() = %q; want a pass", got)
			}
			if tied.PID != waitForPID(t, pidFile) || tied.PGID != tied.PID {
				t.Errorf("Tied got %+v; want the shell's pid %d as pid and group", tied, waitForPID(t, pidFile))
			}
		})
	})
}

// waitForPID waits for the pid a shell line writes to the file at path and returns it.
func waitForPID(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(path)
		if pid, convErr := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil && convErr == nil {
			return pid
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("no pid written to %s", path)
	return 0
}

// waitUntilGone fails the test unless pid is gone within a deadline.
func waitUntilGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for proc.IsAlive(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("process %d still alive", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
