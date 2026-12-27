// testmain_test.go runs the package's tests under testmain.Main.
// It is an external test package because testmain imports proc.
// It also runs the test binary as a memory hog when memoryHogEnv is set.
// When cappedLineEnv is set, it runs the binary as the caller of a capped run.

package proc_test

import (
	"fmt"
	"os"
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

// TestMain runs a memory hog when memoryHogEnv is set and a capped line when cappedLineEnv is set.
// Otherwise it runs the tests under testmain.Main.
func TestMain(m *testing.M) {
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
