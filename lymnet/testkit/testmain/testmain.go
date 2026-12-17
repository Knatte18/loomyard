// Package testmain is the entry point every test package of the module runs its tests through.
// It gives the test binary a private run directory and cuts it off from the operator's temp, state, config and git files.
// It fails a package that leaves a process running.
// A package's TestMain serves its own helper roles before it calls Main.
package testmain

import (
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/internal/tempdir"
)

const (
	// leftoverGrace is how long a process of the run gets to exit on its own before it is killed.
	leftoverGrace = 2 * time.Second

	// refusedArgumentExit is the exit code of a binary started with a positional first argument.
	refusedArgumentExit = 2
)

// Main runs m and returns the run's exit code.
// A package calls it as `os.Exit(testmain.Main(m))`.
// A binary started with a positional first argument runs no test and returns 2.
func Main(m *testing.M) int {
	return run(os.Stderr, os.Args[1:], leftoverGrace, m.Run)
}

// run calls tests inside a fresh run directory and returns its code, or 1 when a passing run left a process behind.
// A positional first argument is refused.
// A command that names a test binary in place of a program would otherwise run the whole suite.
// That suite could start the same command again.
// Only the first argument is read, since a later word may be a flag's value.
func run(stderr io.Writer, args []string, grace time.Duration, tests func() int) int {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		fmt.Fprintf(stderr, "testmain: refusing to run tests for a test binary started with the arguments %q\n", args)
		return refusedArgumentExit
	}
	dir, remove, err := tempdir.NewRun()
	if err != nil {
		fmt.Fprintf(stderr, "testmain: %v\n", err)
		return 1
	}
	code := 1
	if err := setEnv(dir); err != nil {
		fmt.Fprintf(stderr, "testmain: %v\n", err)
	} else {
		code = tests()
		if killLeftovers(stderr, dir, grace) && code == 0 {
			code = 1
		}
	}
	if err := remove(); err != nil {
		fmt.Fprintf(stderr, "testmain: %v\n", err)
	}
	return code
}
