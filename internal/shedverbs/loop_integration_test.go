// loop_integration_test.go holds the helper roles the loop tests start this test binary as:
// a waiter, a loop keeper, a detached loop and a step child.

package shedverbs

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
	"github.com/spf13/cobra"
)

// helperDirEnv names the directory a helper-role process works in;
// its presence is what makes the test binary run as a helper.
const helperDirEnv = "SHEDVERBS_HELPER_DIR"

// helperSpec returns the spec of the helper-role processes, anchored in dir.
func helperSpec(dir, executable string) *Spec {
	steps := filepath.Join(dir, "steps")
	return &Spec{
		StatusPath:     filepath.Join(dir, "status.json"),
		LockPath:       filepath.Join(dir, "run.lock"),
		StatusLockPath: filepath.Join(dir, "status.lock"),
		RunID:          "run-1",
		StepsDir:       steps,
		Loop: LoopSpec{
			LockPath:     filepath.Join(steps, "loop.lock"),
			PIDPath:      filepath.Join(steps, "loop.pid"),
			LogPath:      filepath.Join(steps, "loop.log"),
			EnvelopePath: filepath.Join(steps, "loop-envelope.json"),
			Delivered:    func(loopID string) string { return filepath.Join(steps, "loop-envelope."+loopID+".delivered.json") },
			Executable:   executable,
		},
	}
}

// runHelperRole runs this binary as one of the process-tree helper processes.
// It returns the exit code and reports whether the binary was started as one.
// A command line carrying the keeper flag is the keeper and one carrying the detached flag is the loop;
// `step` alone is a step child, and anything else is the waiter.
func runHelperRole() (int, bool) {
	dir := os.Getenv(helperDirEnv)
	if dir == "" {
		return 0, false
	}
	args := os.Args[1:]
	detachedRole := func(arg string) bool {
		return strings.HasPrefix(arg, "--"+LoopKeeperFlag) || strings.HasPrefix(arg, "--"+LoopDetachedFlag)
	}
	switch {
	case slices.ContainsFunc(args, detachedRole):
		return executeHelperStep(dir, args), true
	case len(args) == 1 && args[0] == "step":
		return runHelperChild(dir), true
	}
	return executeHelperStep(dir, []string{"step", "--" + UntilStopFlag}), true
}

// executeHelperStep runs the step command over the helper spec as the waiter, the keeper or the loop.
// It returns the command's exit code.
func executeHelperStep(dir string, args []string) int {
	root := &cobra.Command{Use: "helper"}
	spec := helperSpec(dir, os.Args[0])
	procs := filepath.Join(dir, helperProcsDir)
	spec.Loop.OnStart = func() {
		if err := runproc.Register(procs, spec.RunID, runproc.SelfRecord(runproc.RoleLoop)); err != nil {
			logger.Warn("helper: could not register the loop process", "error", err.Error())
		}
	}
	spec.Loop.EndedBy = func() (LoopEnder, bool) {
		notice, found := runproc.ReadOwnEndNotice(procs, spec.RunID)
		return LoopEnder{By: notice.String(), Resumes: notice.Resumes}, found
	}
	root.AddCommand(stepCmd(stepTexts(), spec))
	return clihelp.Execute(root, os.Stdout, args)
}

// helperProcsDir is the directory in a helper directory that holds the records of the loop and its keeper.
const helperProcsDir = "procs"

// runHelperChild is a step child that starts a grandchild, records its pid and the trace id it runs under, and never ends on its own.
func runHelperChild(dir string) int {
	if err := os.WriteFile(filepath.Join(dir, "trace.id"), []byte(os.Getenv(logger.TraceIDEnv)), 0o644); err != nil {
		return 1
	}
	grandchild := execkit.Command("sleep", "300")
	if err := grandchild.Start(); err != nil {
		return 1
	}
	if err := os.WriteFile(filepath.Join(dir, "grandchild.pid"), []byte(strconv.Itoa(grandchild.Process.Pid)), 0o644); err != nil {
		return 1
	}
	time.Sleep(10 * time.Minute)
	return 0
}

// helperWaiterStderr is the file in a helper directory that takes the waiters' standard error.
const helperWaiterStderr = "waiter.stderr"

// startHelperWaiter starts this binary as the waiter over dir and returns it with the buffer its output lands in.
func startHelperWaiter(t *testing.T, dir string) (*exec.Cmd, *bytes.Buffer) {
	t.Helper()
	cmd := execkit.Command(os.Args[0])
	cmd.Env = append(os.Environ(), helperDirEnv+"="+dir)
	var out bytes.Buffer
	cmd.Stdout = &out
	// A file, so that a process outliving the waiter holds no pipe its Wait would block on.
	stderr, err := os.OpenFile(filepath.Join(dir, helperWaiterStderr), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("open the helper waiter's stderr file: %v", err)
	}
	t.Cleanup(func() { _ = stderr.Close() })
	cmd.Stderr = stderr
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		t.Fatalf("start the helper waiter: %v", err)
	}
	return cmd, &out
}

// waitUntil returns once cond is true,
// and fails the test when it is still false after limit.
func waitUntil(t *testing.T, limit time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s", limit, what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// processEnded reports whether pid no longer runs;
// a zombie that nothing has reaped yet counts as ended.
func processEnded(pid int) bool {
	if state, ok := testmain.ProcState(pid); ok {
		return state == "Z"
	}
	return !proc.IsAlive(pid)
}
