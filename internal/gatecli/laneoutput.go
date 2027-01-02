// laneoutput.go joins what the runs of two lanes tell into what one call tells:
// their output run by run, the call's one phase, and a tier observer that hears one thing at a time.

package gatecli

import (
	"bytes"
	"io"
	"sync"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
)

// sectionedOutput passes on the output of runs that print at the same time, one run's after another's in plan order.
// The first run that has not ended prints at once, and what a later one prints is held until the runs before it end.
// It is safe for concurrent use.
type sectionedOutput struct {
	out, stderr io.Writer

	mu sync.Mutex
	// front is the index of the first run that has not ended.
	front    int
	sections []outputSection
	// answered is set once the output of a run that answered the call has passed, and nothing goes to out after it.
	answered bool
}

// outputSection is the output of one run that has yet to pass.
type outputSection struct {
	held []heldWrite
	// ended says the run prints no more, and answers that it answered the call on out.
	ended, answers bool
}

// heldWrite is what a run printed to one of its two streams without a write to the other between.
type heldWrite struct {
	toStderr bool
	data     []byte
}

// newSectionedOutput returns the output of count runs, to out and stderr.
func newSectionedOutput(out, stderr io.Writer, count int) *sectionedOutput {
	return &sectionedOutput{out: out, stderr: stderr, sections: make([]outputSection, count)}
}

// writers returns the two streams of the run at index of the plan.
func (o *sectionedOutput) writers(index int) (out, stderr io.Writer) {
	return sectionWriter{o, index, false}, sectionWriter{o, index, true}
}

// sectionWriter is one stream of one run.
type sectionWriter struct {
	output   *sectionedOutput
	index    int
	toStderr bool
}

// Write implements io.Writer.
func (w sectionWriter) Write(data []byte) (int, error) {
	o := w.output
	o.mu.Lock()
	defer o.mu.Unlock()
	if w.index <= o.front {
		return o.pass(w.toStderr, data)
	}
	section := &o.sections[w.index]
	if last := len(section.held) - 1; last >= 0 && section.held[last].toStderr == w.toStderr {
		section.held[last].data = append(section.held[last].data, data...)
	} else {
		section.held = append(section.held, heldWrite{w.toStderr, bytes.Clone(data)})
	}
	return len(data), nil
}

// pass writes data to the stream it is for.
// The caller holds mu.
func (o *sectionedOutput) pass(toStderr bool, data []byte) (int, error) {
	switch {
	case toStderr:
		return o.stderr.Write(data)
	case o.answered:
		return len(data), nil
	}
	return o.out.Write(data)
}

// end says the run at index prints no more, or never started.
// answers says it answered the call, so what later runs of the plan print to out is dropped.
func (o *sectionedOutput) end(index int, answers bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.sections[index].ended, o.sections[index].answers = true, answers
	for o.front < len(o.sections) && o.sections[o.front].ended {
		o.answered = o.answered || o.sections[o.front].answers
		o.front++
		if o.front == len(o.sections) {
			return
		}
		for _, held := range o.sections[o.front].held {
			if _, err := o.pass(held.toStderr, held.data); err != nil {
				logger.Warn("gate test: could not pass on the output of a run that ran beside another", "cause", err)
			}
		}
		o.sections[o.front].held = nil
	}
}

// lanePhases reports where two lanes stand as the one phase of their call: that of the lane that moved last.
// Once a lane has ended, the phase of the other is reported again.
// It is safe for concurrent use.
type lanePhases struct {
	// report hears the call's phase; nil hears nothing.
	report func(runPhase)

	mu sync.Mutex
	// last holds each lane's phase, nil before its first and once the lane has ended.
	last [2]*runPhase
}

// of returns what hears the phases of lane, nil when nothing hears the call's.
func (p *lanePhases) of(lane int) func(runPhase) {
	if p.report == nil {
		return nil
	}
	return func(phase runPhase) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.last[lane] = &phase
		p.report(phase)
	}
}

// end says lane has ended.
func (p *lanePhases) end(lane int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.last[lane] = nil
	if other := p.last[1-lane]; other != nil {
		p.report(*other)
	}
}

// oneAtATime returns observer with its calls made one at a time.
func oneAtATime(observer TierObserver) TierObserver {
	var mu sync.Mutex
	var serial TierObserver
	if started := observer.Started; started != nil {
		serial.Started = func(tier int) {
			mu.Lock()
			defer mu.Unlock()
			started(tier)
		}
	}
	if ended := observer.Ended; ended != nil {
		serial.Ended = func(record gateslot.RunRecord) {
			mu.Lock()
			defer mu.Unlock()
			ended(record)
		}
	}
	return serial
}
