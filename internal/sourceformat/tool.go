// tool.go implements Tool, one run of a program that rewrites source files of a worktree.

package sourceformat

import (
	"bytes"
	"context"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/verifyrun"
)

// toolOutputTailBytes bounds how much of a failed program's output is logged.
const toolOutputTailBytes = 2048

// Tool is one run of a program that rewrites source files of a worktree in place.
type Tool struct {
	// Root is the worktree's absolute root, which the program runs from.
	Root string
	// Confinement is the tenter the program runs inside; the zero Confinement runs it unconfined.
	Confinement tenting.Confinement
	// Words are the program and its arguments, each passed on as one literal argument.
	Words []string
	// Env are NAME=value entries added to this process's environment for the program.
	Env []string
	// Timeout bounds the run, so a hung program cannot hold its caller.
	Timeout time.Duration
}

// Run runs the program to its end and returns its exit code.
// The error is non-nil when the program did not run to an end.
// The output of a program that exits non-zero goes to the log alone, since it can carry a file's text.
func (t Tool) Run(ctx context.Context) (int, error) {
	quoted := make([]string, 0, len(t.Words))
	for _, word := range t.Words {
		q, err := verifyrun.QuoteArg(runtime.GOOS, word)
		if err != nil {
			return -1, err
		}
		quoted = append(quoted, q)
	}
	var env []string
	if len(t.Env) > 0 {
		env = slices.Concat(os.Environ(), t.Env)
	}
	line := t.Confinement.LineWithEnv(shell.Posix(), strings.Join(quoted, " "), t.Env)
	ctx, cancel := context.WithTimeout(ctx, t.Timeout)
	defer cancel()
	program := t.Words[0]
	var out bytes.Buffer
	logger.Info("sourceformat: running a program over source files", "program", program, "words", len(t.Words))
	code, err := verifyrun.Run(ctx, line, t.Root, env, &out)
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
