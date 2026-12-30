// tool.go implements Tool, a program that rewrites source files of a worktree, run as often as its files need.

package sourceformat

import (
	"bytes"
	"context"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/tentrun"
	"github.com/Knatte18/loomyard/internal/verifyrun"
)

// toolOutputTailBytes bounds how much of a failed program's output is logged.
const toolOutputTailBytes = 2048

// The longest shell command one run of a program gets, in bytes.
const (
	// commandBudget stays below the 128 KiB Linux takes in one argument, since the whole command is one argument of sh.
	commandBudget = 120 << 10
	// windowsCommandBudget stays below the 8191 characters cmd takes in one command.
	// It leaves room for the backslash that starting a process on Windows adds before each double quote.
	windowsCommandBudget = 6 << 10
)

// Tool is a program that rewrites source files of a worktree in place.
type Tool struct {
	// Root is the worktree's absolute root, which the program runs from.
	Root string
	// Words are the program and the arguments that come before the files, each passed on as one literal argument.
	Words []string
	// Files are the files the program rewrites, at least one, each passed on as one literal argument.
	Files []string
	// Tent is where the program runs; nil runs it outside a tent.
	Tent *tentrun.Tent
	// Env are NAME=value entries added for the program to this process's environment, or in a tent to the tent's.
	Env []string
	// Timeout bounds each run of the program, so a hung program cannot hold its caller.
	Timeout time.Duration
}

// Run runs the program over the files, in several runs when their names are too long for one command.
// It returns the first non-zero exit code, which alone leaves the error nil and does not keep later runs from starting.
// A run that does not end by itself is an error, and no run follows it.
// The output of a program that exits non-zero goes to the log alone, since it can carry a file's text.
func (t Tool) Run(ctx context.Context) (int, error) {
	budget := commandBudget
	if runtime.GOOS == "windows" {
		budget = windowsCommandBudget
	}
	commands, err := t.commands(budget)
	if err != nil {
		return -1, err
	}
	firstFailure := 0
	for i, command := range commands {
		code, err := t.runCommand(ctx, command)
		if err != nil {
			if len(commands) > 1 {
				err = fmt.Errorf("run %d of %d, and no later run was started: %w", i+1, len(commands), err)
			}
			return code, err
		}
		if firstFailure == 0 {
			firstFailure = code
		}
	}
	return firstFailure, nil
}

// commands returns the shell commands that together name every file once, in order.
// Each is at most budget bytes long, save one whose single file alone passes it.
func (t Tool) commands(budget int) ([]string, error) {
	words, err := quoteAll(t.Words)
	if err != nil {
		return nil, err
	}
	files, err := quoteAll(t.Files)
	if err != nil {
		return nil, err
	}
	program := strings.Join(words, " ")
	var commands []string
	for start := 0; start < len(files); {
		size, end := len(program), start
		for end < len(files) && (end == start || size+1+len(files[end]) <= budget) {
			size += 1 + len(files[end])
			end++
		}
		commands = append(commands, program+" "+strings.Join(files[start:end], " "))
		start = end
	}
	return commands, nil
}

// quoteAll returns each of words quoted as one literal argument for this platform's shell.
func quoteAll(words []string) ([]string, error) {
	quoted := make([]string, 0, len(words))
	for _, word := range words {
		q, err := verifyrun.QuoteArg(runtime.GOOS, word)
		if err != nil {
			return nil, err
		}
		quoted = append(quoted, q)
	}
	return quoted, nil
}

// runCommand runs command, one shell command of the program, and returns its exit code.
// The output of a command that exits non-zero goes to the log alone.
func (t Tool) runCommand(ctx context.Context, command string) (int, error) {
	env := slices.Concat(t.Tent.Environ(), t.Env)
	ctx, cancel := context.WithTimeout(ctx, t.Timeout)
	defer cancel()
	program := t.Words[0]
	var out bytes.Buffer
	logger.Info("sourceformat: running a program over source files", "program", program, "commandBytes", len(command))
	code, err := verifyrun.RunIn(ctx, t.Tent, command, t.Root, env, &out)
	logger.Info("sourceformat: the program ended", "program", program, "exitCode", code)
	if err == nil && code != 0 {
		logger.Warn("sourceformat: a program over source files failed", "program", program, "output", outputTail(out.Bytes()))
	}
	return code, err
}

// outputTail returns the last toolOutputTailBytes of output, trimmed.
func outputTail(output []byte) string {
	if len(output) > toolOutputTailBytes {
		output = output[len(output)-toolOutputTailBytes:]
	}
	return strings.TrimSpace(string(output))
}
