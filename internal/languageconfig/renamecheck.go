// renamecheck.go runs the language.rename_checks commands that prove the hub's rename tools run on this machine.

package languageconfig

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/tentrun"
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

// RenameCheckRunner runs one rename check command with dir as its working directory.
// It returns the command's exit code and its combined output;
// err is non-nil only when the command could not run to an exit, as on a failed start or a timeout.
// An exit code of -1 with a nil err means a signal killed the command.
type RenameCheckRunner func(command, dir string) (exitCode int, output string, err error)

// RunRenameCheck runs command through the platform shell from dir, with the parent's environment.
// It stops the command's process group once the command outruns its timeout.
func RunRenameCheck(command, dir string) (int, string, error) {
	return runRenameCheckIn(nil, nil, command, dir)
}

// RenameCheckRunnerWithEnv returns a runner whose commands run in the tent that tentOf returns, or outside for a nil one.
// They get the environment a command there starts from, which outside is the parent's, and the entries of vars.
// Each entry is NAME=value and replaces an inherited one of its name.
// The .NET build-server switches override both, so a check that builds leaves no build server behind.
// tentOf and vars are called before each command.
// The command is bounded by the same timeout as one run with the parent's environment alone.
func RenameCheckRunnerWithEnv(tentOf func() (*tentrun.Tent, error), vars func() ([]string, error)) RenameCheckRunner {
	return func(command, dir string) (int, string, error) {
		tent, err := tentOf()
		if err != nil {
			return -1, "", fmt.Errorf("read whether the check runs in a tent: %w", err)
		}
		entries, err := vars()
		if err != nil {
			return -1, "", fmt.Errorf("load the check's environment: %w", err)
		}
		env := slices.Concat(tent.Environ(), entries)
		for _, v := range proc.BuildServerOffEnv {
			env = append(env, v.Name+"="+v.Value)
		}
		return runRenameCheckIn(tent, env, command, dir)
	}
}

// runRenameCheckIn runs command from dir under the timeout, in tent or outside for a nil one.
// Outside, a nil env gives the command the parent's environment, and any other env is its whole environment.
func runRenameCheckIn(tent *tentrun.Tent, env []string, command, dir string) (int, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), renameCheckTimeout)
	defer cancel()
	var out bytes.Buffer
	code, err := verifyrun.RunIn(ctx, tent, command, dir, env, &out)
	return code, out.String(), err
}

// CheckRenameTools runs each of checks in order through run from dir and stops at the first that fails.
// A check fails when it exits non-zero or cannot run to an exit.
// Its error wraps ErrRenameToolUnrunnable and names the command, the directory and the exit code or cause.
// For a non-zero exit, a kill by a signal included, it also quotes the tail of the command's output.
// An empty checks runs nothing and returns nil.
func CheckRenameTools(checks []string, dir string, run RenameCheckRunner) error {
	key := RenameChecksKeyName()
	for _, command := range checks {
		code, output, err := run(command, dir)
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

// outputTail returns output trimmed of surrounding whitespace and, when long, cut to its last bytes.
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
