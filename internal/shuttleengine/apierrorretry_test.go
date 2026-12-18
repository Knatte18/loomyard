// apierrorretry_test.go covers how `Wait` re-sends a turn the provider's API ended on an error.
// It also covers how the run ends once the re-sends are spent.

package shuttleengine

import (
	"cmp"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// reactingReed is a fake reed that runs react after each line typed into its pane, as the agent's answer to it.
// Its first failSends sends fail before any line is typed.
type reactingReed struct {
	*echoReed

	react     func()
	failSends int
}

func (r *reactingReed) SendText(guid, text string, submit bool) error {
	if r.failSends > 0 {
		r.failSends--
		return errors.New("pane busy")
	}
	if err := r.echoReed.SendText(guid, text, submit); err != nil {
		return err
	}
	r.react()
	return nil
}

func TestWait_APIErrorRetry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const defaultEvents = "START\nAPIERR:server_error\n"
	tests := []struct {
		name    string
		retries int
		// events is the events file the run starts over, defaultEvents when empty.
		events string
		// react is what the agent appends to its events file after each line typed into its pane.
		// The writeOutput flag makes the agent write the output file first.
		react       []string
		writeOutput bool
		// outputFirst writes the output file before Wait starts.
		outputFirst bool
		// covered has a pause cover the run until the first tick has passed.
		covered bool
		// failSends is how many sends fail before one is delivered.
		failSends int
		// sendsNeverLand makes every send fail.
		sendsNeverLand bool
		// lateReact is what the agent answers each line after the first with, react when nil.
		lateReact []string
		// lateError appends an API error once the first re-sent turn has run past the stall bound.
		lateError bool
		// pausedAfterSend has a pause of twice the stall bound begin a minute after the first re-send.
		pausedAfterSend bool
		// resentAgo records, before Wait starts, a re-send of the default events' API error that long ago.
		resentAgo time.Duration
		// resentExcluded is the excluded time that record holds.
		resentExcluded time.Duration
		// wantEndAfter is the least run-clock time the run lasts, within a few ticks; zero is not asserted.
		wantEndAfter   time.Duration
		wantDeathCause string
		// usageLimitLine is the events line the engine reads as usage-limited.
		usageLimitLine string
		// limitLandsAfter is how long after the first re-send the engine first reads that line as usage-limited.
		limitLandsAfter time.Duration
		// promptOffset is the run's prompt offset: the API errors before it are not the run's.
		promptOffset int64
		timeout      time.Duration
		wantOutcome  Outcome
		// wantGaps is the least run-clock time before each send, from the API-error turn end it re-sends.
		wantGaps     []time.Duration
		wantAPIError string
		// ownWindow makes the run's strand an own-window one.
		// wantRemoved is how many strand removals the run makes, asserted only when ownWindow is set.
		ownWindow   bool
		wantRemoved int
	}{
		{
			name: "a re-send after the back-off lets the agent finish", retries: 2,
			react: []string{"START", "STOP:done"}, writeOutput: true,
			wantOutcome: OutcomeDone, wantGaps: []time.Duration{apiErrorRetryBackoff},
		},
		{
			name: "an API error past the re-sends ends the run naming the error and removes its strand", retries: 2, ownWindow: true,
			react:       []string{"START", "APIERR:server_error"},
			wantOutcome: OutcomeAPIError, wantGaps: []time.Duration{apiErrorRetryBackoff, 2 * apiErrorRetryBackoff}, wantAPIError: "server_error", wantRemoved: 1,
			wantDeathCause: SessionCauseAPIError,
		},
		{
			name: "an API error with no text ends the run naming an unknown error", retries: 1, events: "START\nAPIERR\n",
			react:       []string{"START", "APIERR"},
			wantOutcome: OutcomeAPIError, wantGaps: []time.Duration{apiErrorRetryBackoff}, wantAPIError: apiErrorUnknownText,
			wantDeathCause: SessionCauseAPIError,
		},
		{
			name: "a run with no retries re-sends nothing within the stall bound", retries: 0, timeout: 2 * time.Minute,
			wantOutcome: OutcomeTimeout,
		},
		{
			name: "a run with no retries re-sends a stall once at the stall bound, which lets the agent finish", retries: 0,
			react: []string{"START", "STOP:done"}, writeOutput: true,
			wantOutcome: OutcomeDone, wantGaps: []time.Duration{apiErrorStallBound},
		},
		{
			name: "a run with no retries ends once the turn its stall re-sent ends on an API error, and removes its strand", retries: 0, ownWindow: true,
			react:       []string{"START", "APIERR:again"},
			wantOutcome: OutcomeAPIError, wantGaps: []time.Duration{apiErrorStallBound}, wantAPIError: "again", wantRemoved: 1,
			wantDeathCause: SessionCauseAPIError,
		},
		{
			name: "a run with no retries ends once its stall stands the stall bound past the re-send", retries: 0,
			wantOutcome: OutcomeAPIError, wantGaps: []time.Duration{apiErrorStallBound}, wantAPIError: "server_error",
			wantDeathCause: SessionCauseAPIError,
		},
		{
			name: "an API error after the re-sent turn ran past the stall bound opens a new stall with its own re-send", retries: 0,
			react: []string{"START"}, lateError: true, lateReact: []string{"START", "APIERR:again"},
			wantOutcome: OutcomeAPIError, wantGaps: []time.Duration{apiErrorStallBound, 2*apiErrorStallBound + time.Minute}, wantAPIError: "again",
			wantDeathCause: SessionCauseAPIError,
		},
		{
			name: "a run with no retries whose re-send never lands ends at twice the stall bound", retries: 0, sendsNeverLand: true,
			wantOutcome: OutcomeAPIError, wantAPIError: "server_error", wantEndAfter: 2 * apiErrorStallBound,
			wantDeathCause: SessionCauseAPIError,
		},
		{
			name: "a pause after the re-send does not count against the stall bound", retries: 0, pausedAfterSend: true,
			wantOutcome: OutcomeAPIError, wantGaps: []time.Duration{apiErrorStallBound}, wantAPIError: "server_error", wantEndAfter: 4 * apiErrorStallBound,
			wantDeathCause: SessionCauseAPIError,
		},
		{
			name: "a later wait over a re-sent stall keeps its bound and types nothing", retries: 0, resentAgo: 4 * time.Minute,
			wantOutcome: OutcomeAPIError, wantAPIError: "server_error", wantEndAfter: apiErrorStallBound - 4*time.Minute,
			wantDeathCause: SessionCauseAPIError,
		},
		{
			name: "a pause over a later wait is not hidden by sleeps only the earlier wait saw", retries: 0, resentAgo: 4 * time.Minute, resentExcluded: time.Hour, pausedAfterSend: true,
			wantOutcome: OutcomeAPIError, wantAPIError: "server_error", wantEndAfter: 3*apiErrorStallBound - 4*time.Minute,
			wantDeathCause: SessionCauseAPIError,
		},
		{
			name: "a run with no retries and every output file on disk ends done with no re-send", retries: 0, outputFirst: true,
			wantOutcome: OutcomeDone,
		},
		{
			name: "a run with no retries and no account switch leaves a usage-limit stall standing until its deadline", retries: 0, usageLimitLine: "APIERR:server_error", timeout: 3 * apiErrorStallBound,
			wantOutcome: OutcomeTimeout,
		},
		{
			name: "a re-sent turn that hits the usage limit stands with no account switch, though the limit is readable only after its turn end", retries: 0,
			react: []string{"START", "APIERR:usage_limit"}, usageLimitLine: "APIERR:usage_limit", limitLandsAfter: 10 * time.Second, timeout: 3 * apiErrorStallBound,
			wantOutcome: OutcomeTimeout, wantGaps: []time.Duration{apiErrorStallBound},
		},
		{
			name: "an API error with every output file on disk ends the run done with no re-send", retries: 2, outputFirst: true,
			wantOutcome: OutcomeDone,
		},
		{
			name: "a later turn start and turn end clear the API error, so nothing is re-sent", retries: 2, timeout: 2 * time.Minute,
			events:      "START\nAPIERR:server_error\nSTART\nSTOP:recovered\n",
			wantOutcome: OutcomeTimeout,
		},
		{
			name: "a pause covering the run holds the end until it lifts", retries: 1, covered: true,
			events:      "START\nAPIERR:first\nAPIERR:second\n",
			wantOutcome: OutcomeAPIError, wantAPIError: "second",
			wantDeathCause: SessionCauseAPIError,
		},
		{
			name: "a send that fails is tried again on a later tick", retries: 2, failSends: 1,
			react: []string{"START", "STOP:done"}, writeOutput: true,
			wantOutcome: OutcomeDone, wantGaps: []time.Duration{apiErrorRetryBackoff},
		},
		{
			name: "an API error before the prompt offset is not counted against the re-sends", retries: 1,
			events: "START\nAPIERR:old\nSTART\nAPIERR:new\n", promptOffset: int64(len("START\nAPIERR:old\n")),
			react: []string{"START", "STOP:done"}, writeOutput: true,
			wantOutcome: OutcomeDone, wantGaps: []time.Duration{apiErrorRetryBackoff},
		},
		{
			name: "a rejected model ends a run with no retries at once and removes its strand", retries: 0, ownWindow: true,
			events:      "START\nREJECT:model_not_found\n",
			wantOutcome: OutcomeAPIError, wantAPIError: "model_not_found", wantRemoved: 1,
		},
		{
			name: "a rejected model ends the run at once, spending no re-send", retries: 2, ownWindow: true,
			events:      "START\nREJECT:model_not_found\n",
			wantOutcome: OutcomeAPIError, wantAPIError: "model_not_found", wantRemoved: 1,
		},
		{
			name: "a rejected model with every output file on disk ends the run done", retries: 0, outputFirst: true, ownWindow: true,
			events:      "START\nREJECT:model_not_found\n",
			wantOutcome: OutcomeDone, wantRemoved: 1,
		},
		{
			name: "a pause covering the run holds the rejected-model end until it lifts", retries: 0, covered: true, ownWindow: true,
			events:      "START\nREJECT:model_not_found\n",
			wantOutcome: OutcomeAPIError, wantAPIError: "model_not_found", wantRemoved: 1,
		},
		{
			name: "earlier API errors in the events file count against the re-sends", retries: 2,
			events:      "START\nAPIERR:first\nAPIERR:second\nAPIERR:third\n",
			wantOutcome: OutcomeAPIError, wantAPIError: "third",
			wantDeathCause: SessionCauseAPIError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			engine := &sessionFakeEngine{waitingEngine: waitingEngine{fakeEngine: fakeEngine{StartupScript: []StartupState{StartupReady}}}, liveness: LivenessAlive}
			engine.usageLimitLine = tt.usageLimitLine
			fc := newFakeClock(time.Now())
			start := fc.Now()
			output := filepath.Join(t.TempDir(), "out.md")
			status := liveStrandStatus(true)
			if tt.ownWindow {
				status[0].Strands[0].OwnWindow, status[0].Strands[0].Present = true, true
			}
			failSends := tt.failSends
			if tt.sendsNeverLand {
				failSends = math.MaxInt
			}
			pane := &reactingReed{echoReed: &echoReed{fakeReed: &fakeReed{StatusQueue: status}, pane: "❯ "}, failSends: failSends}
			fx := newFixture(t, pane, engine, withConfig(gateConfig))
			var clk Clock = fc
			var sentAt []time.Time
			if tt.limitLandsAfter > 0 {
				engine.usageLimitLanded = func() bool {
					return len(sentAt) > 0 && fc.Now().Sub(sentAt[0]) >= tt.limitLandsAfter
				}
			}
			var run *Run
			// everyTick runs on each of the run's sleeps, to act at a run-clock time.
			var everyTick func()
			if tt.lateError {
				appended := false
				everyTick = func() {
					if !appended && len(sentAt) == 1 && fc.Now().Sub(sentAt[0]) >= apiErrorStallBound+time.Minute {
						appended = true
						appendEventsLine(t, run.state.EventsPath, "APIERR:late")
					}
				}
			}
			if tt.pausedAfterSend {
				var pausedAt time.Time
				var resume func(time.Time)
				everyTick = func() {
					switch {
					// The pause begins a minute after the re-send, which a recorded one made before Wait started.
					case resume == nil && (len(sentAt) == 1 && fc.Now().Sub(sentAt[0]) >= time.Minute || tt.resentAgo > 0 && fc.Now().Sub(start) >= time.Minute):
						pausedAt = fc.Now()
						var geometry pauserecord.Geometry
						geometry, resume = coverHub(t, pausedAt)
						fx.Runner.SetPause(geometry)
					case resume != nil && !pausedAt.IsZero() && fc.Now().Sub(pausedAt) >= 2*apiErrorStallBound:
						resume(fc.Now())
						pausedAt = time.Time{}
					}
				}
			}
			if everyTick != nil {
				clk = &multiStepClock{fakeClock: fc, steps: slices.Repeat([]func(){everyTick}, 1<<17)}
			}
			lifted := false
			if tt.covered {
				geometry, resume := coverHub(t, fc.Now())
				fx.Runner.SetPause(geometry)
				clk = &multiStepClock{fakeClock: fc, steps: []func(){func() {
					resume(fc.Now())
					lifted = true
				}}}
			}
			timeout := cmp.Or(tt.timeout, time.Hour)
			state := RunState{StrandGUID: "strand-1", SessionID: "session-1", PromptOffset: tt.promptOffset}
			if tt.resentAgo > 0 {
				state.APIErrorResend = &APIErrorResend{Offset: int64(len(defaultEvents)), At: start.Add(-tt.resentAgo), Excluded: tt.resentExcluded}
			}
			run = fx.newRun(Spec{OutputFiles: []string{output}, Timeout: timeout, APIErrorRetries: tt.retries},
				withRunState(state),
				withRunEvents(cmp.Or(tt.events, defaultEvents)),
				withRunOffset(tt.promptOffset),
				withRunClock(clk, start.Add(timeout)),
			)
			pane.react = func() {
				sentAt = append(sentAt, fc.Now())
				if tt.writeOutput {
					if err := os.WriteFile(output, []byte("done"), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				react := tt.react
				if len(sentAt) > 1 && tt.lateReact != nil {
					react = tt.lateReact
				}
				for _, line := range react {
					appendEventsLine(t, run.state.EventsPath, line)
				}
			}
			if tt.outputFirst {
				if err := os.WriteFile(output, []byte("done"), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			result, err := run.Wait()

			if err != nil {
				t.Fatalf("Wait() error: %v", err)
			}
			if result.Outcome != tt.wantOutcome || result.APIError != tt.wantAPIError {
				t.Errorf("Wait() outcome, API error = %q, %q; want %q, %q", result.Outcome, result.APIError, tt.wantOutcome, tt.wantAPIError)
			}
			if result.DeathCause != tt.wantDeathCause {
				t.Errorf("Wait() death cause = %q; want %q", result.DeathCause, tt.wantDeathCause)
			}
			if lasted := fc.Now().Sub(start); tt.wantEndAfter > 0 && (lasted < tt.wantEndAfter || lasted > tt.wantEndAfter+10*time.Second) {
				t.Errorf("Wait() ended after %v; want %v, within a few ticks", lasted, tt.wantEndAfter)
			}
			if !tt.sendsNeverLand && pane.failSends != 0 {
				t.Errorf("failSends left = %d; want 0, every failing send attempted", pane.failSends)
			}
			if tt.ownWindow && len(pane.RemoveStrandCalls) != tt.wantRemoved {
				t.Errorf("RemoveStrand calls = %d; want %d", len(pane.RemoveStrandCalls), tt.wantRemoved)
			}
			if tt.covered && !lifted {
				t.Error("Wait() ended the run while a pause covered it; want it held until the pause lifted")
			}
			if len(pane.typed) != len(tt.wantGaps) {
				t.Fatalf("typed = %q; want %d re-sends", pane.typed, len(tt.wantGaps))
			}
			errorAt := start
			for i, text := range pane.typed {
				if text != apiErrorRetryLine {
					t.Errorf("typed[%d] = %q; want %q", i, text, apiErrorRetryLine)
				}
				if gap := sentAt[i].Sub(errorAt); gap < tt.wantGaps[i] || gap > tt.wantGaps[i]+10*time.Second {
					t.Errorf("re-send %d came %v after its API error; want the back-off %v, within a few ticks", i+1, gap, tt.wantGaps[i])
				}
				errorAt = sentAt[i]
			}
		})
	}
}
