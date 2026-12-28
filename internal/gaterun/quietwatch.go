// quietwatch.go notices a running command that has printed nothing for a while, and reads which commands it still runs.

package gaterun

import (
	"bytes"
	"context"
	"io"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

const (
	// quietCommandsShown caps the commands one report of a quiet command names.
	quietCommandsShown = 5
	// quietCommandLength caps the characters shown of one such command.
	quietCommandLength = 200
	// quietLineBytes caps how much of an unended line is held for QuietWatch.Repeats; a longer one counts as output.
	quietLineBytes = 4096
)

// QuietWatch says when a command counts as quiet and who hears of it.
// The zero value watches nothing.
type QuietWatch struct {
	// After is how long the command prints nothing before the first report.
	// Each later report of the same silence comes once the silence is twice as long.
	After time.Duration
	// Report gets how long the command has printed nothing, and the command lines of the processes it still runs.
	// The deepest come first, and only the first few are listed.
	// The list is empty on a platform that cannot sample a process tree, and for a watch of output alone.
	Report func(quiet time.Duration, commands []string)
	// Resumed, when set, hears that no earlier report holds any longer:
	// once as the watch starts, and again when output follows a report.
	Resumed func()
	// Repeats, when set, reports whether an output line only says again that something still runs.
	// Such a line does not end a silence, and then only whole lines are judged.
	// It gets the lines in order, but of a line too long to hold only the end.
	Repeats func(line []byte) bool
}

// OutputWatch passes output on and reports each silence of it.
// It serves a command whose processes cannot be read here, so its reports list no command.
// Start and Stop must be called from one goroutine, and Write may run beside them.
type OutputWatch struct {
	watch QuietWatch
	clock *outputClock
	// cancel and done are nil until the watch has started.
	cancel context.CancelFunc
	done   chan struct{}
}

// Over returns a watch of the output written to it, which it passes on to out.
// It reports nothing until Start.
func (w QuietWatch) Over(out io.Writer) *OutputWatch {
	return &OutputWatch{watch: w, clock: newOutputClock(out, w.Repeats)}
}

// Write implements io.Writer.
func (o *OutputWatch) Write(p []byte) (int, error) {
	return o.clock.Write(p)
}

// Start counts the silence from now and reports it from here on. It must be called at most once.
func (o *OutputWatch) Start() {
	if o.watch.After <= 0 {
		return
	}
	o.clock.mark()
	ctx, cancel := context.WithCancel(context.Background())
	o.cancel, o.done = cancel, make(chan struct{})
	go func() {
		defer close(o.done)
		o.watch.run(ctx, o.clock, func() []string { return nil })
	}()
}

// Stop ends the watch and returns once no further report or resumption can come.
// A watch never started has none.
func (o *OutputWatch) Stop() {
	if o.done == nil {
		return
	}
	o.cancel()
	<-o.done
}

// outputClock passes a command's output on and keeps the time of its last output that ends a silence.
type outputClock struct {
	out     io.Writer
	repeats func(line []byte) bool
	// unended holds the start of a line whose newline has not been written yet.
	unended []byte
	last    atomic.Pointer[time.Time]
}

// newOutputClock returns a clock over out that counts the silence from now.
// A nil repeats counts every write as output.
func newOutputClock(out io.Writer, repeats func(line []byte) bool) *outputClock {
	clock := &outputClock{out: out, repeats: repeats}
	clock.mark()
	return clock
}

// mark sets the time of the last write to now.
func (c *outputClock) mark() {
	now := time.Now()
	c.last.Store(&now)
}

// Write implements io.Writer.
func (c *outputClock) Write(p []byte) (int, error) {
	if c.repeats == nil || c.holdsNewOutput(p) {
		c.mark()
	}
	return c.out.Write(p)
}

// holdsNewOutput reports whether p ends a line that repeats rejects, or grows an unended line past quietLineBytes.
func (c *outputClock) holdsNewOutput(p []byte) bool {
	c.unended = append(c.unended, p...)
	found := false
	for {
		line, rest, ended := bytes.Cut(c.unended, []byte("\n"))
		if !ended {
			break
		}
		found = !c.repeats(line) || found
		c.unended = rest
	}
	if len(c.unended) > quietLineBytes {
		c.unended, found = nil, true
	}
	return found
}

// run reports each silence that clock measures until ctx ends, with the command lines that running returns.
func (w QuietWatch) run(ctx context.Context, clock *outputClock, running func() []string) {
	resumed := func() {
		if w.Resumed != nil {
			w.Resumed()
		}
	}
	resumed()
	last, threshold, reported := clock.last.Load(), w.After, false
	// follow takes up the output written since the last look, which ends a reported silence.
	follow := func() {
		latest := clock.last.Load()
		if latest == last {
			return
		}
		last, threshold = latest, w.After
		if reported {
			reported = false
			resumed()
		}
	}
	for {
		follow()
		if quiet := time.Since(*last); quiet >= threshold {
			w.Report(quiet, running())
			threshold, reported = 2*quiet, true
		}
		select {
		case <-ctx.Done():
			follow()
			return
		// A wait no longer than After sees new output before its silence can be due.
		case <-time.After(min(w.After, threshold-time.Since(*last))):
		}
	}
}

// runningCommands returns the command lines of the processes under root, the deepest first and capped in number.
// It leaves root out, bar when root is the only process left to name.
func runningCommands(root int) []string {
	tree, err := proc.TreeSample(root)
	if err != nil {
		logger.Info("gate test: the processes of a quiet command cannot be read", "cause", err)
		return nil
	}
	parents := make(map[int]int, len(tree))
	for _, process := range tree {
		parents[process.PID] = process.Parent
	}
	depth := func(pid int) int {
		steps := 0
		for pid != root && steps < len(tree) {
			pid = parents[pid]
			steps++
		}
		return steps
	}
	slices.SortStableFunc(tree, func(a, b proc.ProcessSample) int { return depth(b.PID) - depth(a.PID) })
	var commands []string
	for _, process := range tree {
		if len(commands) == quietCommandsShown || process.PID == root && len(commands) > 0 {
			break
		}
		if read, ok := proc.ReadProcess(process.PID); ok && len(read.Argv) > 0 {
			commands = append(commands, shortCommand(read.Argv))
		}
	}
	return commands
}

// shortCommand renders argv on one line, cut to quietCommandLength characters.
func shortCommand(argv []string) string {
	line := []rune(strings.Join(strings.Fields(strings.Join(argv, " ")), " "))
	if len(line) <= quietCommandLength {
		return string(line)
	}
	return string(line[:quietCommandLength]) + "…"
}
