// runner.go runs many local git commands through one wrapper start.
// The wrapper starts a POSIX shell once, which runs each git it is handed and answers its exit status.

package gitexec

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// Wrap maps a program and its arguments onto the program and arguments that run it wrapped.
// Its third result holds NAME=value entries for the wrapper's own environment.
type Wrap func(program string, args []string) (string, []string, []string)

// runnerShell is the POSIX shell a Runner's wrapper starts.
const runnerShell = "sh"

// runnerReady is the line the runner's shell prints once it reads requests.
const runnerReady = "ready"

// runnerScript is the runner's shell: $1 is the spool directory.
// Its first line of input is a secret, which it holds only in variables it does not export.
// Each request line is the secret and the request's name.
// For each, it runs that request's script with the request's input and output files.
// It then answers the secret, the name and the exit status on a line.
// A request line without the secret ends the shell with a failure before it runs any script.
// Inside a PID namespace of the wrapper's own, the shell's parent is the namespace's init, PID 1.
// There it kills every other process of the namespace but the init after each git.
// Nothing a git leaves behind so outlives that git.
// The parent is read once, at the start, when it is the live process that started the shell.
// Outside such a namespace that parent is never PID 1, so nothing is killed there.
const runnerScript = `spool=$1
own_namespace=
if [ "$PPID" = 1 ]; then own_namespace=1; fi
unset secret key
IFS= read -r secret || exit 1
echo ` + runnerReady + `
while read -r key n; do
	if [ "$key" != "$secret" ]; then exit 1; fi
	sh "$spool/$n.sh" <"$spool/$n.in" >"$spool/$n.out" 2>"$spool/$n.err"
	status=$?
	if [ -n "$own_namespace" ]; then kill -s KILL -- -1 2>/dev/null; fi
	echo "$secret $n $status"
done
`

// The suffixes of a request's files in the spool directory.
const (
	requestScriptSuffix = ".sh"
	requestInputSuffix  = ".in"
	requestOutputSuffix = ".out"
	requestErrorSuffix  = ".err"
)

// requestFilePrefix opens the name of each request file in the spool directory.
const requestFilePrefix = "git-run-"

// envName matches a variable name a request's script can export.
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Runner runs local git commands, one at a time, inside one long-lived start of a wrapper such as a confinement.
// A wrapper whose start costs far more than git is so started once for many commands.
// The wrapper runs a POSIX shell, which the Runner hands each command through files in a spool directory.
// The wrapper's variables are added to the shell's environment.
// Each command takes lym's hooks directory and overrides.
// The shell starts at the first Run, or at Start, under tenter's freeze verb when a git child would.
// A Run that finds a git child would now run under the verb, while the shell does not, starts another shell under it.
// The shell and every git it runs write the spool directory, so the Runner opens its files without following a link;
// that needs Linux.
// A process a git starts can open the shell's pipes, so every request and answer line carries a secret of that start.
// The secret holds only while the kernel refuses such a process the shell's memory.
// Yama's ptrace_scope of 1 or more refuses it.
// It also takes a PID namespace of the wrapper's own, such as tenter's.
// There the shell ends every process a git left before that process can read the next request line.
// It is safe for concurrent use, running one command at a time, and the caller must call Close.
type Runner struct {
	wrap       Wrap
	keptEnv    func(env []string) []string
	dir        string
	spool      string
	startLimit time.Duration

	mu       sync.Mutex
	cmd      *exec.Cmd
	requests io.WriteCloser
	answers  *bufio.Reader
	stderr   bytes.Buffer
	// secret marks the running shell's request and answer lines.
	secret string
	frozen bool
	next   int
	// broken is why the shell can take no more requests, nil while it can.
	broken error
}

// NewRunner returns a Runner whose shell wrap starts from dir.
// keptEnv answers which entries of a command's extra environment a start of the wrapper would pass on to git;
// nil passes on every entry.
// spool is a directory private to this Runner, which the shell and every git it runs may write.
// startLimit bounds the wait for a started shell to read requests.
// It performs no I/O.
func NewRunner(wrap Wrap, keptEnv func(env []string) []string, dir, spool string, startLimit time.Duration) *Runner {
	return &Runner{wrap: wrap, keptEnv: keptEnv, dir: dir, spool: spool, startLimit: startLimit}
}

// Start starts the Runner's shell, unless it already runs.
// The error of a shell that exits before it reads requests holds a *GitError with its exit status and standard error,
// or a *FreezeRefusedError when tenter's freeze verb refused it.
// A shell not ready within the Runner's start limit is an error matching tenting.ErrCheckTimedOut.
func (r *Runner) Start() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.start()
}

// runnerStartError reports a Runner's shell that did not start.
// It names no git command, since the shell runs none before it is ready.
type runnerStartError struct {
	dir   string
	cause error
}

// Error renders the start's directory and why the shell stopped.
func (e *runnerStartError) Error() string {
	reason := e.cause.Error()
	var gitErr *GitError
	var refused *FreezeRefusedError
	switch {
	case errors.As(e.cause, &gitErr):
		reason = fmt.Sprintf("exit %d: %s", gitErr.ExitCode, strings.TrimSpace(gitErr.Stderr))
	case errors.As(e.cause, &refused):
		reason = fmt.Sprintf("`%s %s %s` refused it: %s", tenting.HostCommand, tenting.Program, freezeVerb, strings.TrimSpace(refused.Stderr))
	}
	return fmt.Sprintf("gitexec: start the git runner in %s: %s", e.dir, reason)
}

// Unwrap returns why the shell stopped.
func (e *runnerStartError) Unwrap() error {
	return e.cause
}

// start starts the shell unless it runs.
func (r *Runner) start() error {
	if r.broken != nil {
		return r.broken
	}
	if r.cmd != nil {
		return nil
	}
	delay := spawnAgainFirstDelay
	for try := 1; ; try++ {
		err := r.startOnce()
		if !proc.NoteSpawnAgain(err) || try == spawnAgainAttempts {
			if err == nil {
				return nil
			}
			startErr := &runnerStartError{dir: r.dir, cause: err}
			// A refusal of the freeze verb passes once what it refused for ends, so a later Run starts again.
			var refused *FreezeRefusedError
			if !errors.As(err, &refused) {
				r.broken = startErr
			}
			return startErr
		}
		logger.Warn("gitexec: the git runner could not be started, retrying", "dir", r.dir, "attempt", try, "delay", delay, "error", err)
		sleepBeforeRetry(delay)
		delay *= 2
	}
}

// startOnce starts the shell through the wrapper.
// A wrapper tenter refused because its binary was replaced on disk meanwhile is started again.
func (r *Runner) startOnce() error {
	program, argv, wrapperEnv := r.wrap(runnerShell, []string{"-c", runnerScript, runnerShell, r.spool})
	return tenting.StartThroughReplacement(program, func() error {
		return r.startShell(program, argv, wrapperEnv)
	})
}

// startShell makes one start of the shell, which wrapper runs with argv, and waits for its ready line.
func (r *Runner) startShell(wrapper string, argv, wrapperEnv []string) error {
	program, programArgs, frozen, err := gitCommandLine(wrapper, argv)
	if err != nil {
		return err
	}
	cmd := exec.Command(program, programArgs...)
	cmd.Dir = r.dir
	cmd.Env = append(childEnv(nil), wrapperEnv...)
	r.stderr.Reset()
	cmd.Stderr = &r.stderr
	requests, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("gitexec: open the git runner's request pipe: %w", err)
	}
	answers, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("gitexec: open the git runner's answer pipe: %w", err)
	}
	proc.HideWindow(cmd)
	logger.Info("gitexec: spawning a git runner", "exe", program, "dir", r.dir, "frozen", frozen)
	if err := cmd.Start(); err != nil {
		return err
	}
	r.cmd, r.requests, r.answers, r.frozen = cmd, requests, bufio.NewReader(answers), frozen
	r.secret = rand.Text()
	// The write fails only for a shell that exited, which the read of its ready line reports.
	_, _ = io.WriteString(requests, r.secret+"\n")
	// The answer pipe is closed too, since a process the killed one started can hold it open.
	limit := time.AfterFunc(r.startLimit, func() {
		_ = cmd.Process.Kill()
		_ = answers.Close()
	})
	line, err := r.answers.ReadString('\n')
	if !limit.Stop() {
		// Such a process can hold the standard error open too, which Wait would otherwise wait on.
		cmd.WaitDelay = time.Second
		ended := r.endedShell(nil, "start")
		return fmt.Errorf("gitexec: the shell was not ready within %s: %w: %v", r.startLimit, tenting.ErrCheckTimedOut, ended)
	}
	if err == nil && line == runnerReady+"\n" {
		return nil
	}
	return r.endedShell(nil, "start")
}

// endedShell waits for a shell that stopped answering and forgets it.
// It returns why the shell stopped, reported against args and the step it stopped at.
func (r *Runner) endedShell(args []string, step string) error {
	r.requests.Close()
	waitErr := r.cmd.Wait()
	r.cmd = nil
	logger.Info("gitexec: the git runner ended", "dir", r.dir, "step", step, "error", waitErr)
	exitCode := -1
	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) {
		exitCode = exitErr.ExitCode()
	}
	stderr := r.stderr.String()
	switch {
	case r.frozen && freezeStartRefusedForEAGAIN(exitCode, stderr):
		return fmt.Errorf("gitexec: `%s %s %s` could not start the git runner: %s: %w",
			tenting.HostCommand, tenting.Program, freezeVerb, strings.TrimSpace(stderr), syscall.EAGAIN)
	case r.frozen && exitCode == freezeRefusedStatus:
		return &FreezeRefusedError{Args: args, Dir: r.dir, Stderr: stderr}
	case exitCode > 0:
		return &GitError{Args: args, Dir: r.dir, ExitCode: exitCode, Stderr: stderr}
	}
	return fmt.Errorf("gitexec: the git runner in %s ended at its %s without an answer: %v: %s", r.dir, step, waitErr, strings.TrimSpace(stderr))
}

// Run runs a local git command in cwd through the Runner's shell, and returns its stdout.
// stdin is fed to git's standard input.
// git gets the entries of extraEnv the Runner's keptEnv answers, each of whose names must be a shell variable name.
// A non-zero exit is returned as a *GitError beside the stdout.
// A git that could not run returns the raw error, and a git below lym's floor returns the *toolfloor.FloorError.
// A subcommand that reaches a remote is refused.
// A shell that cannot start, or that ended unasked, fails every later Run.
// A start tenter's freeze verb refused is the exception: the next Run starts again.
func (r *Runner) Run(args []string, cwd, stdin string, extraEnv []string) (string, error) {
	if r.keptEnv != nil {
		extraEnv = r.keptEnv(extraEnv)
	}
	if remoteSubcommands[subcommand(args)] {
		return "", fmt.Errorf("gitexec: `git %s` reaches a remote, which no wrapped git child does; way forward: run it unwrapped with gitexec.Run", subcommand(args))
	}
	if err := checkFloor(); err != nil {
		return "", err
	}
	argv, err := confinedArgs(args, cwd)
	if err != nil {
		return "", err
	}
	// A directory git cannot start in is the start's error, as for a child of its own, and no exit of git's.
	info, err := os.Stat(cwd)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", &os.PathError{Op: "chdir", Path: cwd, Err: syscall.ENOTDIR}
	}
	script, err := requestScript(argv, cwd, extraEnv)
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.endUnfrozenShell(); err != nil {
		return "", err
	}
	if err := r.start(); err != nil {
		return "", err
	}
	logger.Debug("gitexec: run through the git runner", "subcommand", subcommand(args), "dir", cwd)
	stdout, stderr, exitCode, err := r.exchange(args, script, stdin)
	return checkedResult(args, cwd, stdout, stderr, exitCode, err)
}

// requestScript returns the shell script that runs git with argv in cwd, with extraEnv exported.
func requestScript(argv []string, cwd string, extraEnv []string) (string, error) {
	var script strings.Builder
	for _, entry := range extraEnv {
		name, value, _ := strings.Cut(entry, "=")
		if !envName.MatchString(name) {
			return "", fmt.Errorf("gitexec: %q names no shell variable, so the git runner cannot set it", entry)
		}
		fmt.Fprintf(&script, "export %s=%s\n", name, shellQuote(value))
	}
	fmt.Fprintf(&script, "cd -- %s || exit 126\nexec git", shellQuote(cwd))
	for _, arg := range argv {
		script.WriteString(" " + shellQuote(arg))
	}
	script.WriteString("\n")
	return script.String(), nil
}

// exchange hands the shell one request and reads its answer, its output and its error output.
func (r *Runner) exchange(args []string, script, stdin string) (stdout, stderr string, exitCode int, err error) {
	r.next++
	name := requestFilePrefix + strconv.Itoa(r.next)
	files := []string{name + requestScriptSuffix, name + requestInputSuffix, name + requestOutputSuffix, name + requestErrorSuffix}
	defer func() {
		for _, file := range files {
			if removeErr := fsx.RemoveBelow(r.spool, file); removeErr != nil {
				err = errors.Join(err, removeErr)
			}
		}
	}()
	if err := r.writeSpoolFile(files[0], script); err != nil {
		return "", "", -1, err
	}
	if err := r.writeSpoolFile(files[1], stdin); err != nil {
		return "", "", -1, err
	}
	if _, err := io.WriteString(r.requests, r.secret+" "+name+"\n"); err != nil {
		r.broken = r.endedShell(args, "request")
		return "", "", -1, r.broken
	}
	line, readErr := r.answers.ReadString('\n')
	status, found := strings.CutPrefix(strings.TrimSuffix(line, "\n"), r.secret+" "+name+" ")
	if readErr != nil || !found {
		r.broken = r.endedShell(args, "answer")
		return "", "", -1, r.broken
	}
	if exitCode, err = strconv.Atoi(status); err != nil {
		return "", "", -1, fmt.Errorf("gitexec: the git runner answered the status %q: %w", status, err)
	}
	if stdout, err = r.readSpoolFile(files[2]); err != nil {
		return "", "", -1, err
	}
	if stderr, err = r.readSpoolFile(files[3]); err != nil {
		return "", "", -1, err
	}
	return stdout, stderr, exitCode, nil
}

// writeSpoolFile creates the file name in the spool directory, holding content, in place of any file there.
func (r *Runner) writeSpoolFile(name, content string) (err error) {
	if err := fsx.RemoveBelow(r.spool, name); err != nil {
		return err
	}
	file, err := fsx.OpenBelow(r.spool, name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("gitexec: create the git runner's %s: %w", name, err)
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if _, err := io.WriteString(file, content); err != nil {
		return fmt.Errorf("gitexec: write the git runner's %s: %w", name, err)
	}
	return nil
}

// readSpoolFile returns the content of the file name in the spool directory.
func (r *Runner) readSpoolFile(name string) (string, error) {
	file, err := fsx.OpenBelow(r.spool, name, os.O_RDONLY, 0)
	if err != nil {
		return "", fmt.Errorf("gitexec: open the git runner's %s: %w", name, err)
	}
	defer file.Close()
	content, err := io.ReadAll(file)
	if err != nil {
		return "", fmt.Errorf("gitexec: read the git runner's %s: %w", name, err)
	}
	return string(content), nil
}

// endUnfrozenShell ends a running shell that is outside tenter's freeze verb once a git child would run under it.
func (r *Runner) endUnfrozenShell() error {
	if r.cmd == nil || r.frozen || r.broken != nil {
		return nil
	}
	_, _, frozen, err := gitCommandLine(runnerShell, nil)
	if err != nil || !frozen {
		return err
	}
	return r.end("freeze")
}

// Suspend ends the Runner's shell, once its running command has ended, and keeps the Runner usable:
// the next Run starts another.
// A caller suspends a Runner before a wait on a process that the shell's start may hold frozen.
func (r *Runner) Suspend() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.end("suspend")
}

// Close ends the Runner's shell, once its running command has ended, and waits for it.
// A Runner whose shell never started has nothing to end.
func (r *Runner) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.broken == nil {
		r.broken = errors.New("gitexec: the git runner is closed")
	}
	return r.end("close")
}

// end closes a running shell's requests and waits for it, for the reason step names.
func (r *Runner) end(step string) error {
	if r.cmd == nil {
		return nil
	}
	r.requests.Close()
	err := r.cmd.Wait()
	r.cmd = nil
	logger.Info("gitexec: the git runner ended", "dir", r.dir, "step", step, "error", err)
	if err != nil {
		return fmt.Errorf("gitexec: end the git runner in %s: %w: %s", r.dir, err, strings.TrimSpace(r.stderr.String()))
	}
	return nil
}
