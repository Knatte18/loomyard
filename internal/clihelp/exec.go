// exec.go holds the clihelp package's exit state and its in-process Execute seam.
// It also holds the RunE wrappers and root-execution helpers.

// Package clihelp provides the shared cobra infrastructure of lym and its CLI modules.
// It holds the per-invocation exit state.
// Its Execute and ExecuteIn seams run a module's command tree in process over an io.Writer.
// It also holds the RunE wrapper for legacy handlers, and it wraps Cobra errors in the JSON envelope.
// A pre-run that aborts the invocation keeps the command's RunE from running, so no command checks for it.
// A group that uses the shared group handler still prints its help.
// ParseUntil reads the value of an --until flag, so each verb takes a time in the same forms.
//
// It owns the global --json flag (InstallJSONHelp).
// Under it, every command, leaf or group, prints its help as structured JSON and exits 0, and no command runs.
// A command that declares its own local --json flag shadows the global one and keeps its own meaning.
//
// It owns the readable summary of operator verbs (UseReadableOutput).
// Operator-audience commands print each JSON envelope line as a short summary when their output is a terminal;
// the global --envelope flag keeps the envelope there.
// An output that is no terminal, such as an agent's or a script's, always gets the envelope.
// An interactive program such a command starts takes the terminal beneath the summary (TerminalWriter),
// so it sees its output as a terminal.
// On an error output that is a terminal such a command prints each logged warning as one short line (UseShortWarnings),
// and `--envelope` keeps the whole log line there.
//
// The command index appends a command's index note (IndexNoteAnnotation).
// It prints the note only in the audience that IndexNoteAudienceAnnotation names;
// a note without that annotation never prints.
//
// # The form of a CLI module
//
// A CLI module is a cobra subtree under the one root in cmd/lym/main.go, and exposes `Command() *cobra.Command`.
// A test runs it in process through Execute or, at an explicit working directory, ExecuteIn;
// a module carries no wrapper of its own around either.
// An alias command may delegate into another module's subtree with no seam function of its own.
//
//   - Every command has a non-empty Short: one line with a lower-case first letter and no final period.
//     Its Long stays within the byte cap that `lym loom lint-limits` checks without a test run.
//   - The Long of every invocable command opens with one general sentence on what it can be used for,
//     such as "Can be used to ...", before any detail.
//     The sentence names no single case, product or engine as the purpose.
//     A flag whose name does not show its use says it in its own help text.
//   - Every invocable command carries an audience annotation from the closed set Audiences.
//     A hidden one is internal, and a non-invocable group carries none.
//     Invocable decides which commands are invocable.
//     A group that is not prints help on a bare call and refuses a mistyped subcommand.
//     Behavior meant for the group name belongs on a leaf such as `show`.
//   - Use is the command name, then argument tokens: `<arg>`, `[<arg>]`, `<arg>...` or `[<arg>...]`.
//     It may also carry `--flag <value>` for a flag cobra marks required, or a brace-balanced `{...}` payload span.
//   - Errors are JSON via internal/output, one object per line.
//   - A pre-run that cannot set its command up writes the error and calls Abort.
//
// Over the whole root, the command tree tests in cmd/lym check that every module is mounted.
// They check the audience, Use, Short and Long form, bare-group help and unknown-subcommand refusal.
// A module needs no copy of these checks in its own tests.
// Review holds the rest.
//
// The exception to JSON output is narrow and per command, and covers these interactive handoffs and renderings:
//
//   - `lym reed attach` and `lym reed watchdog`.
//   - `lym loom status --watch` and `lym batten status --watch`.
//   - The terminal rendering of the status verbs.
//
// # The name of a CLI module
//
// A `<module>cli` package imports `<module>engine`; an engine never imports a cli package or cobra.
// These packages deviate, and their imports show what they use:
//
//   - With another package as the engine: stencilcli (internal/stencilstore, and internal/shedrun
//     for the stencils a run recorded at its start), peercli (lymnet/peerengine), viewcli (internal/hubview),
//     reviewcli (internal/reviewtask), sandboxcli (internal/sandboxhub) and hubcli (internal/hubmove).
//   - With no engine package of its own, calling other packages:
//     adoptcli, battencli, beamcli, claudecli, cleanupcli, gatecli, hardencli, helpcli, machinecli,
//     quarrycli, shedcli and versioncli.
//   - tendercli uses tenderengine, and mounts one root command, `tender`.
//   - shortcutcli mounts one root command per shortcut from its embedded file, with no Command function.
//     A shortcut is an alias stretched to a sequence of argvs, so the module guards skip its group.
package clihelp

import (
	"context"
	"fmt"
	"io"
	"reflect"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
)

// init clears cobra's Windows mousetrap help text.
// The mousetrap check costs startup time in the test suite.
// lym is never launched by double-click, so the text is never shown.
func init() {
	cobra.MousetrapHelpText = ""
}

// ctxKey is the type for context keys in this package,
// preventing collisions with keys defined in other packages.
type ctxKey struct{}

// exitKey is the context key under which an *exitState is stored.
var exitKey = ctxKey{}

// exitState records the exit code, the abort flag, and the steps to run once execution ends for one CLI invocation.
// Each invocation gets a fresh one, which is never shared across invocations.
// That makes it safe for concurrent use across parallel tests.
type exitState struct {
	code   int
	abort  bool
	finish []func()
}

// onFinish registers step to run once the invocation carried by ctx ends execution.
// Steps run in registration order, before any cobra error envelope is written.
// It is a no-op when ctx carries no exit state.
func onFinish(ctx context.Context, step func()) {
	es := exitStateFromCtx(ctx)
	if es == nil {
		return
	}
	es.finish = append(es.finish, step)
}

// Code returns the recorded exit code, which is 0 unless a non-zero code was recorded.
func (es *exitState) Code() int {
	return es.code
}

// NewExitContext returns a child context of parent and the fresh *exitState that context carries.
// Call it once per CLI invocation.
// Never store the returned *exitState in a package-level variable, since that would break parallel-test isolation.
func NewExitContext(parent context.Context) (context.Context, *exitState) {
	es := &exitState{}
	return context.WithValue(parent, exitKey, es), es
}

// exitStateFromCtx returns the exit state carried by ctx, or nil when ctx carries none.
func exitStateFromCtx(ctx context.Context) *exitState {
	es, _ := ctx.Value(exitKey).(*exitState)
	return es
}

// SetExit records code as the exit code of the invocation carried by ctx.
// A zero code is ignored, so a success never overwrites a failure code.
// It is also a no-op when ctx carries no exit state.
func SetExit(ctx context.Context, code int) {
	if code == 0 {
		return
	}
	es := exitStateFromCtx(ctx)
	if es == nil {
		return
	}
	es.code = code
}

// Abort records code as the exit code of the invocation carried by ctx and marks that invocation aborted.
// Call it on a fatal setup error, after writing the error response:
// a command whose pre-run aborted never runs against an uninitialised environment.
// It is a no-op when code is zero or when ctx carries no exit state.
func Abort(ctx context.Context, code int) {
	if code == 0 {
		return
	}
	es := exitStateFromCtx(ctx)
	if es == nil {
		return
	}
	es.code = code
	es.abort = true
}

// ShouldAbort reports whether the invocation carried by ctx was marked aborted.
func ShouldAbort(ctx context.Context) bool {
	es := exitStateFromCtx(ctx)
	if es == nil {
		return false
	}
	return es.abort
}

// WrapRun adapts a legacy handler function with signature func(io.Writer, []string) int into a cobra RunE.
// The returned RunE records fn's exit code for the invocation.
// It always returns nil, so cobra does not double-print over JSON output the handler already wrote.
func WrapRun(fn func(out io.Writer, args []string) int) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		SetExit(cmd.Context(), fn(cmd.OutOrStdout(), args))
		return nil
	}
}

// WrapRunCtx adapts a handler with signature func(context.Context, io.Writer, []string) int into a cobra RunE.
// The handler receives cmd.Context() as its first argument, so it can read an injected cwd through lymcwd.CwdFrom.
// The returned RunE records fn's exit code for the invocation.
// It always returns nil, so cobra does not double-print over JSON output the handler already wrote.
func WrapRunCtx(fn func(ctx context.Context, out io.Writer, args []string) int) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		SetExit(cmd.Context(), fn(cmd.Context(), cmd.OutOrStdout(), args))
		return nil
	}
}

// skipRunEAfterAbort makes the RunE of cmd and of every command below it do nothing once the invocation is aborted.
// A group that uses the shared group handler keeps its RunE as it is.
func skipRunEAfterAbort(cmd *cobra.Command) {
	for _, child := range cmd.Commands() {
		skipRunEAfterAbort(child)
	}
	run := cmd.RunE
	if run == nil || reflect.ValueOf(run).Pointer() == reflect.ValueOf(GroupRunE).Pointer() {
		return
	}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		// The code that aborted has already written the error response and recorded the exit code.
		if ShouldAbort(cmd.Context()) {
			return nil
		}
		return run(cmd, args)
	}
}

// RunRootCtx runs cmd under a fresh exit state derived from ctx, and returns the exit code.
// A command whose pre-run aborted the invocation never runs its RunE, unless that is the shared group handler.
// It silences cobra's error and usage output.
// On a cobra error it writes the JSON error envelope to out and returns 1.
// Otherwise it returns the exit code recorded for the invocation.
// Callers configure cmd's output writers and args before the call.
func RunRootCtx(ctx context.Context, cmd *cobra.Command, out io.Writer) int {
	// The JSON envelope replaces cobra's own error printing, so callers get a parseable error shape.
	cmd.SilenceErrors = true

	// On error paths the command path already names the problem,
	// and a usage block dump bloats test snapshots.
	cmd.SilenceUsage = true

	skipRunEAfterAbort(cmd.Root())

	execCtx, es := NewExitContext(ctx)
	err := cmd.ExecuteContext(execCtx)
	for _, step := range es.finish {
		step()
	}
	if err != nil {
		// In the standard JSON envelope, unknown commands, bad flags and argument errors share the shape of domain errors.
		// cobra appends a newline to its error strings.
		return output.Err(out, strings.TrimSpace(err.Error()))
	}
	return es.code
}

// RunRoot runs cmd under a fresh exit state with a background context, and returns the exit code.
// It silences cobra's error and usage output.
// On a cobra error it writes the JSON error envelope to out and returns 1.
// Callers configure cmd's output writers and args first.
func RunRoot(cmd *cobra.Command, out io.Writer) int {
	return RunRootCtx(context.Background(), cmd, out)
}

// Execute runs a module's command tree in process, without the lym root, and returns the exit code.
// It writes stdout and stderr both into out, so one buffer captures all output.
// A cobra error comes out there as the JSON error envelope.
// A nil args runs the command with no arguments, never with the host process's own.
func Execute(cmd *cobra.Command, out io.Writer, args []string) int {
	// With one writer for stdout and stderr, an in-process test reads cobra's error text beside the handler output.
	cmd.SetOut(out)
	cmd.SetErr(out)

	cmd.SetArgs(inProcessArgs(args))

	return RunRoot(cmd, out)
}

// inProcessArgs returns args, or an empty list for nil.
// cobra reads a nil list as the process's own os.Args, which in a test binary hold the test flags.
func inProcessArgs(args []string) []string {
	if args == nil {
		return []string{}
	}
	return args
}

// ExecuteIn runs cmd with cwd seeded into its execution context, and returns the exit code.
// Command bodies that call lymcwd.CwdFrom(cmd.Context()) see cwd instead of the process working directory.
// It writes stdout and stderr both into out, and a cobra error comes out there as the JSON error envelope.
// cwd must be an absolute, non-empty path.
// A nil args runs the command with no arguments, never with the host process's own.
func ExecuteIn(cmd *cobra.Command, cwd string, out io.Writer, args []string) int {
	// With one writer for stdout and stderr, an in-process test reads cobra's error text beside the handler output.
	cmd.SetOut(out)
	cmd.SetErr(out)

	cmd.SetArgs(inProcessArgs(args))

	return RunRootCtx(lymcwd.WithCwd(context.Background(), cwd), cmd, out)
}

// GroupRunE is the RunE for a parent command whose children are subcommands.
// With arguments it returns an error naming the unknown subcommand.
// Without arguments it prints the command's help.
// Wire it as cmd.RunE = clihelp.GroupRunE on each group command:
// an unknown subcommand then emits a JSON error envelope.
func GroupRunE(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("unknown subcommand %q for %q", args[0], cmd.CommandPath())
	}
	return cmd.Help()
}
