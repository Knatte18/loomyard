// hostgate.go holds the machine's wait on the host of a remote git command:
// it finds the host a command reaches, waits out a wait standing on it and notes the command's outcome.

package gitexec

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Knatte18/loomyard/internal/hostwait"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// machineHostGate is the process's gate over the machine-wide host waits, built once.
var machineHostGate = sync.OnceValues(hostwait.Machine)

// hostWaitLimit answers the longest this process waits out a wait on a host;
// nil leaves the default, hostwait.LongestWait.
var hostWaitLimit atomic.Pointer[func() time.Duration]

// unsleptHolds counts the holds that make this process's remote calls refuse a standing host wait instead of sleeping it.
var unsleptHolds atomic.Int32

// hostProbe reports whether the host of repository answers a short call from cwd made under ctx; a test replaces it.
var hostProbe = probeHostWithLsRemote

// probeDeadline bounds the one ls-remote that probes whether a host with a standing wait answers again.
const probeDeadline = 20 * time.Second

// SetHostWaitLimit installs the function that answers the longest this process waits out the machine's wait on a host.
// A process an agent blocks on installs one, so a wait it would sit out past that bound is refused instead.
// A remote call whose host wait would end past the bound runs no git.
// It returns a *GitError with exit code -1, whose Timeout is the wait still to run.
// IsTransportFailure reads that error as owed.
// The refusal leaves the host's wait as it stands.
// limit runs only when a wait stands on the call's host, and again for each later read of that wait by the same call.
// A limit that costs much to answer should remember its answer.
// A process that installs none, such as a detached pusher or a daemon, waits at most hostwait.LongestWait in all.
// A nil limit restores that default.
func SetHostWaitLimit(limit func() time.Duration) {
	if limit == nil {
		hostWaitLimit.Store(nil)
		return
	}
	hostWaitLimit.Store(&limit)
}

// HoldHostWaitsUnslept makes every remote call of this process refuse a standing host wait instead of sleeping it.
// The hold lasts until release.
// A holder of a lock other processes queue on takes it, so no call sleeps a host wait while they wait on the lock.
// A call still probes the host first, and runs when the host answers.
// The refusal is the one SetHostWaitLimit's bound returns.
// The hold covers the whole process: a call another goroutine makes meanwhile refuses a standing wait too.
func HoldHostWaitsUnslept() (release func()) {
	unsleptHolds.Add(1)
	return func() { unsleptHolds.Add(-1) }
}

// AwaitRemoteHost waits out the machine's wait on the host that remote reaches from cwd, as a remote call to it would.
// A caller about to take a lock that its remote calls run under waits here first,
// so it sleeps no host wait under the lock.
// It runs no git but the probe of the host, and a wait past the call's limit is left standing unslept.
// The probe passes the network gate ctx carries, or else the installed one.
// A cancel of ctx ends the wait before its next sleep.
func AwaitRemoteHost(ctx context.Context, remote, cwd string) {
	repository := remoteRepository([]string{"fetch", remote}, cwd)
	_, _, _, _, _, _ = awaitHost(ctx, hostwait.HostOf(repository), repository, cwd, 0)
}

// SetHostGate is a test seam that makes every remote call of the process use gate for its host waits.
// It returns the function that restores the previous gate.
// It changes process-global state, so a test that calls it must not run in parallel.
func SetHostGate(gate hostwait.Gate) (restore func()) {
	previous := machineHostGate
	machineHostGate = func() (hostwait.Gate, error) { return gate, nil }
	return func() { machineHostGate = previous }
}

// SetHostProbe is a test seam that makes every probe of a host with a standing wait answer probe.
// It returns the function that restores the previous probe.
// It changes process-global state, so a test that calls it must not run in parallel.
func SetHostProbe(probe func(ctx context.Context, repository, cwd string) bool) (restore func()) {
	previous := hostProbe
	hostProbe = probe
	return func() { hostProbe = previous }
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

// remoteRepository returns the URL or path of the repository the remote command args reaches when run in cwd.
// The repository is the first argument after the subcommand and its options;
// a command that names none reaches origin.
// A remote name is read as the URL configured for it, the push URL for a push, and a name with no URL returns empty.
func remoteRepository(args []string, cwd string) string {
	repository := repositoryArg(args)
	if repository == "" {
		repository = defaultRemote
	}
	if !strings.ContainsAny(repository, `/\:`) {
		repository = configuredURL(repository, cwd, subcommand(args) == "push")
	}
	return repository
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
func configuredURL(name, cwd string, push bool) string {
	url, err := RemoteURL(nil, cwd, name, push)
	if err != nil {
		return ""
	}
	return url
}

// awaitHost waits out the machine's wait on host, as far as the call's limit allows.
// The limit is the installed one, hostwait.LongestWait when none is installed, and zero under HoldHostWaitsUnslept.
// Before each sleep and before a refusal it probes repository from cwd under ctx; a host that answers ends the wait.
// spent is the time earlier calls of awaitHost for the same remote call already waited, and it counts against the limit.
// It returns the gate to note the call's outcome with.
// It also returns the time of its last read of the wait, which counts as the call's start:
// a failure another process notes after that time counts this call as already in flight.
// total is spent plus the time this call waited.
// It reports gated false for an empty host or a gate that cannot be built, and the call then goes ahead unrecorded.
// A wait that cannot be read is logged, and the call goes ahead.
// A wait that ends past the limit is returned as outlasts and the call must not run.
// A wait that a cancel of ctx ends is returned as cancelled, the error of ctx, and the call must not run.
func awaitHost(ctx context.Context, host, repository, cwd string, spent time.Duration) (gate hostwait.Gate, started time.Time, gated bool, total time.Duration, outlasts *hostwait.OutlastsLimitError, cancelled error) {
	if host == "" {
		return hostwait.Gate{}, time.Time{}, false, spent, nil, nil
	}
	gate, err := machineHostGate()
	if err != nil {
		logger.Warn("gitexec: the machine's host waits cannot be located, so no call waits on them", "error", err)
		return hostwait.Gate{}, time.Time{}, false, spent, nil, nil
	}
	gate.Cancelled = ctx.Err
	limit := func() time.Duration { return max(0, hostwait.LongestWait-spent) }
	if unsleptHolds.Load() > 0 {
		limit = func() time.Duration { return 0 }
	} else if installed := hostWaitLimit.Load(); installed != nil {
		limit = func() time.Duration { return max(0, (*installed)()-spent) }
	}
	probe := func() bool { return hostProbe(ctx, repository, cwd) }
	waited, started, err := gate.Wait(host, limit, probe)
	total = spent + waited
	switch {
	case errors.As(err, &outlasts):
		return gate, started, true, total, outlasts, nil
	case err != nil && errors.Is(err, ctx.Err()):
		return gate, started, true, total, nil, err
	case err != nil:
		logger.Warn("gitexec: the machine's wait on a host is unreadable, so the call goes ahead", "host", host, "error", err)
	}
	return gate, started, true, total, nil, nil
}

// probeHostWithLsRemote reports whether the host of repository answers an ls-remote of its HEAD from cwd.
// The ls-remote runs under probeDeadline.
// A refusal from the host counts as an answer, since the network to it works.
// The probe passes the network gate ctx carries, or else the installed one,
// so a pause holds it as it holds the call it runs for.
// A wait that the carried gate's context ends runs no git and reports false, and so does a cancel of ctx.
func probeHostWithLsRemote(ctx context.Context, repository, cwd string) bool {
	args := []string{"ls-remote", repository, "HEAD"}
	_, done, holdErr := pauserecord.NetworkContext(ctx, subcommand(args))
	if holdErr != nil {
		return false
	}
	defer done()
	_, stderr, exitCode, stalled, err := runSpawning(ctx, args, cwd, "", nil, true, probeDeadline)
	if err != nil || stalled {
		return false
	}
	return exitCode == 0 || !IsTransportFailure(&GitError{Args: args, Dir: cwd, ExitCode: exitCode, Stderr: stderr})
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
