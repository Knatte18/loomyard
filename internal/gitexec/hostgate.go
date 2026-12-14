// hostgate.go holds the machine's wait on the host of a remote git command:
// it finds the host a command reaches, waits out a wait standing on it and notes the command's outcome.

package gitexec

import (
	"errors"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Knatte18/loomyard/internal/hostwait"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// machineHostGate is the process's gate over the machine-wide host waits, built once.
var machineHostGate = sync.OnceValues(hostwait.Machine)

// hostWaitLimit answers the longest this process waits out a wait on a host; nil leaves the wait unbounded.
var hostWaitLimit atomic.Pointer[func() time.Duration]

// SetHostWaitLimit installs the function that answers the longest this process waits out the machine's wait on a host.
// A process an agent blocks on installs one, so a wait it would sit out past that bound is refused instead.
// A remote call whose host wait would end past the bound runs no git.
// It returns a *GitError with exit code -1, whose Timeout is the wait still to run.
// IsTransportFailure reads that error as owed.
// The refusal leaves the host's wait as it stands.
// limit runs only when a wait stands on the call's host, and again for each later read of that wait by the same call.
// A limit that costs much to answer should remember its answer.
// A process that installs none, such as a detached pusher or a daemon, waits the host out in full.
// A nil limit removes the bound.
func SetHostWaitLimit(limit func() time.Duration) {
	if limit == nil {
		hostWaitLimit.Store(nil)
		return
	}
	hostWaitLimit.Store(&limit)
}

// defaultRemote is the remote a fetch, pull or push that names no repository reaches.
const defaultRemote = "origin"

// valueOptions are the options of a remote subcommand whose value is the next argument rather than its repository.
// Clone's -u takes a value too, and repositoryArg reads it as one.
var valueOptions = map[string]bool{
	"--depth": true, "-b": true, "--branch": true, "-o": true, "--origin": true, "--reference": true,
	"--upload-pack": true, "--receive-pack": true, "--exec": true, "-j": true, "--jobs": true,
	"--separate-git-dir": true,
}

// remoteHost returns the network host the remote command args reaches when run in cwd, empty when it reaches none.
// The repository is the first argument after the subcommand and its options;
// a command that names none reaches origin.
// A remote name is read as the URL configured for it, the push URL for a push, and a name with no URL reaches no host.
func remoteHost(args []string, cwd string) string {
	repository := repositoryArg(args)
	if repository == "" {
		repository = defaultRemote
	}
	if !strings.ContainsAny(repository, `/\:`) {
		repository = configuredURL(repository, cwd, subcommand(args) == "push")
	}
	return hostwait.HostOf(repository)
}

// repositoryArg returns the repository argument of the remote command args, empty when it names none.
func repositoryArg(args []string) string {
	at := subcommandAt(args)
	if at < 0 {
		return ""
	}
	clone := args[at] == "clone"
	rest := args[at+1:]
	for i := 0; i < len(rest); i++ {
		switch arg := rest[i]; {
		case arg == "--":
			if i+1 < len(rest) {
				return rest[i+1]
			}
			return ""
		case valueOptions[arg], clone && arg == "-u":
			i++
		case strings.HasPrefix(arg, "-"):
		default:
			return arg
		}
	}
	return ""
}

// configuredURL returns the URL the remote name reaches in the repository at cwd, empty when it has none.
// It is the push URL when push is set, and git applies the remote's pushurl and its insteadOf rewrites.
// It spawns git directly: the read is local, and the exec core it would go through is the one that called it.
func configuredURL(name, cwd string, push bool) string {
	logger.Debug("gitexec: spawn", "subcommand", "remote", "dir", cwd)
	getURL := []string{"remote", "get-url"}
	if push {
		getURL = append(getURL, "--push")
	}
	git, err := RealGit()
	if err != nil {
		return ""
	}
	cmd := exec.Command(git, append(getURL, name)...)
	cmd.Dir = cwd
	cmd.Env = childEnv(nil)
	proc.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// awaitHost waits out the machine's wait on host, as far as the installed limit allows.
// spent is the time earlier calls of awaitHost for the same remote call already waited, and it counts against the limit.
// It returns the gate to note the call's outcome with.
// It also returns the time of its last read of the wait, which counts as the call's start:
// a failure another process notes after that time counts this call as already in flight.
// total is spent plus the time this call waited.
// It reports gated false for an empty host or a gate that cannot be built, and the call then goes ahead unrecorded.
// A wait that cannot be read is logged, and the call goes ahead.
// A wait that ends past the limit is returned as outlasts and the call must not run.
func awaitHost(host string, spent time.Duration) (gate hostwait.Gate, started time.Time, gated bool, total time.Duration, outlasts *hostwait.OutlastsLimitError) {
	if host == "" {
		return hostwait.Gate{}, time.Time{}, false, spent, nil
	}
	gate, err := machineHostGate()
	if err != nil {
		logger.Warn("gitexec: the machine's host waits cannot be located, so no call waits on them", "error", err)
		return hostwait.Gate{}, time.Time{}, false, spent, nil
	}
	var limit func() time.Duration
	if installed := hostWaitLimit.Load(); installed != nil {
		limit = func() time.Duration { return max(0, (*installed)()-spent) }
	}
	waited, started, err := gate.Wait(host, limit)
	total = spent + waited
	switch {
	case errors.As(err, &outlasts):
		return gate, started, true, total, outlasts
	case err != nil:
		logger.Warn("gitexec: the machine's wait on a host is unreadable, so the call goes ahead", "host", host, "error", err)
	}
	return gate, started, true, total, nil
}

// hostWaitRefusal returns the error of a remote command that ran no git, since the wait on its host outlasts the limit.
// Its Timeout is the wait still to run, so IsTransportFailure reads it as owed.
func hostWaitRefusal(args []string, cwd string, outlasts *hostwait.OutlastsLimitError) *GitError {
	return &GitError{Args: args, Dir: cwd, ExitCode: -1, Stderr: outlasts.Error(), Timeout: outlasts.Remaining, HostWait: true}
}

// noteHostOutcome records the outcome of a remote command to host that started at started.
// A failure to reach the remote starts or lengthens the host's wait, and a success clears it.
// A refusal from a remote that answered leaves the wait as it stands, and so does a git that never ran.
// A note that cannot be written is logged.
func noteHostOutcome(gate hostwait.Gate, host string, started time.Time, args []string, cwd, stderr string, exitCode int, runErr error) {
	var noteErr error
	switch {
	case runErr == nil && exitCode == 0:
		noteErr = gate.NoteSuccess(host)
	case IsTransportFailure(runErr),
		runErr == nil && IsTransportFailure(&GitError{Args: args, Dir: cwd, ExitCode: exitCode, Stderr: stderr}):
		noteErr = gate.NoteNetworkFailure(host, started)
	}
	if noteErr != nil {
		logger.Warn("gitexec: the machine's wait on a host is not recorded", "host", host, "error", noteErr)
	}
}
