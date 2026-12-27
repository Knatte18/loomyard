// readable.go implements the readable summary of operator verbs.
// It holds the global --envelope flag, the rule for which commands print the summary, and the writer that renders it.
// It also holds the rule for which commands print their warnings short.

package clihelp

import (
	"io"
	"os"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/output"
)

// EnvelopeFlagUsage is the help text of the global --envelope flag.
const EnvelopeFlagUsage = "print the full JSON envelope and whole warnings " +
	"where an operator verb on a terminal prints its readable summary and short warnings"

// InstallReadableOutput declares the global --envelope flag as a persistent flag on root.
// A command that declares its own envelope flag shadows the global one.
// When that flag is set, the command still prints the envelope.
// Call InstallReadableOutput once during root command construction.
func InstallReadableOutput(root *cobra.Command) {
	root.PersistentFlags().Bool(output.EnvelopeFlag, false, EnvelopeFlagUsage)
}

// WriterIsTerminal reports whether w is an *os.File whose descriptor is a terminal.
func WriterIsTerminal(w io.Writer) bool {
	file, ok := w.(*os.File)
	return ok && term.IsTerminal(int(file.Fd()))
}

// UseReadableOutput changes cmd's output to print each envelope line as its readable summary.
// It does so only when cmd carries the operator audience and its output is a terminal per isTerminal,
// so an agent or script, whose output is not a terminal, reads the envelope.
// It also requires that no envelope flag is set on cmd.
// Likewise a command that declares its own json flag is skipped, since it renders its own view for a terminal.
// The last of the summary is written when the invocation ends.
func UseReadableOutput(cmd *cobra.Command, isTerminal func(io.Writer) bool) {
	if !readsAsText(cmd) {
		return
	}
	if flag := cmd.Flags().Lookup("json"); flag != nil {
		if _, global := flag.Value.(*jsonHelpValue); !global {
			return
		}
	}
	out := cmd.OutOrStdout()
	if !isTerminal(out) {
		return
	}
	summary := output.NewSummaryWriter(out)
	cmd.SetOut(summary)
	onFinish(cmd.Context(), func() { _ = summary.Flush() })
}

// UseShortWarnings makes the process print each logged warning as one short line on cmd's error output.
// It does so only when cmd carries the operator audience, no envelope flag is set on it,
// and its error output is a terminal per isTerminal.
// So an agent or script, whose error output is no terminal, reads the whole log line.
// The last of the warnings is written when the invocation ends.
// With an envelope flag set on cmd, short warnings already in use end too.
func UseShortWarnings(cmd *cobra.Command, isTerminal func(io.Writer) bool) {
	if asksForEnvelope(cmd) {
		logger.PrintWholeWarnings()
		return
	}
	errOut := cmd.ErrOrStderr()
	if !readsAsText(cmd) || !isTerminal(errOut) {
		return
	}
	onFinish(cmd.Context(), logger.ShortenWarnings(errOut))
}

// readsAsText reports whether cmd is an operator verb called without an envelope flag.
func readsAsText(cmd *cobra.Command) bool {
	return cmd.Annotations[AudienceAnnotation] == AudienceOperator && !asksForEnvelope(cmd)
}

// asksForEnvelope reports whether an envelope flag is set on cmd.
func asksForEnvelope(cmd *cobra.Command) bool {
	flag := cmd.Flags().Lookup(output.EnvelopeFlag)
	return flag != nil && flag.Changed
}

// TerminalWriter returns the writer an interactive program a command starts takes as its standard output.
// Call it right before the program starts: it also prints the warnings still held, so none lands in the program's view.
// Under a readable summary that is the terminal beneath the summary:
// a program handed the summary writer gets a pipe, and takes its output for no terminal.
// Any other writer is returned as it is.
func TerminalWriter(w io.Writer) io.Writer {
	logger.FlushWarnings()
	if summary, ok := w.(*output.SummaryWriter); ok {
		return summary.Underlying()
	}
	return w
}
