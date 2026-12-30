// gitexec.go holds the entry points that run git and the error they return.
// Run is the checked form: a non-zero git exit is returned as a *GitError, and RunStdin is Run with stdin fed to git.
// RunGit is the raw form, for call sites where a non-zero exit is an answer rather than a failure.
// Both wrap runCore, the one unexported exec core.
//
// An exec-level failure, where git could not be run at all, is returned unwrapped and never as a *GitError.
// So errors.As(err, &gitErr) reports only that git ran and rejected the call.
// A git below lym's minimum yields the floor error; no git command ran to produce it, so it is not a *GitError.
// Run's stdout is returned whenever git ran, including alongside a *GitError;
// it is empty on an exec-level failure only because git never ran.
//
// Args passed to either form are rendered verbatim into any *GitError, with no redaction;
// callers must not pass credentials in args.
// Raw call sites (RunGit, or a direct exec.Command) stay deliberate.
// PATTERN-gitrepo-client-boundary's checked-call rule keeps them so.
// A remote subcommand also runs under a deadline and a stall bound with one retry;
// see doc.go for its process-group kill and low-speed environment.

package gitexec

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Knatte18/loomyard/internal/hostwait"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/toolfloor"
)

// remoteDeadline bounds one remote git command;
// a command still running when it expires is killed.
// It is a variable only so a test can shorten it.
var remoteDeadline = 10 * time.Minute

// stallBound bounds the wait for a remote's first answer;
// a remote command that has received no packet when it passes is killed and run once more.
// It is a variable only so a test can shorten it.
var stallBound = 30 * time.Second

// startStallTimer runs check once bound has passed and returns a function that stops it.
// tracePath, the attempt's packet trace, is unused here.
// It is a variable only so a test can run check once its remote is ready.
// Waiting on a wall-clock bound would let a loaded machine spend it starting git.
var startStallTimer = func(bound time.Duration, tracePath string, check func()) (stop func() bool) {
	return time.AfterFunc(bound, check).Stop
}

// armDeadline returns the context that ends one remote attempt once deadline has passed, and its cancel.
// It is a variable only so a test can end the attempt once its remote is ready and record the deadlines armed.
// Waiting on a wall-clock deadline would sit it out in real time.
var armDeadline = func(deadline time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), deadline)
}

// spawnAgainAttempts is how many times a git the host could not start for EAGAIN is tried in all.
const spawnAgainAttempts = 4

// spawnAgainFirstDelay is the wait before the first retry of such a start;
// each later wait doubles it.
// It is a variable only so a test can shorten it.
var spawnAgainFirstDelay = 250 * time.Millisecond

// sleepBeforeRetry waits between start retries;
// it is a variable only so a test can record the waits instead of sitting them out.
var sleepBeforeRetry = time.Sleep

// runCommand runs one git child to completion;
// it is a variable only so a test can make a start fail.
var runCommand = (*exec.Cmd).Run

// remoteWaitDelay bounds the wait on output pipes after a remote git command exits or is killed.
// An orphaned helper such as git-remote-https can still hold those pipes open.
const remoteWaitDelay = 10 * time.Second

// lowSpeedEnv makes git's HTTPS transport give up on a transfer below 1000 B/s for 60 s,
// so a stalled connection fails well inside the remote deadline.
var lowSpeedEnv = []string{"GIT_HTTP_LOW_SPEED_LIMIT=1000", "GIT_HTTP_LOW_SPEED_TIME=60"}

// killReporter receives the outcome of every kill of a remote git command;
// nil drops it.
var killReporter atomic.Pointer[func(args []string, pid int, groupErr error)]

// SetKillReporter installs the function that receives the outcome of each kill of a remote git command.
// Such a command timed out, or its call was cancelled.
// The outcome is the command's args, its pid and the group kill's error, nil when the whole process group was killed.
// A nil report restores the default, which drops the outcome.
// The reporter only observes a kill after it happened and cannot change the command's result.
func SetKillReporter(report func(args []string, pid int, groupErr error)) {
	if report == nil {
		killReporter.Store(nil)
		return
	}
	killReporter.Store(&report)
}

// reportKill hands one kill's outcome to the installed reporter, if any.
func reportKill(args []string, pid int, groupErr error) {
	if report := killReporter.Load(); report != nil {
		(*report)(args, pid, groupErr)
	}
}

// GitError reports that a git command ran and exited non-zero,
// or that a remote command outlived its deadline or stalled twice and was killed.
// It carries the command that was run and the directory it ran in.
// It also carries the exit code, the stderr, and the bound that killed a remote command, if one did.
// Error renders the args, the exit code or bound, and the stderr.
// It does not render Dir.
// Args are rendered verbatim, with no redaction; callers must not pass credentials in args.
type GitError struct {
	Args     []string
	Dir      string
	ExitCode int
	Stderr   string

	// Timeout is the bound that killed a remote command, zero if none did; ExitCode is -1 when one did.
	Timeout time.Duration

	// Stalled reports that the remote sent no answer within the stall bound on both attempts;
	// Timeout is that bound.
	Stalled bool

	// HostWait reports that no git ran, since the machine's wait on the remote's host outlasts the caller's limit.
	// Timeout is the wait still to run.
	HostWait bool
}

// Error renders "git <args>: exit <code>" by default.
// It renders "git <args>: timed out after <deadline>" when the deadline killed git.
// For a stall it renders "git <args>: no answer from the remote within <stall bound>, twice".
// A call refused for a host wait past the caller's limit ran no git.
// It renders "git <args>: not run, the wait on its host runs another <wait>".
// It appends ": <trimmed stderr>" only when the trimmed stderr is non-empty.
// Each arg is rendered bare, except an empty arg or one containing a space, tab, or newline.
// Those are %q-quoted, so the boundary between adjacent args stays legible.
func (e *GitError) Error() string {
	rendered := make([]string, len(e.Args))
	for i, arg := range e.Args {
		rendered[i] = renderArg(arg)
	}

	command := strings.Join(rendered, " ")
	msg := fmt.Sprintf("git %s: exit %d", command, e.ExitCode)
	switch {
	case e.HostWait:
		msg = fmt.Sprintf("git %s: not run, the wait on its host runs another %s", command, e.Timeout)
	case e.Stalled:
		msg = fmt.Sprintf("git %s: no answer from the remote within %s, twice", command, e.Timeout)
	case e.Timeout != 0:
		msg = fmt.Sprintf("git %s: timed out after %s", command, e.Timeout)
	}

	if stderr := strings.TrimSpace(e.Stderr); stderr != "" {
		msg += ": " + stderr
	}

	return msg
}

// renderArg renders one git argument for an error message.
// It quotes the argument with %q when it is empty or contains whitespace,
// so the boundary with an adjacent argument stays legible.
func renderArg(arg string) string {
	if arg == "" || strings.ContainsAny(arg, " \t\n") {
		return fmt.Sprintf("%q", arg)
	}
	return arg
}

// floorCache holds the process's answer to the git floor check, so the version probe runs once.
type floorCache struct {
	mu   sync.Mutex
	done bool
	err  error
}

// check returns the cached answer once one exists;
// otherwise it runs probe.
// A probe error is returned and not cached, so the next call probes again.
// A recognised version line is cached with its answer, nil or the *toolfloor.FloorError.
// An unparseable line is logged once with Warn and cached as admitted.
func (c *floorCache) check(probe func() (string, error)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.done {
		return c.err
	}
	line, err := probe()
	if err != nil {
		return err
	}
	parsed, floorErr := toolfloor.CheckGit(line)
	if !parsed {
		logger.Warn("gitexec: git version line not recognised, admitting it", "line", line)
	}
	c.done = true
	c.err = floorErr
	return c.err
}

// gitFloor is the process's git floor answer.
var gitFloor floorCache

// versionProbe reports git's version line;
// it is a variable so a test injects one.
var versionProbe = probeGitVersion

// probeGitVersion runs `git --version` and returns its trimmed stdout.
// It spawns git directly, since the floor check cannot gate its own probe.
func probeGitVersion() (string, error) {
	logger.Debug("gitexec: spawn", "subcommand", "--version")
	git, err := RealGit()
	if err != nil {
		return "", err
	}
	cmd := exec.Command(git, "--version")
	cmd.Env = childEnv(nil)
	proc.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// VersionLine returns the line `git --version` prints, trimmed.
// It probes anew on every call.
func VersionLine() (string, error) {
	return probeGitVersion()
}

// checkFloor checks the git on PATH against lym's floor, probing once per process.
// It returns a *toolfloor.FloorError for a git below the floor, and the exec error, uncached, when git could not be run.
func checkFloor() error {
	return gitFloor.check(versionProbe)
}

// runCore spawns git with args in cwd and captures its output, a remote subcommand bounded by the package-wide deadline.
func runCore(ctx context.Context, args []string, cwd, stdin string, extraEnv []string) (stdout, stderr string, exitCode int, err error) {
	return runCoreWithin(ctx, args, cwd, stdin, extraEnv, remoteDeadline)
}

// runCoreWithin spawns git with args in cwd and captures its output.
// It first checks git's floor and returns that error unwrapped with exit code -1, before any spawn.
// A non-nil err means git could not be run at all (not found, permission denied, cwd invalid, …).
// It also means git is below the floor.
// A remote subcommand that outlived its deadline or stalled twice returns a *GitError with exit code -1.
// A non-zero git exit is reported as exitCode with a nil err.
// A non-empty stdin is fed to git's standard input; an empty one leaves it unset.
//
// A remote subcommand runs under deadline and a stall bound, in its own process group,
// with a low-speed limit on HTTPS transfers added to the environment;
// a local one runs unbounded.
// A remote subcommand killed for a stall runs once more, since it received nothing from the remote and so changed nothing there.
// A git the host could not start for EAGAIN is started again.
// A remote subcommand to a network host first waits out the machine's wait on that host.
// The wait ends at the call's limit, or once a probe of the host answers.
// A wait that would outlast the limit runs no git and returns a *GitError with exit code -1.
// Its Timeout is the wait still to run.
// The command's outcome starts, lengthens or clears the wait; a refusal to wait changes it not.
// The command then waits while a pause covers it, through the network gate ctx carries or else the installed one, if any.
// A wait that the carried gate's context ends runs no git and returns that context's error, wrapped, with exit code -1.
// A cancel of ctx ends a standing host wait the same way.
// A cancel of ctx also ends a remote subcommand that runs, and it is not run again.
// Such a call returns ctx's error, wrapped, with exit code -1, and says nothing of the host.
// A local subcommand runs to its end whatever ctx does, since a kill could leave its write half done.
// A remote subcommand's bounds start only once it runs.
// Every host wait of one call counts against the one limit.
// Every child gets the process environment less GIT_OPTIONAL_LOCKS and the variables that point git away from cwd.
// It then gets GIT_OPTIONAL_LOCKS=0 set, and extraEnv after all of it.
// Every child for args but a `git config` call also starts with lym's hooks directory.
// It starts with the repository's program-running config overridden too.
// The spawns on the way start without either.
// They are the floor's `--version` probe, and the config listing, `git var` and `remote get-url` where git answers.
func runCoreWithin(ctx context.Context, args []string, cwd, stdin string, extraEnv []string, deadline time.Duration) (stdout, stderr string, exitCode int, err error) {
	if floorErr := checkFloor(); floorErr != nil {
		return "", "", -1, floorErr
	}
	if !remoteSubcommands[subcommand(args)] {
		stdout, stderr, exitCode, _, err = runSpawning(ctx, args, cwd, stdin, extraEnv, false, deadline)
		return stdout, stderr, exitCode, err
	}

	repository := remoteRepository(args, cwd)
	host := hostwait.HostOf(repository)
	var (
		gate    hostwait.Gate
		started time.Time
		gated   bool
		done    func()
	)
	// The hold comes before the bounds' timers, so a command held by a pause starts its bounds only when it runs.
	// A wait another process started while a pause held the call is read again, with the call's mark dropped,
	// so no call sleeps in a host wait under the in-flight mark.
	for waited := time.Duration(0); ; {
		var outlasts *hostwait.OutlastsLimitError
		var cancelled error
		gate, started, gated, waited, outlasts, cancelled = awaitHost(ctx, host, repository, cwd, waited)
		if cancelled != nil {
			return "", "", -1, fmt.Errorf("gitexec: git %s was cancelled during a wait on its host: %w", subcommand(args), cancelled)
		}
		if outlasts != nil {
			return "", "", -1, hostWaitRefusal(args, cwd, outlasts)
		}
		var held time.Duration
		var holdErr error
		held, done, holdErr = pauserecord.NetworkContext(ctx, subcommand(args))
		if holdErr != nil {
			return "", "", -1, fmt.Errorf("gitexec: git %s was held by a pause until its call ended: %w", subcommand(args), holdErr)
		}
		if held == 0 {
			break
		}
		done()
	}
	defer done()
	stdout, stderr, exitCode, err = runRemote(ctx, args, cwd, stdin, extraEnv, deadline)
	if gated {
		noteHostOutcome(gate, host, started, args, cwd, stderr, exitCode, err)
	}
	return stdout, stderr, exitCode, err
}

// runRemote runs the remote command args under deadline and the stall bound, once more after a first stall.
// A second stall returns a *GitError whose Stalled is set.
// A cancel of ctx ends the attempt that runs and starts no other.
func runRemote(ctx context.Context, args []string, cwd, stdin string, extraEnv []string, deadline time.Duration) (stdout, stderr string, exitCode int, err error) {
	stdout, stderr, exitCode, stalled, err := runSpawning(ctx, args, cwd, stdin, extraEnv, true, deadline)
	if !stalled {
		return stdout, stderr, exitCode, err
	}
	logger.Warn("gitexec: remote sent no answer, retrying once", "subcommand", subcommand(args), "dir", cwd, "stall_bound", stallBound)
	stdout, stderr, exitCode, stalled, err = runSpawning(ctx, args, cwd, stdin, extraEnv, true, deadline)
	if stalled {
		return stdout, stderr, -1, &GitError{Args: args, Dir: cwd, ExitCode: -1, Stderr: stderr, Timeout: stallBound, Stalled: true}
	}
	return stdout, stderr, exitCode, err
}

// runSpawning starts git again after a doubling wait while it could not be started for EAGAIN.
// It makes at most a fixed number of tries in all.
// It returns the first attempt that is not such a failure, or the last one.
// Each EAGAIN failure is recorded as a spawn refusal, and each retry is logged at Warn;
// git never ran on such a failure, so a retry repeats no side effect, local or remote.
func runSpawning(ctx context.Context, args []string, cwd, stdin string, extraEnv []string, remote bool, deadline time.Duration) (stdout, stderr string, exitCode int, stalled bool, err error) {
	delay := spawnAgainFirstDelay
	for try := 1; ; try++ {
		stdout, stderr, exitCode, stalled, err = runAttempt(ctx, args, cwd, stdin, extraEnv, remote, deadline)
		if !proc.NoteSpawnAgain(err) || try == spawnAgainAttempts {
			return stdout, stderr, exitCode, stalled, err
		}
		logger.Warn("gitexec: git could not be started, retrying", "subcommand", subcommand(args), "dir", cwd, "attempt", try, "delay", delay, "error", err)
		sleepBeforeRetry(delay)
		delay *= 2
	}
}

// runAttempt spawns git once with args in cwd and captures its output and exit code.
// A remote attempt runs under deadline, in its own process group, with a low-speed limit on HTTPS transfers.
// When a stall bound shorter than deadline passes and the remote has sent no answer,
// the attempt is killed and reports stalled, with a nil err and exit code -1.
// A cancel of ctx kills a remote attempt too, and its err wraps ctx's error; an ended ctx starts none.
// git starts with the overrides that keep the repository's hooks and program-running config from running.
func runAttempt(ctx context.Context, args []string, cwd, stdin string, extraEnv []string, remote bool, deadline time.Duration) (stdout, stderr string, exitCode int, stalled bool, err error) {
	if remote && ctx.Err() != nil {
		return "", "", -1, false, cancelledError(args, ctx.Err())
	}
	logger.Debug("gitexec: spawn", "subcommand", subcommand(args), "dir", cwd)
	argv, err := confinedArgs(args, cwd)
	if err != nil {
		return "", "", -1, false, err
	}
	program, err := RealGit()
	if err != nil {
		return "", "", -1, false, err
	}

	var cmd *exec.Cmd
	var bounded context.Context
	var sawStall atomic.Bool
	if remote {
		tracePath, err := createPacketTraceFile()
		if err != nil {
			return "", "", -1, false, err
		}
		defer os.Remove(tracePath)
		env := append(append([]string(nil), lowSpeedEnv...), "GIT_TRACE_PACKET="+tracePath)

		var cancel context.CancelFunc
		bounded, cancel = armDeadline(deadline)
		defer cancel()
		defer context.AfterFunc(ctx, cancel)()
		cmd = exec.CommandContext(bounded, program, argv...)
		cmd.WaitDelay = remoteWaitDelay
		cmd.Env = childEnv(append(env, extraEnv...))
		proc.ConfigureGroupKill(cmd, func(pid int, groupErr error) {
			reportKill(args, pid, groupErr)
		})
		if stallBound < deadline {
			// git writes the packet trace's first line only once the remote's first packet arrives,
			// so an empty trace at the bound means the remote never answered.
			stopStallTimer := startStallTimer(stallBound, tracePath, func() {
				if info, statErr := os.Stat(tracePath); statErr == nil && info.Size() == 0 {
					sawStall.Store(true)
					cancel()
				}
			})
			defer stopStallTimer()
		}
	} else {
		cmd = exec.Command(program, argv...)
		cmd.Env = childEnv(extraEnv)
	}
	cmd.Dir = cwd
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}

	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf

	proc.HideWindow(cmd)

	runErr := runCommand(cmd)

	if runErr != nil && sawStall.Load() {
		return outBuf.String(), errBuf.String(), -1, true, nil
	}
	if runErr != nil && bounded != nil && bounded.Err() != nil {
		if ctx.Err() != nil {
			return outBuf.String(), errBuf.String(), -1, false, cancelledError(args, ctx.Err())
		}
		return outBuf.String(), errBuf.String(), -1, false, &GitError{Args: args, Dir: cwd, ExitCode: -1, Stderr: errBuf.String(), Timeout: deadline}
	}
	exitCode = 0
	if errors.Is(runErr, exec.ErrWaitDelay) && cmd.ProcessState != nil {
		exitCode = cmd.ProcessState.ExitCode()
	} else if exitErr, ok := runErr.(*exec.ExitError); ok {
		exitCode = exitErr.ExitCode()
	} else if runErr != nil {
		return "", "", -1, false, runErr
	}
	return outBuf.String(), errBuf.String(), exitCode, false, nil
}

// cancelledError returns the error of the remote command args whose call ended with cause, its context's error.
// It is no *GitError, since git did not answer.
func cancelledError(args []string, cause error) error {
	return fmt.Errorf("gitexec: git %s ended with its cancelled call: %w", subcommand(args), cause)
}

// createPacketTraceFile makes an empty file for git to trace its packets into and returns its path.
// The caller removes the file.
func createPacketTraceFile() (string, error) {
	trace, err := lymtemp.CreateTemp("git-packet-trace-*")
	if err != nil {
		return "", fmt.Errorf("create the git trace file: %w", err)
	}
	if err := trace.Close(); err != nil {
		os.Remove(trace.Name())
		return "", fmt.Errorf("close the git trace file: %w", err)
	}
	return trace.Name(), nil
}

// noOptionalLocksEnv stops a read-only git command, such as `git status`, from taking the index lock.
// The command takes that lock only to write back a refreshed stat cache.
// It runs under no lym lock,
// so its index lock would otherwise fail a concurrent `git add` with "index.lock: File exists".
const noOptionalLocksEnv = "GIT_OPTIONAL_LOCKS=0"

// repositoryEnv are the variables that point git away from what its directory names:
// at another repository, worktree, index, object store or ref namespace.
// Git sets some of them for the hooks it runs.
var repositoryEnv = []string{
	"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE",
	"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE",
}

// childEnv returns the process environment minus repositoryEnv and GIT_OPTIONAL_LOCKS.
// It then appends noOptionalLocksEnv and extra.
// Dropping repositoryEnv makes a git child follow the directory it runs in;
// one command then never reads one repository and writes another.
func childEnv(extra []string) []string {
	environ := os.Environ()
	env := make([]string, 0, len(environ)+1+len(extra))
	for _, entry := range environ {
		name, _, _ := strings.Cut(entry, "=")
		if name == "GIT_OPTIONAL_LOCKS" || slices.Contains(repositoryEnv, name) {
			continue
		}
		env = append(env, entry)
	}
	env = append(env, noOptionalLocksEnv)
	return append(env, extra...)
}

// RunGit runs a git command and returns its stdout, stderr and exit code.
// A non-zero exit is returned as the exit code, not as an error.
// A git below lym's floor returns the *toolfloor.FloorError with exit code -1, which is not a *GitError.
// A remote command that outlives its deadline or stalls twice returns a *GitError with a non-zero Timeout;
// git did not exit on its own.
func RunGit(args []string, cwd string) (stdout, stderr string, exitCode int, err error) {
	return RunGitContext(context.Background(), args, cwd)
}

// RunGitContext runs a git command and returns its stdout, stderr and exit code, a non-zero exit being the exit code.
// A remote command waits at the network gate ctx carries, ahead of the process's installed gate.
// A wait that the carried gate's context ends runs no git and returns that context's error, wrapped, with exit code -1.
// A cancel of ctx ends a remote command that runs the same way, and never a local one.
// A git below lym's floor returns the *toolfloor.FloorError with exit code -1, which is not a *GitError.
// A remote command that outlives its deadline or stalls twice returns a *GitError with a non-zero Timeout.
func RunGitContext(ctx context.Context, args []string, cwd string) (stdout, stderr string, exitCode int, err error) {
	stdout, stderr, exitCode, err = runCore(ctx, args, cwd, "", nil)
	if err != nil {
		return "", "", -1, err
	}
	return stdout, stderr, exitCode, nil
}

// Run runs a git command and returns its stdout, treating a non-zero exit as a failure.
// A non-zero exit returns a *GitError, which errors.As recovers, and means git ran and rejected the command.
// Any other failure to run git returns the raw underlying error, never wrapped in a *GitError.
// stdout is returned whenever git ran, including alongside a *GitError;
// it is empty on an exec-level failure only because git never ran.
// A git below lym's floor returns the *toolfloor.FloorError, which is not a *GitError, since no git command ran.
// A remote command that outlives its deadline or stalls twice returns a *GitError with a non-zero Timeout;
// git did not exit on its own.
func Run(args []string, cwd string) (string, error) {
	return RunStdin(args, cwd, "")
}

// RunContext runs a git command and returns its stdout, treating a non-zero exit as a *GitError beside that stdout.
// A remote command waits at the network gate ctx carries, ahead of the process's installed gate.
// A wait that the carried gate's context ends runs no git and returns that context's error, wrapped.
// A cancel of ctx ends a remote command that runs the same way, and never a local one.
// Any other failure to run git returns the raw underlying error, and a git below lym's floor the *toolfloor.FloorError.
func RunContext(ctx context.Context, args []string, cwd string) (string, error) {
	return runWithStdinAndEnv(ctx, args, cwd, "", nil)
}

// RunWithinContext runs a git command and returns its stdout, bounding a remote command by deadline.
// The deadline replaces the package-wide bound.
// A remote command waits at the network gate ctx carries, ahead of the process's installed gate, before its bound starts.
// A wait that the carried gate's context ends runs no git and returns that context's error, wrapped.
// A cancel of ctx ends a remote command that runs the same way, and never a local one.
// A local command ignores deadline, and a deadline at or under the stall bound leaves the stall check unarmed.
// A non-zero exit is returned as a *GitError beside the stdout git wrote.
func RunWithinContext(ctx context.Context, args []string, cwd string, deadline time.Duration) (string, error) {
	stdout, stderr, exitCode, err := runCoreWithin(ctx, args, cwd, "", nil, deadline)
	return checkedResult(args, cwd, stdout, stderr, exitCode, err)
}

// RunStdin runs a git command with stdin fed to git's standard input.
// It is for a command such as `cat-file --batch-check` that reads its operands there.
// A non-zero exit is returned as a *GitError beside the stdout git wrote;
// a git that could not run returns the raw error, and a git below lym's floor returns the *toolfloor.FloorError.
// A remote command that outlives its deadline or stalls twice returns a *GitError with a non-zero Timeout.
// An empty stdin leaves git's standard input unset.
func RunStdin(args []string, cwd, stdin string) (string, error) {
	return runWithStdinAndEnv(context.Background(), args, cwd, stdin, nil)
}

// RunWithEnv runs a git command with extraEnv appended to the child's environment.
// Each entry has the form NAME=value and comes after the variables gitexec sets.
// It gives a local git child a variable such as GIT_INDEX_FILE.
// A non-zero exit is returned as a *GitError beside the stdout git wrote.
// A git that could not run returns the raw error.
func RunWithEnv(args []string, cwd string, extraEnv []string) (string, error) {
	return RunWithEnvContext(context.Background(), args, cwd, extraEnv)
}

// RunWithEnvContext runs a git command with extraEnv appended to the child's environment.
// Each entry has the form NAME=value and comes after the variables gitexec sets.
// A remote command waits at the network gate ctx carries, ahead of the process's installed gate.
// A cancel of ctx ends that wait and a remote command that runs, and never a local one.
// A non-zero exit is returned as a *GitError beside the stdout git wrote.
func RunWithEnvContext(ctx context.Context, args []string, cwd string, extraEnv []string) (string, error) {
	return runWithStdinAndEnv(ctx, args, cwd, "", extraEnv)
}

// runWithStdinAndEnv runs a git command with stdin and extraEnv, a remote one through the network gate ctx carries;
// a non-zero exit is returned as a *GitError beside the stdout git wrote.
func runWithStdinAndEnv(ctx context.Context, args []string, cwd, stdin string, extraEnv []string) (string, error) {
	stdout, stderr, exitCode, err := runCore(ctx, args, cwd, stdin, extraEnv)
	return checkedResult(args, cwd, stdout, stderr, exitCode, err)
}

// checkedResult turns one run's outcome into the checked form's answer:
// the raw error of a git that could not run, or a *GitError beside the stdout for a non-zero exit.
func checkedResult(args []string, cwd, stdout, stderr string, exitCode int, err error) (string, error) {
	if err != nil {
		return "", err
	}
	if exitCode != 0 {
		return stdout, &GitError{Args: args, Dir: cwd, ExitCode: exitCode, Stderr: stderr}
	}
	return stdout, nil
}
