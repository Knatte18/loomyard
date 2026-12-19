// sandboxanswer.go decides what a finished probe of Codex's sandbox says about it, from how the probe's process ended.

package codexengine

import "strings"

// sandboxAnswer is what one probe says about Codex's sandbox.
type sandboxAnswer int

// The answers a probe gives.
const (
	// sandboxStarted is a sandbox that starts.
	sandboxStarted sandboxAnswer = iota
	// sandboxCannotStart is a sandbox that refuses to start.
	sandboxCannotStart
	// sandboxDidNotRun is a probe that reached no verdict.
	sandboxDidNotRun
)

// sandboxExit is how one probe's process ended.
type sandboxExit struct {
	// failed reports whether running the probe returned an error.
	failed bool
	// contextEnded reports whether the probe's context had ended.
	contextEnded bool
	// exitError reports whether the error is that of a process that ran and exited unsuccessfully.
	exitError bool
	// exitCode is the process's exit status, negative when a signal ended it; meaningful only with exitError.
	exitCode int
	// output is the probe's combined standard output and error.
	output string
}

// sandboxProbeAnswer returns the answer f gives, and the cause of a sandbox that cannot start:
// the probe's trimmed output, which may be empty.
// The cause is empty for the other answers.
// A failed probe reached no verdict when its context ended, its error is no exit error or a signal ended it.
func sandboxProbeAnswer(f sandboxExit) (sandboxAnswer, string) {
	if !f.failed {
		return sandboxStarted, ""
	}
	if f.contextEnded || !f.exitError || f.exitCode < 0 {
		return sandboxDidNotRun, ""
	}
	return sandboxCannotStart, strings.TrimSpace(f.output)
}
