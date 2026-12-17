// renamecheck.go runs the language.rename_checks commands that prove the hub's rename tools run on this machine.

package languageconfig

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/verifyrun"
)

// renameCheckTimeout bounds one rename check command.
// A first run may fetch the tool and an interpreter for it before it answers.
const renameCheckTimeout = 10 * time.Minute

// renameCheckOutputTail is the most bytes of a failed check's output a refusal quotes, counted from the end.
// It is small enough that a stop reason clipped to a few hundred bytes still shows the output's last lines.
const renameCheckOutputTail = 200

// ErrRenameToolUnrunnable marks a rename check command that did not exit 0.
var ErrRenameToolUnrunnable = errors.New("the hub's rename tool does not run on this machine")

// ErrRenameCheckUnconfined marks a rename check that did not run because the tenter it runs in could not be resolved.
// It says nothing about the rename tool, and the error that wraps it names its own way forward.
var ErrRenameCheckUnconfined = errors.New("resolve the tenter the check runs in")

// RenameCheckRunner runs one rename check command with dir as its working directory.
// It returns the command's exit code and its combined output;
// err is non-nil only when the command could not run to an exit, as on a failed start or a timeout.
// An exit code of -1 with a nil err means a signal killed the command.
type RenameCheckRunner func(command, dir string) (exitCode int, output string, err error)

// RunRenameCheck runs command through the platform shell from dir, with the parent's environment.
// It stops the command's process group once the command outruns its timeout and returns the timeout as err.
func RunRenameCheck(command, dir string) (int, string, error) {
	return runRenameCheckIn(nil, command, dir)
}

// RenameCheckRunnerWithEnv returns a runner whose commands get the parent's environment and the entries of vars.
// They run inside the tenter confine returns, since a check runs the worktree's code.
// Each entry is NAME=value and replaces an inherited one of its name.
// The .NET build-server switches are set last, so a check that builds leaves no build server behind.
// The entries and the switches are set inside tenter too, which passes on only the variables its policy keeps.
// vars and confine are called before each command, and an error of either is returned as err without running it;
// an error of confine matches ErrRenameCheckUnconfined.
// The command is bounded by the same timeout as one run with the parent's environment alone.
func RenameCheckRunnerWithEnv(vars func() ([]string, error), confine func() (tenting.Confinement, error)) RenameCheckRunner {
	return func(command, dir string) (int, string, error) {
		entries, err := vars()
		if err != nil {
			return -1, "", fmt.Errorf("load the check's environment: %w", err)
		}
		confinement, err := confine()
		if err != nil {
			return -1, "", fmt.Errorf("%w: %w", ErrRenameCheckUnconfined, err)
		}
		set := slices.Clone(entries)
		for _, v := range proc.BuildServerOffEnv {
			set = append(set, v.Name+"="+v.Value)
		}
		return runRenameCheckIn(append(tenting.StripGitShimEnv(os.Environ()), set...), confinement.LineWithEnv(shell.Posix(), command, set), dir)
	}
}

// runRenameCheckIn runs command from dir under the timeout, with env as verifyrun.Run takes it.
func runRenameCheckIn(env []string, command, dir string) (int, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), renameCheckTimeout)
	defer cancel()
	var out bytes.Buffer
	code, err := verifyrun.Run(ctx, command, dir, env, &out)
	return code, out.String(), err
}

// CheckRenameTools runs each of checks in order through run from dir and stops at the first that fails.
// A check fails when it exits non-zero or cannot run to an exit.
// Its error wraps ErrRenameToolUnrunnable and names the command, the directory and the exit code or cause.
// For a non-zero exit it also quotes the tail of the command's output.
// It does the same for an exit code of -1 with no error, which it words as a kill by a signal.
// A check whose error matches ErrRenameCheckUnconfined never ran,
// so its error keeps that match and does not wrap ErrRenameToolUnrunnable.
// An empty checks runs nothing and returns nil.
func CheckRenameTools(checks []string, dir string, run RenameCheckRunner) error {
	key := RenameChecksKeyName()
	for _, command := range checks {
		code, output, err := run(command, dir)
		if errors.Is(err, ErrRenameCheckUnconfined) {
			return fmt.Errorf("%s command `%s` from %s did not run: %w", key, command, dir, err)
		}
		if err != nil {
			return fmt.Errorf("%w: %s command `%s` from %s did not run to an exit: %w", ErrRenameToolUnrunnable, key, command, dir, err)
		}
		if code == -1 {
			return fmt.Errorf("%w: %s command `%s` from %s was killed by a signal: %s", ErrRenameToolUnrunnable, key, command, dir, outputTail(output))
		}
		if code != 0 {
			return fmt.Errorf("%w: %s command `%s` from %s exited %d: %s", ErrRenameToolUnrunnable, key, command, dir, code, outputTail(output))
		}
	}
	return nil
}

// outputTail returns output trimmed of surrounding whitespace and cut to its last renameCheckOutputTail bytes.
// A cut output opens with an ellipsis, and an output with nothing left reads "no output".
func outputTail(output string) string {
	output = strings.TrimSpace(output)
	if output == "" {
		return "no output"
	}
	if len(output) > renameCheckOutputTail {
		output = "…" + strings.ToValidUTF8(output[len(output)-renameCheckOutputTail:], "")
	}
	return output
}
