// farmattempt_integration_linux_test.go covers the result a farm attempt makes of what a real farm sends back.
// Each row has a command or a file in the worktree that provokes its outcome on one real listener and farm server.
// The rows share that listener and server and run against them in turn.
// The attempts sample and wait out a command's pipes at short periods, so no row waits a production duration.

package gatecli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// onFarm returns a shell piece that runs then on the farm alone, whose runs lie under the rig's test root.
func (r *farmRig) onFarm(then string) string {
	return fmt.Sprintf(`case "$PWD" in %s/*) %s ;; esac`, r.testRoot, then)
}

// shrinkRAMRootSource is a program that leaves the RAM root named by its first argument short of free space for a while.
const shrinkRAMRootSource = `package main

import (
	"os"
	"strconv"
	"syscall"
	"time"
)

func main() {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(os.Args[1], &stat); err != nil {
		panic(err)
	}
	resize := func(size string) {
		if err := syscall.Mount("tmpfs", os.Args[1], "tmpfs", syscall.MS_REMOUNT, "size="+size); err != nil {
			panic(err)
		}
	}
	// 64 MB stay free, under the 256 MB the farm flags a run at.
	resize(strconv.FormatUint((stat.Blocks-stat.Bfree)*uint64(stat.Bsize)+64<<20, 10))
	// The farm reads the free space once a second.
	time.Sleep(3 * time.Second)
	resize("16g")
}
`

// shrinkRAMRoot returns a shell piece that holds a run on the farm while the test shrinks the farm's RAM root.
// The RAM root is short of free space for a while.
// The test remounts it from the server's own user and mount namespaces, which hold the capabilities the remount needs.
func (r *farmRig) shrinkRAMRoot(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	source := filepath.Join(dir, "main.go")
	if err := os.WriteFile(source, []byte(shrinkRAMRootSource), 0o644); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(dir, "shrink")
	if out, err := exec.Command("go", "build", "-o", program, source).CombinedOutput(); err != nil {
		t.Fatalf("build the shrink program: %v\n%s", err, out)
	}
	reached, resume := filepath.Join(dir, "reached"), filepath.Join(dir, "resume")
	stop, done := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() {
		close(stop)
		<-done
	})
	pid := strconv.Itoa(r.server.Process.Pid)
	go func() {
		defer close(done)
		// The run is released whatever happens here.
		defer func() {
			if err := os.WriteFile(resume, nil, 0o644); err != nil {
				t.Errorf("write the resume marker: %v", err)
			}
		}()
		for {
			if _, err := os.Stat(reached); err == nil {
				break
			}
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
		out, err := exec.Command("nsenter", "--target", pid, "--user", "--mount", "--preserve-credentials", "--keep-caps",
			program, r.ramRoot).CombinedOutput()
		if err != nil {
			t.Errorf("shrink the RAM root from the server's namespaces: %v\n%s", err, out)
		}
	}()
	return r.onFarm(fmt.Sprintf(": > '%s'; until [ -e '%s' ]; do sleep 0.1; done", reached, resume))
}

// makeUnreadable writes a file into the worktree that nothing can read, so the worktree cannot be sent.
func (r *farmRig) makeUnreadable(t *testing.T) {
	t.Helper()
	r.write(t, "unreadable.txt", "secret\n")
	path := filepath.Join(r.prime, "unreadable.txt")
	t.Cleanup(func() {
		if err := os.Remove(path); err != nil {
			t.Error(err)
		}
	})
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
}

// hookedTree is the worktree's tree with a call after it is written.
// It passes every call to the real tree.
type hookedTree struct {
	worktreeTree
	after func()
}

// Write implements farmTree.
func (h hookedTree) Write(w io.Writer, delta treeDelta) error {
	if err := h.worktreeTree.Write(w, delta); err != nil {
		return err
	}
	if h.after != nil {
		h.after()
	}
	return nil
}

// attemptCase is what one farm attempt runs with.
type attemptCase struct {
	rig     *farmRig
	run     tierRun
	request testRequest
	env     []string
	tree    hookedTree
	// cancel cancels the call.
	cancel context.CancelFunc
}

// command replaces the tier's command with the shell piece, which the targets follow as no words of it.
func (c *attemptCase) command(piece string) {
	c.run.tier.Command = piece + "; : {targets}"
}

// checkNoVerdict checks a result that judged no code on machine and names cause.
func checkNoVerdict(t *testing.T, got tierResult, stderr, machine, cause string) {
	t.Helper()
	if !strings.Contains(got.noVerdict, cause) || !strings.Contains(stderr, got.noVerdict) {
		t.Errorf("noVerdict = %q, stderr %q; want a printed line naming %q", got.noVerdict, stderr, cause)
	}
	record := got.record
	if record.Outcome != gateslot.OutcomeNoVerdict || record.ExitCode != 1 || record.Host != machine || record.Failed != 0 || len(record.Failures) != 0 || len(got.failures) != 0 {
		t.Errorf("record = %+v, failures %+v; want a no-verdict record on %s with no failed test", record, got.failures, machine)
	}
}

// checkFallback checks a result of an attempt that ran nothing and names cause.
func checkFallback(t *testing.T, got tierResult, cause string) {
	t.Helper()
	if !strings.Contains(got.fallback, cause) || got.record.Outcome != "" || got.noVerdict != "" {
		t.Errorf("fallback = %q, record %+v; want a fallback naming %q and no record", got.fallback, got.record, cause)
	}
}

func TestRunFarmAttempt(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	noVerdict := func(cause string) func(*testing.T, *attemptCase, tierResult, string) {
		return func(t *testing.T, c *attemptCase, got tierResult, stderr string) {
			checkNoVerdict(t, got, stderr, c.rig.machine, cause)
		}
	}
	fallback := func(cause string) func(*testing.T, *attemptCase, tierResult, string) {
		return func(t *testing.T, _ *attemptCase, got tierResult, _ string) { checkFallback(t, got, cause) }
	}
	tests := []struct {
		name    string
		prepare func(t *testing.T, c *attemptCase)
		check   func(t *testing.T, c *attemptCase, got tierResult, stderr string)
	}{
		{
			name: "a memory guard kill is printed and marks the result",
			prepare: func(_ *testing.T, c *attemptCase) {
				c.command(`cp /bin/sh "$TMPDIR/m.test"; "$TMPDIR/m.test" -c 'sleep 60; true'`)
				c.request.memoryGuarding, c.request.memoryQuit = true, 1
			},
			check: func(t *testing.T, _ *attemptCase, got tierResult, stderr string) {
				if !got.memoryStopped || got.slicePressure || !strings.Contains(stderr, "killed the test binary m.test") {
					t.Errorf("memoryStopped = %v, slicePressure %v, stderr %q; want a memory-stopped run with the kill's line", got.memoryStopped, got.slicePressure, stderr)
				}
			},
		},
		{
			name: "a call cancelled mid-run is no verdict",
			prepare: func(_ *testing.T, c *attemptCase) {
				c.command("sleep 600")
				c.tree.after = func() { c.cancel() }
			},
			check: noVerdict("the call was cancelled"),
		},
		{
			name: "a run request over the frame cap falls back with no record",
			prepare: func(_ *testing.T, c *attemptCase) {
				c.env = append(c.env, "BIG="+strings.Repeat("x", farmwire.MaxFrameBytes))
			},
			check: fallback("over the farm's cap"),
		},
		{
			name:    "a tree that cannot be written falls back with no record",
			prepare: func(t *testing.T, c *attemptCase) { c.rig.makeUnreadable(t) },
			check:   fallback("send the worktree to the farm"),
		},
		{
			name: "a tier env that overrides the session's and sets -trimpath is named",
			prepare: func(_ *testing.T, c *attemptCase) {
				c.run.tier.Env = map[string]string{"GOFLAGS": "-trimpath"}
				c.request.sessionEnv = []string{"GOFLAGS=-v"}
			},
			check: func(t *testing.T, _ *attemptCase, got tierResult, stderr string) {
				first, _, _ := strings.Cut(string(got.log), "\n")
				if !strings.Contains(first, "GOFLAGS=-trimpath") || !strings.Contains(stderr, first) {
					t.Errorf("log opens %q, stderr %q; want the env override line in both", first, stderr)
				}
				if !strings.Contains(got.trimpathNote, "-trimpath") {
					t.Errorf("trimpathNote = %q; want the trimpath line", got.trimpathNote)
				}
			},
		},
		{
			name:    "a stray file fails a passing run",
			prepare: func(_ *testing.T, c *attemptCase) { c.command(": > left.txt") },
			check: func(t *testing.T, _ *attemptCase, got tierResult, stderr string) {
				line := got.strayLine
				if got.record.ExitCode != 1 || got.record.Outcome != "failed" || !strings.Contains(line, `"left.txt"`) {
					t.Fatalf("result = exit %d, %q, stray %q; want a failed run with the stray line", got.record.ExitCode, got.record.Outcome, line)
				}
				if !strings.Contains(stderr, line) || !strings.Contains(string(got.log), line) || !slices.Contains(got.causes, line) {
					t.Errorf("stderr %q, causes %q; want the stray line in stderr, log and causes", stderr, got.causes)
				}
			},
		},
		{
			name: "the farm's timeout flag gives the tier timeout line",
			prepare: func(_ *testing.T, c *attemptCase) {
				c.command("sleep 600")
				c.request.timeoutUnit, c.request.farmGrace = time.Second, time.Second
			},
			check: func(t *testing.T, _ *attemptCase, got tierResult, stderr string) {
				if line := gateslot.TierTimeoutLine("tier6", time.Second); !got.record.TimedOut || !strings.Contains(stderr, line) {
					t.Errorf("TimedOut = %v, stderr %q; want true and %q", got.record.TimedOut, stderr, line)
				}
			},
		},
		{
			name:    "a 134 exit with no failing test reads as a runner crash",
			prepare: func(_ *testing.T, c *attemptCase) { c.command("exit 134") },
			check: func(t *testing.T, _ *attemptCase, got tierResult, _ string) {
				if crash := runnerCrash(got); crash != "SIGABRT" {
					t.Errorf("runnerCrash() = %q; want SIGABRT", crash)
				}
			},
		},
		{
			name:    "no result is no verdict",
			prepare: func(_ *testing.T, c *attemptCase) { c.command(c.rig.onFarm("kill -9 $PPID")) },
			check:   noVerdict("ended with no result"),
		},
		{
			name:    "a farm refusal is no verdict",
			prepare: func(_ *testing.T, c *attemptCase) { c.run.invocations[0].dir = "absent" },
			check:   noVerdict("could not start the shell"),
		},
		{
			name: "a run past the caller's deadline is no verdict",
			prepare: func(_ *testing.T, c *attemptCase) {
				c.command("sleep 600")
				c.request.timeoutUnit, c.request.farmGrace, c.request.farmSetup = 5*time.Millisecond, 5*time.Millisecond, 5*time.Millisecond
			},
			check: noVerdict("sent no result within"),
		},
	}
	rig := newFarmRig(t)
	rig.startFarm(t)
	for _, tt := range tests {
		// The rows are not parallel: they share one farm and its worktree.
		t.Run(tt.name, func(t *testing.T) {
			var out, stderr bytes.Buffer
			ctx, cancel := context.WithTimeout(context.Background(), farmCallBound)
			defer cancel()
			ctx, cancelCall := context.WithCancel(ctx)
			defer cancelCall()
			c := &attemptCase{
				rig: rig,
				run: tierRun{
					number:      6,
					tier:        gateslot.Tier{TimeoutMin: 1, Counter: counterGoJSON},
					invocations: []invocation{{targets: []string{"./pkg"}}},
				},
				request: testRequest{
					root: rig.prime, stderr: &stderr, goBinary: defaultGoBinary,
					timeoutUnit: time.Minute, farmGrace: time.Minute, farmSetup: time.Minute,
					samplePeriod: 50 * time.Millisecond, pipeWaitDelay: 200 * time.Millisecond,
				},
				env:    os.Environ(),
				tree:   hookedTree{worktreeTree: worktreeTree{root: rig.prime, language: farmwire.LanguageGo}},
				cancel: cancelCall,
			}
			c.command("true")
			tt.prepare(t, c)
			lease, err := gateslot.RequestFarmLease(ctx, rig.paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: tierName(c.run.number)})
			if err != nil {
				t.Fatalf("RequestFarmLease() error = %v", err)
			}
			t.Cleanup(func() { _ = lease.Release() })

			got := runFarmAttempt(ctx, &out, c.run, c.env, c.request, gateslot.BuildStep{}, lease, c.tree)

			tt.check(t, c, got, stderr.String())
		})
	}
}
