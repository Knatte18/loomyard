// testmain_test.go runs the package's tests, or in their place the role an environment variable gives the test binary.
// It is an external test package to avoid an import cycle.

package proc_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"testing"

	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// cappedLineEnv makes the test binary a process that runs the shell line the variable holds capped at testMemoryCap.
const cappedLineEnv = "PROC_TEST_CAPPED_LINE"

// memoryHogEnv makes the test binary a child that keeps the megabytes the variable names and then exits 0.
const memoryHogEnv = "PROC_TEST_MEMORY_HOG_MB"

// cancelledStartsEnv makes the test binary a process that starts the number of tied children the variable holds.
// The context of each ends while its start still runs.
const cancelledStartsEnv = "PROC_TEST_CANCELLED_STARTS"

// TestMain runs the role that an environment variable gives the process, and the package's tests when none is set.
func TestMain(m *testing.M) {
	if starts := os.Getenv(cancelledStartsEnv); starts != "" {
		os.Exit(cancelStartsWhileTheyRun(starts))
	}
	if line := os.Getenv(cappedLineEnv); line != "" {
		cmd := execkit.Command("sh", "-c", line)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if _, err := proc.RunMemoryCapped(cmd, testMemoryCap); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if megabytes := os.Getenv(memoryHogEnv); megabytes != "" {
		os.Exit(hoardMemory(megabytes))
	}
	os.Exit(testmain.Main(m))
}

// contextEndedByStart is a context that ends at the first look at its Done channel after cmd's process exists.
type contextEndedByStart struct {
	context.Context
	cancel context.CancelFunc
	cmd    *exec.Cmd
}

// Done implements context.Context.
func (c *contextEndedByStart) Done() <-chan struct{} {
	// exec.Cmd looks once before the process exists and again inside Start, right before it starts to watch the context.
	if c.cmd.Process != nil {
		c.cancel()
	}
	return c.Context.Done()
}

// cancelStartsWhileTheyRun starts as many tied children as starts names and returns the process exit code.
// The children start one after the other, and each is cancelled while its start still runs.
// It returns 0 when the cancel ended every child.
func cancelStartsWhileTheyRun(starts string) int {
	count, err := strconv.Atoi(starts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s=%q names no number of starts\n", cancelledStartsEnv, starts)
		return 3
	}
	for range count {
		ctx := &contextEndedByStart{}
		ctx.Context, ctx.cancel = context.WithCancel(context.Background())
		ctx.cmd = execkit.CommandContext(ctx, "sleep", "60")
		tied, err := proc.StartTied(ctx.cmd)
		if err != nil {
			fmt.Fprintln(os.Stderr, "start a tied child:", err)
			return 1
		}
		if err := tied.Wait(); err == nil {
			fmt.Fprintln(os.Stderr, "a child whose start was cancelled ran to its end")
			return 1
		}
	}
	return 0
}

// hoardMemory keeps megabytes megabytes that the host counts, and returns the process exit code.
// A child no cap ends exits 0.
func hoardMemory(megabytes string) int {
	count, err := strconv.Atoi(megabytes)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s=%q names no megabyte count\n", memoryHogEnv, megabytes)
		return 3
	}
	kept := make([][]byte, 0, count)
	for range count {
		block := make([]byte, 1<<20)
		for at := range block {
			block[at] = 1
		}
		kept = append(kept, block)
	}
	fmt.Println("kept", len(kept), "megabytes")
	return 0
}
