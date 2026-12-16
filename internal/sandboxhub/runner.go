// runner.go answers an admitted request on the host, cutting each output at one cap.
// It runs the row's lym child in the sandbox with a closed environment, no standard input and no terminal.
// It reads the records row in process.

package sandboxhub

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

// OutputCap is the most bytes of standard output, and of standard error, an answer carries before its cut mark.
const OutputCap = 8 << 20

// cutMark ends an output cut at the cap.
var cutMark = fmt.Sprintf("\n[output cut at %d bytes]\n", OutputCap)

// agentPolicyEnvNames are the variables the shipped agent policy keeps for a tented session, its LYM_* left out.
// A name ending in `*` keeps every variable whose name opens with the text before it.
var agentPolicyEnvNames = []string{
	"PATH", "HOME", "USER", "LOGNAME", "SHELL", "TERM", "COLORTERM", "LANG", "LC_*", "TZ",
	"XDG_STATE_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "MSBUILDDISABLENODEREUSE", "DOTNET_CLI_USE_MSBUILD_SERVER",
	"GOPATH", "GOFLAGS", "GOTOOLCHAIN", "TMPDIR",
}

// sessionEnvNames are the variables that locate the user's session and hold no secret.
var sessionEnvNames = []string{"SSH_AUTH_SOCK", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS", "TMUX_TMPDIR", "DISPLAY", "WAYLAND_DISPLAY"}

// keptEnvNames are the variables a sandbox child keeps from the runner's environment.
var keptEnvNames = append(slices.Clone(agentPolicyEnvNames), sessionEnvNames...)

// Result is the answer to an admitted request.
type Result struct {
	// ExitStatus is the child's exit status, zero for the records row.
	ExitStatus int
	// Stdout and Stderr are the child's outputs, each ending with the cut mark when it passed the output cap.
	Stdout []byte
	Stderr []byte
	// StdoutCut and StderrCut mark an output cut at that cap.
	StdoutCut bool
	StderrCut bool
}

// ChildEnv builds the environment of a sandbox child from environ, the runner's own.
// It keeps the variables the shipped agent policy keeps, its LYM_* left out, and those that locate the user's session.
// It sets the strand name to caller, so the child's own sandbox guards see the caller.
// No other variable passes, so no token of the runner and no variable a config marker could expand reaches the child.
func ChildEnv(environ []string, caller string) []string {
	var env []string
	for _, entry := range environ {
		name, _, _ := strings.Cut(entry, "=")
		if slices.ContainsFunc(keptEnvNames, func(kept string) bool { return keepsEnvName(kept, name) }) {
			env = append(env, entry)
		}
	}
	return append(env, agentname.StrandNameEnv+"="+caller)
}

// keepsEnvName reports whether the kept name, or prefix ending in `*`, keeps the variable name.
func keepsEnvName(kept, name string) bool {
	if prefix, isPrefix := strings.CutSuffix(kept, "*"); isPrefix {
		return strings.HasPrefix(name, prefix)
	}
	return name == kept
}

// Run answers admission for caller, the placed strand name.
// It reads the records row in process, and runs any other row as a lym child, waiting for its end.
// A child's non-zero exit is its answer's status, not an error;
// an error is a refusal of the records row or a child that could not start.
func Run(ctx context.Context, caller string, admission Admission) (Result, error) {
	stdout, stderr := &cappedBuffer{}, &cappedBuffer{}
	if admission.Row.Place == PlaceInProcess {
		if err := readRecords(stdout, admission.HubPath, admission.Slug, admission.RecordsPath); err != nil {
			return Result{}, err
		}
		return answer(0, stdout, stderr), nil
	}
	binary, err := selfexec.LymBinary()
	if err != nil {
		return Result{}, fmt.Errorf("sandbox: resolve the lym binary: %w; way forward: re-run", err)
	}
	dir, err := childDir(admission)
	if err != nil {
		return Result{}, err
	}
	child := exec.CommandContext(ctx, binary, admission.Args...)
	child.Dir = dir
	child.Env = ChildEnv(os.Environ(), caller)
	child.Stdout, child.Stderr = stdout, stderr
	// A new session holds no controlling terminal, and a nil Stdin reads the null device.
	proc.Detach(child)
	logger.Info("sandbox: start the row's lym child", "hub", admission.Target, "row", admission.Row.ID, "dir", dir, "caller", caller)
	runErr := child.Run()
	status := 0
	if runErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(runErr, &exitErr) {
			return Result{}, fmt.Errorf("sandbox: run the row %s on %s: %w; way forward: re-run", admission.Row.ID, admission.Target, runErr)
		}
		status = exitErr.ExitCode()
	}
	logger.Info("sandbox: the row's lym child ended", "hub", admission.Target, "row", admission.Row.ID, "status", status)
	return answer(status, stdout, stderr), nil
}

// childDir answers the directory the admitted row's child runs in: the anchor of the prime or of the slug's worktree.
func childDir(admission Admission) (string, error) {
	var location *lymcwd.Location
	var err error
	if admission.Row.Place == PlaceTaskWorktree {
		location, err = lymcwd.NamedWorktree(admission.HubPath, admission.Slug)
	} else {
		location, err = primeOf(admission.HubPath)
	}
	if err != nil {
		return "", fmt.Errorf("sandbox: locate the worktree the row %s runs in: %w; way forward: re-run", admission.Row.ID, err)
	}
	return location.AnchorPath(), nil
}

// answer builds the Result of status and the two outputs.
func answer(status int, stdout, stderr *cappedBuffer) Result {
	return Result{
		ExitStatus: status,
		Stdout:     stdout.bytes(),
		Stderr:     stderr.bytes(),
		StdoutCut:  stdout.cut,
		StderrCut:  stderr.cut,
	}
}

// cappedBuffer keeps the bytes written to it up to the output cap and drops the rest, marking the cut.
// It never fails a write, so a child writing past the cap runs on to its end.
type cappedBuffer struct {
	buffer bytes.Buffer
	cut    bool
}

// Write implements io.Writer, keeping what fits under the cap.
func (b *cappedBuffer) Write(p []byte) (int, error) {
	room := OutputCap - b.buffer.Len()
	if len(p) > room {
		b.buffer.Write(p[:room])
		b.cut = true
		return len(p), nil
	}
	b.buffer.Write(p)
	return len(p), nil
}

// bytes answers what the buffer kept, ending with the cut mark when it cut.
func (b *cappedBuffer) bytes() []byte {
	if b.cut {
		return append(slices.Clone(b.buffer.Bytes()), cutMark...)
	}
	return b.buffer.Bytes()
}
