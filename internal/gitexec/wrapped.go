// wrapped.go runs a local git child through a wrapper program, such as a confinement.

package gitexec

import "fmt"

// Wrap maps a program and its arguments onto the program and arguments that run it wrapped.
// Its third result holds NAME=value entries for the wrapper's own environment.
type Wrap func(program string, args []string) (string, []string, []string)

// RunWrapped runs a local git command in cwd through the program wrap answers, and returns its stdout.
// The child takes lym's hooks directory and config overrides, and runs under tenter's freeze as any local git child does.
// stdin is fed to git's standard input; an empty one leaves it unset.
// extraEnv is appended to the child's environment, and the wrapper's variables after it.
// A non-zero exit, the wrapper's own included, is returned as a *GitError beside the stdout.
// A git that could not run returns the raw error, and a git below lym's floor returns the *toolfloor.FloorError.
// A subcommand that reaches a remote is refused.
func RunWrapped(wrap Wrap, args []string, cwd, stdin string, extraEnv []string) (string, error) {
	if remoteSubcommands[subcommand(args)] {
		return "", fmt.Errorf("gitexec: `git %s` reaches a remote, which no wrapped git child does; way forward: run it unwrapped with gitexec.Run", subcommand(args))
	}
	if err := checkFloor(); err != nil {
		return "", err
	}
	stdout, stderr, exitCode, _, err := runSpawning(wrap, args, cwd, stdin, extraEnv, false, 0)
	return checkedResult(args, cwd, stdout, stderr, exitCode, err)
}
