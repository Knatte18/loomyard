// main.go is the command line of the area-outside-needs survey's trace tables.
// "tables <rawDir> <outDir>" builds the tables from a raw trace directory.
// "tables argv <prefix>" prints the strace command line that records a trace for them, one element per line.

package main

import (
	"fmt"
	"os"

	"github.com/Knatte18/loomyard/docs/research/platform/area-outside-needs-survey/areatrace"
)

// main dispatches on the arguments and exits non-zero with the error on stderr when a command fails.
func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run carries out one command line and returns the error that should end the program.
func run(args []string) error {
	switch {
	case len(args) == 2 && args[0] == "argv":
		for _, element := range areatrace.StraceArgv(args[1]) {
			fmt.Println(element)
		}
		return nil
	case len(args) == 2:
		return areatrace.BuildTables(args[0], args[1])
	}
	return fmt.Errorf("usage: tables <rawDir> <outDir> | tables argv <prefix>")
}
