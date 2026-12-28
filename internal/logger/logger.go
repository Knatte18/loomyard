// logger.go holds the package's stderr threshold and stderr sink, and the Debug, Info, Warn and Error helpers.
// Each helper sends its record to the stderr sink and, independently, to the durable trace-file sink.
// SetVerbosity and ShowInfo set the stderr threshold.

// Package logger is a minimal log/slog wrapper.
// It adds a process-wide trace identity and a durable trace-file sink.
// Nothing is logged to stdout, which is left to a command's JSON envelope.
// Log output goes to a dedicated stderr sink and to the durable sink.
// The stderr sink defaults to DefaultOutput at the Warn threshold, which SetVerbosity and ShowInfo change.
// Under `go test`, DefaultOutput is io.Discard, so a test run leaves no logger output on stderr.
// So with -v, a failing test shows no logger lines unless it redirects the sink with SetOutput.
// The durable sink admits Info and above, and Debug at Debug verbosity, whatever the stderr threshold.
//
// # Short warnings
//
// ShortenWarnings makes the stderr sink print each warning as one short line for a person.
// The line says what is wrong, in which hub, and the one command that fixes it.
// It takes these from the record's message, its cause field, its `hub` field or a path inside a hub,
// and the command its way forward opens with.
// Warnings that differ only in their hub share one line, which is held up to a second for them;
// FlushWarnings prints it at once, before a prompt or another program takes the terminal.
// PrintWholeWarnings ends the short form.
// The whole record goes to the durable sink where one is open, and to stderr at any verbosity above the default.
//
// # Trace identity
//
// Every process has exactly one trace identity: a 16-character lowercase hex ID.
// It is minted or adopted once, and every log line carries it as trace=<id>, at every level.
// TraceID() returns it at any time, before any call to MintOrAdoptAndExport too.
// Resolution order: a value already set by MintOrAdoptAndExport, then an inherited LYM_TRACE_ID, then a fresh mint.
// MintOrAdoptAndExport resolves the same value and exports it into the process environment as LYM_TRACE_ID,
// so every spawned child inherits it at any spawn site that does not override cmd.Env.
// A whole process tree therefore shares one trace ID.
// Only MintOrAdoptAndExport sets the variable.
//
// # The durable sink and its retention
//
// Each process writes one plain-text trace file to the current worktree's logs directory.
// LogsDir returns that directory: `<AnchorPath>/.lym/logs/`.
// The file is opened on whichever comes first:
// the first record the durable sink admits, or the process exiting with a non-zero code through NotifyExit.
// So a run that logs nothing the durable sink admits, but still fails, leaves a reconstructable trace file behind.
// The file's first line is a header record naming the command, argv, trace ID, PID, and worktree root.
// Each file is capped at 8 MiB.
// Once a write would cross the cap, one truncation-marker line is written.
// Further writes to that file become silent no-ops.
//
// A command that runs again and again moves its file into a shared one as it ends well, through ShareTraceFile.
// So the number of files follows the number of shared names and days, not the number of runs of the command.
// A shared file is named trace-shared-<UTC day>-<name>.log and has the same cap.
// It holds each command as one block, the header line and then the records, so no two commands mix.
// A process that fails, is killed or finds the shared file full leaves its own file.
// TraceFilesFor finds a trace in both kinds of file, and TraceContent reads that trace alone.
//
// SweepIfDue keeps the logs directory bounded, with no background task.
// It runs at a process's exit, only when that process opened its trace file, and at most once an hour per directory.
// Opening a trace file alone never deletes a file.
// The bounds come from `_lym/config/logger.yaml`.
// The compiled-in defaults, from DefaultRetentionBounds, apply for a redirected sink or an unusable file.
// A file's age counts from its mtime,
// so a long-running step that keeps writing stays recent, however long ago its file was named.
// A file older than `MaxAge` is deleted, also when its trace is still active.
// Only the process that wrote a file keeps it past that age:
// a process that started after the file's last write is another one under a reused PID.
// Of the traces with no running process, only the `Count` most recently active are kept.
// A trace with a running process never counts toward `Count`, and neither does a shared file.
//
// # Activation outside the lym CLI
//
// Two environment variables set verbosity and the output sink from outside the process,
// with no code change or flag plumbing, as a `go test` binary or another entry point without the -v/-vv flag needs:
//
//   - LYM_LOG_LEVEL: "debug", "info", or "warn", case-insensitive.
//     It sets the initial threshold as SetVerbosity(2), (1), or (0) would.
//     An unset or unrecognised value leaves the default Warn threshold in place.
//   - LYM_LOG_FILE: a file path.
//     If set, log output is appended to that file instead of DefaultOutput, and the file is created if absent.
//     A failure to open it keeps the stderr sink at DefaultOutput.
//     It prints a one-line diagnostic to os.Stderr, since the logger cannot log its own bootstrap failure.
//     Use it when a test runner already owns the process's stdout and stderr,
//     or when stderr output is easy to lose track of across many concurrent test processes.
//
// Both are read once, at package init.
// A caller's explicit SetVerbosity or SetOutput call after init always wins,
// so the -v/-vv flag still takes precedence over an env var left set in the shell.
//
// Two more environment variables govern trace identity and the durable sink:
//
//   - LYM_TRACE_ID: an inherited trace identity.
//     TraceID and MintOrAdoptAndExport adopt it, so a child process continues its parent's trace.
//     Only a value of 16 lowercase hex characters, once trimmed, is adopted; any other value is ignored.
//     Another value would name a trace file that Sweep can never rank or remove.
//   - LYM_TRACE=1: lets the durable sink run under `go test`.
//     Without it, the sink stays closed there for the whole process,
//     however many records it admits and however the process exits.
//     This keeps ordinary test runs from filling the worktree's .lym/logs with test-process trace files.
//     It does not change trace-ID resolution: TraceID() and the trace= field are the same with or without it.
//
// A record may reach both LYM_LOG_FILE, when set, and the durable trace file.
// That is correct: the two differ in lifetime and audience.
// One is an operator-chosen, unmanaged file that takes every record at the stderr threshold.
// The other is a lym-managed file that retention sweeps, and neither should suppress the other.
//
// # Level policy
//
// Choose a level by this policy:
//
//   - Warn: a notable but recoverable failure: a retry, an unconfirmed teardown, or a swallowed fallback error.
//   - Info: an OS-process spawn or teardown, one recorded durable state mutation, or a shed step boundary.
//     A mutation or step the trace does not record cannot be repaired from.
//   - Debug: everything else worth a line.
//
// Hard rule: nothing logs at Warn inside a loop body that can iterate more than roughly 10 times between state changes.
// A Warn in such a loop turns one notable condition into a flood.
// The flood reaches stderr at -v/-vv and, since Warn also reaches the durable sink, the trace file.
//
// Three more rules cover the states that a loop or poll logs:
//
//   - An ordinary state is Info at its change and never Warn.
//     Examples are a wait, a pause, a halt for the operator, and an ordinary retry iteration.
//   - A failure that repeats each tick logs Warn once per episode, Debug while it persists, and Info at recovery;
//     Episode and EpisodeSet implement this.
//   - A log line's dedupe key holds no text that changes while the state stays the same.
package logger

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
)

// levelVar is the threshold of the stderr sink.
var levelVar slog.LevelVar

// DefaultOutput returns the stderr sink's default destination:
// io.Discard inside a `go test` binary, os.Stderr otherwise.
// A test that restores the stderr sink after a redirect restores this value, never os.Stderr.
func DefaultOutput() io.Writer {
	if testing.Testing() {
		return io.Discard
	}
	return os.Stderr
}

var out io.Writer = DefaultOutput()

// currentStderr is the stderr half's inner handler, which follows output redirections.
var currentStderr slog.Handler = slog.NewTextHandler(out, &slog.HandlerOptions{Level: &levelVar})

// stderrHandlerSnapshot returns the current stderr-half handler, read under sinkMu.
// The caller must not hold sinkMu across the Handle call that follows, to avoid deadlock.
func stderrHandlerSnapshot() slog.Handler {
	sinkMu.Lock()
	h := currentStderr
	sinkMu.Unlock()
	return h
}

// log is the package logger: a slog.Logger over the composite handler, which fans each record out to two halves.
// The stderr half is gated by levelVar.
// The durable-sink half admits Info and above whatever levelVar holds, and Debug too while levelVar holds Debug.
// log follows output redirections.
var log = slog.New(newDualHandler())

// dualHandler is the composite slog.Handler behind the package logger.
// It fans every record out to two halves: the stderr half, gated by levelVar;
// the durable-sink half admits Info and above whatever levelVar holds.
type dualHandler struct {
	// transform applies, in order, the WithAttrs and WithGroup calls that built this handler to a stderr handler.
	// It is not baked into a stored stderr handler,
	// so a SetOutput rebind stays visible to handlers derived before the rebind.
	transform func(slog.Handler) slog.Handler
	durable   durableHandler
}

// newDualHandler builds the root dualHandler with no accumulated
// WithAttrs/WithGroup transform.
func newDualHandler() dualHandler {
	return dualHandler{transform: func(h slog.Handler) slog.Handler { return h }, durable: newDurableHandler()}
}

// stderr returns the stderr half for the current output, with this handler's transform applied.
func (d dualHandler) stderr() slog.Handler {
	return d.transform(stderrHandlerSnapshot())
}

// Enabled implements slog.Handler and reports whether either the stderr half or the durable half admits level.
// So an Info record, which the stderr half rejects at the default Warn verbosity, still reaches the durable sink.
func (d dualHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return d.stderr().Enabled(ctx, level) || d.durable.Enabled(ctx, level)
}

// Handle implements slog.Handler and gives record only to the halves whose own Enabled admits its level.
// The halves must not share one gate, which would leak an Info record to stderr at the default Warn threshold.
// Each half must get its own record.Clone(), since handlers given the same slog.Record may share its attribute storage.
func (d dualHandler) Handle(ctx context.Context, record slog.Record) error {
	stderr := d.stderr()
	stderrEnabled := stderr.Enabled(ctx, record.Level)
	durableEnabled := d.durable.Enabled(ctx, record.Level)

	var firstErr error
	if stderrEnabled {
		if err := stderr.Handle(ctx, record.Clone()); err != nil {
			firstErr = err
		}
	}
	if durableEnabled {
		if err := d.durable.Handle(ctx, record.Clone()); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// WithAttrs implements slog.Handler by binding the same attrs into both halves.
func (d dualHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	prevTransform := d.transform
	return dualHandler{
		transform: func(h slog.Handler) slog.Handler { return prevTransform(h).WithAttrs(attrs) },
		durable:   d.durable.withAttrs(attrs),
	}
}

// WithGroup implements slog.Handler by binding the same group name into both halves.
func (d dualHandler) WithGroup(name string) slog.Handler {
	prevTransform := d.transform
	return dualHandler{
		transform: func(h slog.Handler) slog.Handler { return prevTransform(h).WithGroup(name) },
		durable:   d.durable.withGroup(name),
	}
}

// durableWriter is an io.Writer onto the durable sink.
// The bytes written to it are subject to the sink's lazy open and size cap.
type durableWriter struct{}

// Write implements io.Writer, opening the durable sink on first use.
// While the sink is not open, it discards p and reports success:
// a diagnostic sink that never opens must not surface as a write failure.
// Never nest the sink's open and its write, and never call Write while holding sinkMu:
// the open and the write each take sinkMu, which is not reentrant, so either would deadlock.
func (durableWriter) Write(p []byte) (int, error) {
	if !ensureDurableSink() {
		return len(p), nil
	}
	return writeDurable(p)
}

// durableLevel is the durable half's threshold: Debug while levelVar holds Debug, Info otherwise.
type durableLevel struct{}

// Level implements slog.Leveler.
func (durableLevel) Level() slog.Level {
	if levelVar.Level() == slog.LevelDebug {
		return slog.LevelDebug
	}
	return slog.LevelInfo
}

// durableHandler is the durable-sink half of the composite handler.
// It writes each record that the durable threshold admits to the durable sink.
type durableHandler struct {
	inner slog.Handler
}

// newDurableHandler builds the durable half, formatting records as slog.NewTextHandler does.
func newDurableHandler() durableHandler {
	return durableHandler{inner: slog.NewTextHandler(durableWriter{}, &slog.HandlerOptions{Level: durableLevel{}})}
}

// Enabled reports whether level meets the durable threshold.
func (d durableHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= durableLevel{}.Level()
}

// Handle formats record as text and writes it to the durable sink.
func (d durableHandler) Handle(ctx context.Context, record slog.Record) error {
	return d.inner.Handle(ctx, record)
}

// withAttrs returns a copy of d with attrs bound into the wrapped handler.
func (d durableHandler) withAttrs(attrs []slog.Attr) durableHandler {
	return durableHandler{inner: d.inner.WithAttrs(attrs)}
}

// withGroup returns a copy of d with name bound into the wrapped handler.
func (d durableHandler) withGroup(name string) durableHandler {
	return durableHandler{inner: d.inner.WithGroup(name)}
}

// init sets the stderr threshold to Warn and then applies the logging settings from the environment.
func init() {
	levelVar.Set(slog.LevelWarn)
	configureFromEnv()
}

// configureFromEnv applies LYM_LOG_LEVEL and LYM_LOG_FILE, if set, on top of the Warn and stderr defaults.
func configureFromEnv() {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("LYM_LOG_LEVEL"))) {
	case "debug":
		levelVar.Set(slog.LevelDebug)
	case "info":
		levelVar.Set(slog.LevelInfo)
	case "warn", "":
		// Warn is already the default set by init; "" means unset.
	}

	if path := strings.TrimSpace(os.Getenv("LYM_LOG_FILE")); path != "" {
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			fmt.Fprintf(os.Stderr, "logger: LYM_LOG_FILE=%q: %v (falling back to stderr)\n", path, err)
			return
		}
		SetOutput(f)
	}
}

// Debug logs msg at debug level with the given key/value args and adds the current trace id as the trace= field.
// Debug reaches both the stderr output and the durable sink only at Debug verbosity.
// SetVerbosity(2) or higher, or LYM_LOG_LEVEL=debug, sets that verbosity.
func Debug(msg string, args ...any) {
	log.With("trace", TraceID()).Debug(msg, args...)
}

// Info logs msg at info level with the given key/value args.
// It stamps a trace key with TraceID()'s current value on every line.
// It reaches the durable sink at every verbosity.
// It reaches the stderr output only while the stderr threshold is at info or lower.
func Info(msg string, args ...any) {
	log.With("trace", TraceID()).Info(msg, args...)
}

// Warn logs msg at warn level with the given key/value args and adds the current trace id as the trace= field.
// Warn reaches both the stderr output and the durable sink at default verbosity.
func Warn(msg string, args ...any) {
	log.With("trace", TraceID()).Warn(msg, args...)
}

// Error logs msg at error level with the given key/value args and adds the current trace id as the trace= field.
// Error reaches both the durable sink and the stderr output at any verbosity.
func Error(msg string, args ...any) {
	log.With("trace", TraceID()).Error(msg, args...)
}

// SetVerbosity maps a -v repeat count to a log level.
// A count of zero or less keeps the default warn threshold, so a normal run writes nothing to stderr below warn.
// A count of one lowers the threshold to info, and a count of two or more lowers it to debug.
func SetVerbosity(count int) {
	switch {
	case count <= 0:
		levelVar.Set(slog.LevelWarn)
	case count == 1:
		levelVar.Set(slog.LevelInfo)
	default:
		levelVar.Set(slog.LevelDebug)
	}
}

// ShowInfo lowers the stderr threshold to info, and leaves one that is at debug already as it is.
func ShowInfo() {
	levelVar.Set(min(levelVar.Level(), slog.LevelInfo))
}

// SetOutput redirects the stderr output of the log sink to w and leaves the durable sink untouched.
// It ends the short form of warnings, after printing what that form holds.
// It is safe to call while other goroutines log.
func SetOutput(w io.Writer) {
	sinkMu.Lock()
	previous := shortened
	shortened = nil
	out = w
	currentStderr = slog.NewTextHandler(w, &slog.HandlerOptions{Level: &levelVar})
	sinkMu.Unlock()
	if previous != nil {
		previous.end()
	}
}
