// validateprogress.go names, on stderr, the stage a long validate-plan run is in,
// so a run slowed by load, a gate-slot wait or a go list subprocess reads as slow rather than hung.

package loomcli

import (
	"fmt"
	"io"
	"sync"
	"time"
)

// Stages validate-plan itself names before the plan checks name theirs.
const (
	parsePlanStage  = "parse the plan"
	planConfigStage = "load the language and gate config"
)

// progressQuiet is how long a validate-plan run stays silent before it names the stage it is in.
const progressQuiet = 3 * time.Second

// progressRepeat is the interval at which a run past its quiet period names a stage that is still running again.
const progressRepeat = 15 * time.Second

// stageReporter names on a writer the stage a run is in, once the run has outlasted its quiet period.
// Past that period, each stage is named as it starts and again every repeat interval while it lasts.
// A nil *stageReporter names nothing.
// It is safe for concurrent use.
type stageReporter struct {
	quiet  time.Duration
	repeat time.Duration
	now    func() time.Time

	mu      sync.Mutex
	out     io.Writer
	started time.Time
	stage   string
	named   bool
}

// newStageReporter returns a stageReporter on the wall clock with the production quiet period and repeat interval.
func newStageReporter() *stageReporter {
	return &stageReporter{quiet: progressQuiet, repeat: progressRepeat, now: time.Now}
}

// start begins a run that names its stages on stderr and returns the function that ends it.
// A stderr that is the same writer as stdout gets no stage line, so stdout carries the run's result alone.
// The returned function waits for the reporter's timer goroutine to exit.
// Nothing is written to stderr after it returns.
func (r *stageReporter) start(stderr, stdout io.Writer) (end func()) {
	if r == nil || stderr == stdout {
		return func() {}
	}
	r.mu.Lock()
	r.out = stderr
	r.started = r.now()
	r.stage = ""
	r.named = false
	r.mu.Unlock()

	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		quiet := time.NewTimer(r.quiet)
		defer quiet.Stop()
		select {
		case <-done:
			return
		case <-quiet.C:
		}
		r.name(false)
		repeat := time.NewTicker(r.repeat)
		defer repeat.Stop()
		for {
			select {
			case <-done:
				return
			case <-repeat.C:
				r.name(true)
			}
		}
	}()

	return func() {
		close(done)
		<-finished
		r.mu.Lock()
		r.out = nil
		r.mu.Unlock()
	}
}

// report records stage as the one the run is in, and names it at once when the run is past its quiet period.
func (r *stageReporter) report(stage string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stage = stage
	r.named = false
	if r.out != nil && r.now().Sub(r.started) >= r.quiet {
		r.writeLocked()
	}
}

// name writes the current stage, unless no stage has started or, with again false, the stage is already named.
func (r *stageReporter) name(again bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.out == nil || r.stage == "" || (r.named && !again) {
		return
	}
	r.writeLocked()
}

// writeLocked writes one line naming the run's elapsed time and its current stage; the caller holds mu.
func (r *stageReporter) writeLocked() {
	fmt.Fprintf(r.out, "validate-plan: %s: %s\n", r.now().Sub(r.started).Round(time.Second), r.stage)
	r.named = true
}
