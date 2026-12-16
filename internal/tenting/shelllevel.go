// shelllevel.go tells the shells of a program inside tenter that they run below another shell.

package tenting

const (
	// shellLevelEnv is the variable in which a shell finds how many shells it runs below, unset for the outermost one.
	shellLevelEnv = "SHLVL"
	// belowAShell is the shellLevelEnv value of a program that one shell started.
	belowAShell = "1"
)

// innerShellEnv returns the variables that keep a non-interactive bash inside tenter from reading the user's ~/.bashrc.
// A non-interactive bash reads that file when its stdin is a socket and it takes itself for the outermost shell.
// An agent's program may start each command's shell on a socket.
// tenter drops the shell level unless the policy keeps it, so every such shell would read the file.
// The shipped policy grants no read of it, so each command would print an error.
func innerShellEnv() map[string]string {
	return map[string]string{shellLevelEnv: belowAShell}
}
