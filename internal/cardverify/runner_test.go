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
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func verifyCard(n int, slug, command string) planparser.Card {
	return planparser.Card{Number: n, Slug: slug, Verify: command, HasVerify: command != ""}
}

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
		cards := []planparser.Card{verifyCard(1, "a", "true"), verifyCard(2, "b", ""), verifyCard(3, "c", `test -z "$`+gateslot.PrebuiltLymEnv+`"`)}
		if got := runner.RunCards(context.Background(), cards, io.Discard, false); len(got) != 0 {
			t.Fatalf("RunCards() = %v; want no failures", got)
		}
	})

	t.Run("the strand name never reaches a line", func(t *testing.T) {
		t.Setenv(agentname.StrandNameEnv, "sh:slug:implementer")
		const line = `test -z "$` + agentname.StrandNameEnv + `"`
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
		unconfinable := runner
		unconfinable.Confine = func() (tenting.Confinement, error) {
			return tenting.Confinement{}, errors.New("a gate call reads no tenter")
		}
		if got := unconfinable.RunLine(context.Background(), "lym gate test --wait ./x", io.Discard); got != "" {
			t.Errorf("RunLine(gate call) with a failing Confine = %q; want a pass, since the gate confines its own tiers", got)
		}
		if got := runner.RunLine(context.Background(), "lym gate test ./x", io.Discard); !strings.Contains(got, "could not acquire a gate slot") {
			t.Errorf("RunLine(gate call without --wait) = %q; want it slot-held", got)
		}
	})

	t.Run("a raw line runs inside the tenter Confine returns, and a Confine error fails it unrun", func(t *testing.T) {
		t.Parallel()
		stubDir := t.TempDir()
		argsFile := filepath.Join(stubDir, "args")
		// The stub records its arguments and runs what follows its `--`, as `tenter run` does.
		stub := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + argsFile + "'\nwhile [ \"$1\" != -- ]; do shift; done\nshift\nexec \"$@\"\n"
		tenterPath := filepath.Join(stubDir, "tenter")
		if err := os.WriteFile(tenterPath, []byte(stub), 0o755); err != nil {
			t.Fatal(err)
		}
		worktree := t.TempDir()
		confined := Runner{Worktree: worktree, Confine: func() (tenting.Confinement, error) { return tenting.Confinement{Tenter: tenterPath}, nil }}

		if got := confined.RunLine(context.Background(), "touch ran", io.Discard); got != "" {
			t.Fatalf("RunLine(confined) = %q; want a pass", got)
		}
		if args, err := os.ReadFile(argsFile); err != nil || string(args) != "tenter\nrun\n--\nsh\n-c\ntouch ran\n" {
			t.Errorf("tenter args = %q, %v; want tenter run -- sh -c 'touch ran'", args, err)
		}
		if _, err := os.Stat(filepath.Join(worktree, "ran")); err != nil {
			t.Errorf("the line did not run in the worktree: %v", err)
		}

		// As tenter does under a policy that keeps PATH alone, this stub passes the program no other variable.
		scrubbing := filepath.Join(stubDir, "scrubbing-tenter")
		if err := os.WriteFile(scrubbing, []byte("#!/bin/sh\nwhile [ \"$1\" != -- ]; do shift; done\nshift\nexec env -i PATH=\"$PATH\" \"$@\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		slotted := Runner{
			Worktree: worktree,
			Slots:    newPool(t, func() (gateslot.Limits, error) { return gateslot.Limits{Slots: 1, Tier0Parallel: 6}, nil }),
			Confine:  func() (tenting.Confinement, error) { return tenting.Confinement{Tenter: scrubbing}, nil },
		}
		holderVars := `test -n "$` + gateslot.InheritEnv + `" && case "$GOFLAGS" in *"-p=6 -trimpath"*) true;; *) exit 9;; esac`
		if got := slotted.RunLine(context.Background(), holderVars, io.Discard); got != "" {
			t.Errorf("RunLine(confined, slot-held) = %q; want the slot variable and the Go flags set inside tenter", got)
		}

		refused := Runner{Worktree: worktree, Confine: func() (tenting.Confinement, error) {
			return tenting.Confinement{}, errors.New("tenter refused the start")
		}}
		if got := refused.RunLine(context.Background(), "touch refused", io.Discard); got != "failed to start: tenter refused the start" {
			t.Errorf("RunLine(refused) = %q; want %q", got, "failed to start: tenter refused the start")
		}
		if _, err := os.Stat(filepath.Join(worktree, "refused")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the refused line ran (stat: %v); want it not run", err)
		}
	})

	t.Run("unslotted lines", func(t *testing.T) {
		t.Parallel()
		missing := filepath.Join(t.TempDir(), "nope")
		tests := []struct {
			name     string
			worktree string
			timeout  time.Duration
			cards    []planparser.Card
			stop     bool
			want     func(got []string) bool
			wantDesc string
		}{
			{
				name:     "a passing and a non-zero line give the record-batch failure line",
				cards:    []planparser.Card{verifyCard(1, "a", "true"), verifyCard(2, "b", "exit 3")},
				want:     func(got []string) bool { return slices.Equal(got, []string{"card 02-b verify exit 3 exited 3"}) },
				wantDesc: `["card 02-b verify exit 3 exited 3"]`,
			},
			{
				name:     "stopAtFirst ends the run at the first failing card",
				cards:    []planparser.Card{verifyCard(1, "a", "exit 1"), verifyCard(2, "b", "exit 2")},
				stop:     true,
				want:     func(got []string) bool { return slices.Equal(got, []string{"card 01-a verify exit 1 exited 1"}) },
				wantDesc: `["card 01-a verify exit 1 exited 1"]`,
			},
			{
				name:  "without stopAtFirst every failing card is named",
				cards: []planparser.Card{verifyCard(1, "a", "exit 1"), verifyCard(2, "b", "exit 2")},
				want: func(got []string) bool {
					return slices.Equal(got, []string{"card 01-a verify exit 1 exited 1", "card 02-b verify exit 2 exited 2"})
				},
				wantDesc: "both failing cards",
			},
			{
				name:     "a line past the timeout is named",
				timeout:  200 * time.Millisecond,
				cards:    []planparser.Card{verifyCard(4, "slow", "sleep 5")},
				want:     func(got []string) bool { return len(got) == 1 && strings.Contains(got[0], "timed out after 200ms") },
				wantDesc: "a timed out after 200ms line",
			},
			{
				name:     "a missing worktree fails the line",
				worktree: missing,
				cards:    []planparser.Card{verifyCard(5, "gone", "true")},
				want: func(got []string) bool {
					return len(got) == 1 && strings.HasPrefix(got[0], "card 05-gone verify true ")
				},
				wantDesc: "a failing card 05-gone line",
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				worktree := tt.worktree
				if worktree == "" {
					worktree = t.TempDir()
				}
				runner := Runner{Worktree: worktree, Timeout: tt.timeout}
				if got := runner.RunCards(context.Background(), tt.cards, io.Discard, tt.stop); !tt.want(got) {
					t.Errorf("RunCards() = %v; want %s", got, tt.wantDesc)
				}
			})
		}
	})

	t.Run("slot-held lines", func(t *testing.T) {
		t.Parallel()

		const requireFlags = `case "$GOFLAGS" in *"-p=6 -trimpath"*) true;; *) exit 9;; esac`
		tests := []struct {
			name        string
			limits      func() (gateslot.Limits, error)
			command     string
			timeout     time.Duration
			wantFailure string
		}{
			{
				name:    "the line sees the pool's tier0 parallel and -trimpath through HolderEnv",
				limits:  func() (gateslot.Limits, error) { return gateslot.Limits{Slots: 1, Tier0Parallel: 6}, nil },
				command: requireFlags,
			},
			{
				name:        "a line past the timeout once its slot is held is named",
				limits:      func() (gateslot.Limits, error) { return gateslot.Limits{Slots: 1}, nil },
				command:     "sleep 5",
				timeout:     200 * time.Millisecond,
				wantFailure: "card 07-slotted verify sleep 5 timed out after 200ms",
			},
			{
				name:        "unusable limits are a failing line naming the cause",
				limits:      func() (gateslot.Limits, error) { return gateslot.Limits{}, errors.New("gate.yaml is unreadable") },
				command:     "true",
				wantFailure: "card 07-slotted verify true could not acquire a gate slot: read gate limits: gate.yaml is unreadable",
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				pool := newPool(t, tt.limits)
				waitDir := filepath.Join(t.TempDir(), "wait")
				runner := Runner{Worktree: t.TempDir(), Slots: pool, WaitDir: waitDir, Timeout: tt.timeout}

				got := runner.RunCards(context.Background(), []planparser.Card{verifyCard(7, "slotted", tt.command)}, io.Discard, false)

				switch {
				case tt.wantFailure == "" && len(got) != 0:
					t.Errorf("RunCards() = %v; want no failures", got)
				case tt.wantFailure != "" && !slices.Equal(got, []string{tt.wantFailure}):
					t.Errorf("RunCards() = %v; want [%q]", got, tt.wantFailure)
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

// waitForPID polls a file a shell line writes its pid to and returns the pid.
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
