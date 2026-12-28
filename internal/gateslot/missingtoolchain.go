// missingtoolchain.go renders and finds the line a call closes with when a program its commands start was not found.

package gateslot

import "fmt"

// missingToolchainPrefix opens the closing line of a call that got no verdict for want of a program.
const missingToolchainPrefix = "lym gate test: missing toolchain: "

// MissingToolchainLine renders the line closing a gate call that judged no code for want of a program:
// the shell of a build or a tier found no such program on its PATH.
// The line is only for a call none of whose failed runs judged the code.
// runs names each such run with the program it lacked, and holds no semicolon.
func MissingToolchainLine(runs string) string {
	return fmt.Sprintf("%s%s; the shell found no such program on its PATH, so no test judged the code and no change to the code mends it; "+
		"way forward: install the program where it is missing, and put it on the PATH of the process that runs the gate, then re-run the same command; "+
		"a gate that lym starts itself has the PATH of the lym process that started it, which can lack what a shell's own profile adds, "+
		"so start that process again from a shell that finds the program", missingToolchainPrefix, runs)
}

// FindMissingToolchain returns the runs the first missing toolchain line in log names, and false when log holds none.
func FindMissingToolchain(log string) (runs string, ok bool) {
	return findClosingRuns(log, missingToolchainPrefix)
}
