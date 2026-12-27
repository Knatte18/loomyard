// shortwarnings.go holds the short form of the stderr sink, which prints each warning as one line for a person.
// It holds the switch to that form, the grouping of warnings that differ only in their hub, and the flush.

package logger

import (
	"context"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
)

// groupingDelay is how long a warning is held for the same fault of another hub to join its line.
const groupingDelay = time.Second

// shortened is the short form the stderr sink prints in, nil while it prints whole records.
// It is guarded by sinkMu.
var shortened *shortWarnings

// ShortenWarnings makes the stderr sink print each warning and error to w as one short line for a person.
// Warnings that differ only in their hub share one line, so a line may come up to a second after its warning.
// At a verbosity above the default the sink still prints whole records, and the durable sink gets them whatever the form.
// A sink already redirected to another output is left as it is.
// The returned function prints what is held, and from then on each warning is printed at once.
func ShortenWarnings(w io.Writer) (end func()) {
	sinkMu.Lock()
	if shortened == nil && out != DefaultOutput() {
		sinkMu.Unlock()
		return func() {}
	}
	previous := shortened
	short := &shortWarnings{w: w}
	shortened = short
	currentStderr = shortHandler{
		short: short,
		whole: slog.NewTextHandler(w, &slog.HandlerOptions{Level: &levelVar}),
	}
	sinkMu.Unlock()
	if previous != nil {
		previous.flush()
	}
	return short.end
}

// PrintWholeWarnings ends the short form of the stderr sink and leaves the sink's output as it is.
// It first prints what that form holds.
// With no short form set it changes nothing.
func PrintWholeWarnings() {
	sinkMu.Lock()
	short := shortened
	if short != nil {
		shortened = nil
		currentStderr = slog.NewTextHandler(out, &slog.HandlerOptions{Level: &levelVar})
	}
	sinkMu.Unlock()
	if short != nil {
		short.end()
	}
}

// FlushWarnings prints the warnings held for grouping.
// Call it before the terminal is handed to a prompt or to another program.
func FlushWarnings() {
	sinkMu.Lock()
	short := shortened
	sinkMu.Unlock()
	if short != nil {
		short.flush()
	}
}

// warningGroup is one fault with the hubs it was reported for, in the order they were reported.
type warningGroup struct {
	fault shortFault
	hubs  []string
}

// shortWarnings holds the warnings of one output until they are printed.
// It is safe for concurrent use.
type shortWarnings struct {
	w io.Writer

	mu     sync.Mutex
	groups []*warningGroup
	timer  *time.Timer
	ended  bool
}

// add holds fault, reported for hub, to be printed on the line of the same fault.
// An empty hub names none.
func (s *shortWarnings) add(fault shortFault, hub string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := slices.IndexFunc(s.groups, func(group *warningGroup) bool { return group.fault == fault })
	if at < 0 {
		at = len(s.groups)
		s.groups = append(s.groups, &warningGroup{fault: fault})
	}
	if group := s.groups[at]; hub != "" && !slices.Contains(group.hubs, hub) {
		group.hubs = append(group.hubs, hub)
	}
	switch {
	case s.ended:
		s.printLocked()
	case s.timer == nil:
		s.timer = time.AfterFunc(groupingDelay, s.flush)
	}
}

// flush prints the held warnings.
func (s *shortWarnings) flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.printLocked()
}

// end prints the held warnings and turns the holding off.
func (s *shortWarnings) end() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ended = true
	s.printLocked()
}

// printLocked prints the held warnings, one line each, and forgets them.
// The caller holds mu.
func (s *shortWarnings) printLocked() {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	var lines strings.Builder
	for _, group := range s.groups {
		lines.WriteString(group.fault.line(group.hubs) + "\n")
	}
	s.groups = nil
	if lines.Len() > 0 {
		_, _ = io.WriteString(s.w, lines.String())
	}
}

// shortHandler is the slog.Handler of the stderr sink's short form.
type shortHandler struct {
	short *shortWarnings
	// whole prints whole records to the same output.
	whole slog.Handler
	// attrs are the attributes bound to the handler, which its records do not hold.
	attrs []slog.Attr
}

// Enabled implements slog.Handler.
func (h shortHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.whole.Enabled(ctx, level)
}

// Handle implements slog.Handler.
func (h shortHandler) Handle(ctx context.Context, record slog.Record) error {
	if levelVar.Level() < slog.LevelWarn {
		return h.whole.Handle(ctx, record)
	}
	attrs := slices.Clone(h.attrs)
	record.Attrs(func(attr slog.Attr) bool {
		attrs = append(attrs, attr)
		return true
	})
	h.short.add(faultOf(record.Level, record.Message, attrs), hubOf(attrs))
	return nil
}

// WithAttrs implements slog.Handler.
func (h shortHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return shortHandler{short: h.short, whole: h.whole.WithAttrs(attrs), attrs: slices.Concat(h.attrs, attrs)}
}

// WithGroup implements slog.Handler.
func (h shortHandler) WithGroup(name string) slog.Handler {
	return shortHandler{short: h.short, whole: h.whole.WithGroup(name), attrs: h.attrs}
}
