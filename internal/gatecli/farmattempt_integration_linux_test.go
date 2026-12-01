// farmattempt_integration_linux_test.go covers the result a farm attempt makes of what a real farm sends back.
// Each row has a command or a file in the worktree that provokes its outcome on a real listener and farm server.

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

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/farmlisten"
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
	time.Sleep(5 * time.Second)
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

// drain turns the farm off and waits until the listener drains.
func (r *farmRig) drain(t *testing.T) {
	t.Helper()
	setGateKey(t, r.hub, configengine.LayerDefault, gateslot.FarmEnabledKey, "false")
	r.awaitState(t, "the listener drains", func(s farmlisten.State) bool { return s.Draining })
}

// hookedTree is the worktree's tree, with a delay before it is written and a call after.
// It passes every call to the real tree.
type hookedTree struct {
	worktreeTree
	delay time.Duration
	after func()
}

// Write implements farmTree.
func (h hookedTree) Write(w io.Writer) error {
	time.Sleep(h.delay)
	if err := h.worktreeTree.Write(w); err != nil {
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
	// beforeRun is called once the lease is granted and before the attempt.
	beforeRun func()
}

// command replaces the tier's command with the shell piece, which the targets follow as no words of it.
func (c *attemptCase) command(piece string) {
	c.run.tier.Command = piece + "; : {targets}"
}

// goTest makes the tier a `go test` of the fixture package.
func (c *attemptCase) goTest() {
	c.run.number = 0
	c.run.tier.Command = "go test -json {targets}"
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
	const transferDelay = 5 * time.Millisecond

	tests := []struct {
		name string
		// drains says the row drains the listener, so it takes a farm of its own.
		drains  bool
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
			name:    "a refusal after the tree was sent falls back with no record",
			drains:  true,
			prepare: func(t *testing.T, c *attemptCase) { c.tree.after = func() { c.rig.drain(t) } },
			check:   fallback("draining"),
		},
		{
			name:    "a refusal before the run started falls back with no record",
			drains:  true,
			prepare: func(t *testing.T, c *attemptCase) { c.beforeRun = func() { c.rig.drain(t) } },
			check:   fallback("draining"),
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
			name: "a passing run is recorded with the farm's host, the transfer and the whole wall time",
			prepare: func(_ *testing.T, c *attemptCase) {
				c.goTest()
				c.run.tier.Command = "sleep 0.2; " + c.run.tier.Command
				// The delay lies within the timed write, so the transfer is at least this long.
				c.tree.delay = transferDelay
			},
			check: func(t *testing.T, c *attemptCase, got tierResult, _ string) {
				record := got.record
				if record.Outcome != "passed" || record.Host != c.rig.machine || record.Passed != 1 {
					t.Errorf("record = %+v; want passed on %s with one test passed", record, c.rig.machine)
				}
				if record.TransferSec < transferDelay.Seconds() || record.WallSec < record.TransferSec+0.2 {
					t.Errorf("TransferSec = %v, WallSec = %v; want at least %v and the run's 0.2 s more", record.TransferSec, record.WallSec, transferDelay.Seconds())
				}
			},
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
			name: "a failing test is counted with its first line",
			prepare: func(t *testing.T, c *attemptCase) {
				c.goTest()
				c.rig.write(t, "pkg/p_test.go", "package pkg\n\nimport \"testing\"\n\nfunc TestFails(t *testing.T) { t.Error(\"got 1; want 2\") }\n")
				t.Cleanup(func() { c.rig.write(t, "pkg/p_test.go", farmPassingTest) })
			},
			check: func(t *testing.T, _ *attemptCase, got tierResult, _ string) {
				want := gateslot.TestFailure{Package: "github.com/Knatte18/loomyard/pkg", Test: "TestFails", FirstLine: "p_test.go:5: got 1; want 2"}
				if got.record.Outcome != "failed" || got.record.Failed != 1 || !slices.Equal(got.record.Failures, []gateslot.TestFailure{want}) {
					t.Errorf("record = %+v; want failed with %+v", got.record, want)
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
			name:    "low free space is no verdict",
			prepare: func(t *testing.T, c *attemptCase) { c.command(c.rig.shrinkRAMRoot(t)) },
			check:   noVerdict("short of free space"),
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
	// A drains row starts a second farm while the shared one runs.
	holdHeavyTree(t, 2*farmTreeUnits)
	shared := newFarmRig(t)
	shared.startFarm(t)
	for _, tt := range tests {
		// The rows are not parallel: they share one farm and its worktree, and a Go build there is memory heavy.
		t.Run(tt.name, func(t *testing.T) {
			rig := shared
			if tt.drains {
				rig = newFarmRig(t)
				rig.startFarm(t)
			}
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
					samplePeriod: defaultSamplePeriod, pipeWaitDelay: defaultPipeWaitDelay,
				},
				env:    os.Environ(),
				tree:   hookedTree{worktreeTree: worktreeTree{root: rig.prime}},
				cancel: cancelCall,
			}
			c.command("true")
			tt.prepare(t, c)
			lease, err := gateslot.RequestFarmLease(ctx, rig.paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: tierName(c.run.number)})
			if err != nil {
				t.Fatalf("RequestFarmLease() error = %v", err)
			}
			t.Cleanup(func() { _ = lease.Release() })
			if c.beforeRun != nil {
				c.beforeRun()
			}

			got := runFarmAttempt(ctx, &out, c.run, c.env, c.request, lease, c.tree)

			tt.check(t, c, got, stderr.String())
		})
	}
}
