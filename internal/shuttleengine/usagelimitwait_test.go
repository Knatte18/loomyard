// usagelimitwait_test.go covers a run's wait at a usage limit that its engine's account switch did not move it past:
// Wait's hold of the limited turn end and the hold of a run no Wait awaits.

package shuttleengine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// usageLimitLine is the events line limitWaitEngine reads as the provider's usage limit.
const usageLimitLine = "APIERR:usage_limit"

// limitWaitEngine is a sessionFakeEngine whose usage-limit line is both an API-error turn end and a Stop event.
// A provider's usage limit is both.
// The limit states the reset resets returns, and none when resets is nil.
// The account switch answers relaunch or switchErr.
// With signalOnly set, the usage-limit line is an API-error turn end alone.
// The event parser then yields no event from it.
type limitWaitEngine struct {
	*sessionFakeEngine

	resets     func() time.Time
	relaunch   bool
	switchErr  error
	signalOnly bool
	// parseFailures is how many reads of the events file fail before one succeeds.
	parseFailures int

	mu   sync.Mutex
	asks int
}

func newLimitWaitEngine(resets func() time.Time) *limitWaitEngine {
	inner := &sessionFakeEngine{
		waitingEngine:  waitingEngine{fakeEngine: fakeEngine{StartupScript: []StartupState{StartupReady}}},
		liveness:       LivenessAlive,
		usageLimitLine: usageLimitLine,
	}
	return &limitWaitEngine{sessionFakeEngine: inner, resets: resets}
}

func (e *limitWaitEngine) ParseEvents(data []byte) ([]Event, error) {
	e.mu.Lock()
	failing := e.parseFailures > 0
	if failing {
		e.parseFailures--
	}
	e.mu.Unlock()
	if failing {
		return nil, errors.New("events file unreadable")
	}
	var events []Event
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == usageLimitLine {
			if !e.signalOnly {
				events = append(events, Event{Kind: EventStop, Message: "usage limit", Raw: []byte(usageLimitLine)})
			}
			continue
		}
		parsed, err := e.sessionFakeEngine.ParseEvents([]byte(line))
		if err != nil {
			return nil, err
		}
		events = append(events, parsed...)
	}
	return events, nil
}

func (e *limitWaitEngine) TurnEndActivity(turnEnd Event) TurnEndActivity {
	if !e.TurnEndUsageLimited(turnEnd) {
		return e.sessionFakeEngine.TurnEndActivity(turnEnd)
	}
	limit := UsageLimit{Limited: true}
	if e.resets != nil {
		limit.ResetsAt = e.resets()
	}
	return TurnEndActivity{APIError: true, APIErrorText: "usage_limit", UsageLimit: limit}
}

func (e *limitWaitEngine) SwitchAccount(string, Event) (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.asks++
	return e.relaunch, e.switchErr
}

func (e *limitWaitEngine) switchAsks() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.asks
}

var (
	_ AccountSwitcher  = (*limitWaitEngine)(nil)
	_ UsageLimitReader = (*limitWaitEngine)(nil)
	_ ActivityReader   = (*limitWaitEngine)(nil)
)

// skipClock is a fakeClock whose sleeps each move it by skip until it reaches skipUntil, and by their own length after.
// It lets a Wait cross a wait of days in a few ticks and then tick by its poll interval.
// steps maps a sleep's number, counted from one, to what runs once that sleep has passed.
type skipClock struct {
	*fakeClock

	skip      time.Duration
	skipUntil time.Time
	steps     map[int]func()
	sleeps    int
}

func (c *skipClock) Sleep(d time.Duration) {
	if now := c.Now(); now.Before(c.skipUntil) {
		d = min(c.skip, c.skipUntil.Sub(now))
	}
	c.fakeClock.Sleep(d)
	c.sleeps++
	if step := c.steps[c.sleeps]; step != nil {
		step()
	}
}

var _ AwakeClock = (*skipClock)(nil)

// stopReed is a reactingReed whose status drops the strand once the strand was removed.
type stopReed struct {
	*reactingReed
}

func (r *stopReed) Status() (reedengine.StatusResult, error) {
	if len(r.RemoveStrandCalls) > 0 {
		return reedengine.StatusResult{}, nil
	}
	return r.reactingReed.Status()
}

// limitWaitRow is one case of TestWait_UsageLimitTheSwitchDoesNotTakeIsWaitedOut.
type limitWaitRow struct {
	name string
	// resetsIn is how long after the limit's reading its stated reset lies; zero states none.
	resetsIn time.Duration
	// skip and skipFor have the clock move by skip per sleep for skipFor from the start.
	skip, skipFor time.Duration
	// reacts is what the session appends to its events file after each line typed into its pane, one list per line.
	// The output file is written before the last list.
	reacts [][]string
	// steps maps a sleep's number to what runs once it has passed.
	steps func(h *limitWaitHarness) map[int]func()
	// seedWait seeds the record with an unended wait, ending seedWaitEnd after the start, over a turn end already read.
	seedWait    bool
	seedWaitEnd time.Duration
	// events is the events file the run starts over: the session's start and the limited turn end when empty.
	events string
	// failSends is how many lines typed into the pane it refuses before it takes one.
	failSends int
	// parseFailures is how many reads of the events file the engine fails first.
	parseFailures int
	// pause gives the run's runner a pause record, at the harness's pausePath, for a step to cover the run with.
	pause bool
	// readOnlyRunDir makes the run's directory read-only before Wait, so no write of the record succeeds.
	readOnlyRunDir bool
	// signalOnly makes the limited turn end an API-error turn end alone, in a run whose spec sets no API-error re-sends.
	signalOnly bool
	check      func(t *testing.T, h *limitWaitHarness)
}

// limitWaitHarness is a run on a fixed account whose session ended a turn on the usage limit, and what Wait left.
type limitWaitHarness struct {
	engine *limitWaitEngine
	reed   *stopReed
	run    *Run
	output string
	start  time.Time
	clock  *skipClock
	// pausePath is the pause record of a row with a pause.
	pausePath string

	sentAt []time.Time
	result Result
	err    error
	record RunState
}

// sentAfter fails unless the i-th line typed is the re-send line, typed from least to least+5s after the start.
func (h *limitWaitHarness) sentAfter(t *testing.T, i int, least time.Duration) {
	t.Helper()
	if len(h.reed.typed) <= i {
		t.Fatalf("typed = %q; want a re-send at index %d", h.reed.typed, i)
	}
	if h.reed.typed[i] != usageLimitResumeLine {
		t.Errorf("typed[%d] = %q; want %q", i, h.reed.typed[i], usageLimitResumeLine)
	}
	if gap := h.sentAt[i].Sub(h.start); gap < least || gap > least+5*time.Second {
		t.Errorf("re-send %d came %v after the start; want %v, within a few ticks", i+1, gap, least)
	}
}

// waitsRecorded fails unless the record holds n waits, every one ended.
func (h *limitWaitHarness) waitsRecorded(t *testing.T, n int) {
	t.Helper()
	if len(h.record.UsageLimitWaits) != n {
		t.Fatalf("recorded waits = %+v; want %d", h.record.UsageLimitWaits, n)
	}
	for i, wait := range h.record.UsageLimitWaits {
		if !wait.Ended {
			t.Errorf("recorded wait %d = %+v; want it ended", i, wait)
		}
	}
}

func runLimitWait(t *testing.T, row limitWaitRow) *limitWaitHarness {
	t.Helper()
	fc := newFakeClock(time.Now())
	h := &limitWaitHarness{start: fc.Now()}
	var resets func() time.Time
	if row.resetsIn > 0 {
		resets = func() time.Time { return fc.Now().Add(row.resetsIn) }
	}
	h.engine = newLimitWaitEngine(resets)
	h.engine.parseFailures = row.parseFailures
	h.engine.signalOnly = row.signalOnly
	h.reed = &stopReed{reactingReed: &reactingReed{echoReed: &echoReed{fakeReed: &fakeReed{StatusQueue: liveStrandStatus(true)}, pane: "❯ "}, failSends: row.failSends}}
	// A stop shows only at a liveness check, so every tick makes one.
	config := gateConfig
	config.LivenessEveryNPolls = 1
	fx := newFixture(t, h.reed, h.engine, withConfig(config))
	if row.pause {
		h.pausePath = filepath.Join(t.TempDir(), pauserecord.RecordFileName)
		fx.Runner.SetPause(pauserecord.Geometry{RecordPath: h.pausePath, Slug: "slug"})
	}
	clock := &skipClock{fakeClock: fc, skip: row.skip, skipUntil: h.start.Add(row.skipFor)}
	h.clock = clock
	h.output = filepath.Join(t.TempDir(), "out.md")
	events := row.events
	if events == "" {
		events = "START\n" + usageLimitLine + "\n"
	}
	state := RunState{StrandGUID: "strand-1", SessionID: "session-1", Outcome: runOutcomeRunning, Started: true}
	var offset int64
	if row.seedWait {
		offset = int64(len(events))
		state.UsageLimitWaits = []UsageLimitWait{{Start: h.start.Add(-10 * time.Minute), End: h.start.Add(row.seedWaitEnd), Offset: offset}}
	}
	const timeout = 2 * time.Minute
	retries := 2
	if row.signalOnly {
		retries = 0
	}
	h.run = fx.newRun(Spec{OutputFiles: []string{h.output}, Timeout: timeout, APIErrorRetries: retries, KeepPane: true},
		withRunState(state), withRunEvents(events), withRunOffset(offset), withRunClock(clock, h.start.Add(timeout)))
	if row.steps != nil {
		clock.steps = row.steps(h)
	}
	h.reed.react = func() {
		h.sentAt = append(h.sentAt, fc.Now())
		sent := len(h.sentAt)
		if sent > len(row.reacts) {
			return
		}
		if sent == len(row.reacts) {
			writeOutputFile(t, h.output)
		}
		for _, line := range row.reacts[sent-1] {
			appendEventsLine(t, h.run.state.EventsPath, line)
		}
	}

	if row.readOnlyRunDir {
		// The record is on disk before the directory turns read-only, as a started run's is, so a later write reloads it.
		if err := saveRunState(h.run.runDir, h.run.state); err != nil {
			t.Fatalf("save the run record: %v", err)
		}
		permkit.Chmod(t, h.run.runDir, 0o555)
		probe := filepath.Join(h.run.runDir, "probe")
		if err := os.WriteFile(probe, nil, 0o644); err == nil {
			_ = os.Remove(probe)
			t.Skip("the run directory stays writable under this user, so the record write cannot be made to fail")
		}
	}

	h.result, h.err = h.run.Wait()
	if row.readOnlyRunDir {
		if err := os.Chmod(h.run.runDir, 0o755); err != nil {
			t.Fatalf("make the run directory writable again: %v", err)
		}
	}

	record, found, err := loadRunState(h.run.runDir)
	if err != nil || !found {
		t.Fatalf("read the run record: found %v, error %v", found, err)
	}
	h.record = record
	return h
}

// liftPause ends the one live entry of the pause record at path, at the time at.
func liftPause(t *testing.T, path string, at time.Time) {
	t.Helper()
	_, err := pauserecord.Update(path, at, func(record *pauserecord.Record) error {
		entry := record.Live[0]
		entry.ResumedAt = at
		record.Live = nil
		record.Resumed = append(record.Resumed, entry)
		return nil
	})
	if err != nil {
		t.Fatalf("lift the pause: %v", err)
	}
}

func writeOutputFile(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("done"), 0o644); err != nil {
		t.Fatalf("write the output file: %v", err)
	}
}

// TestWait_UsageLimitTheSwitchDoesNotTakeIsWaitedOut pins Wait's hold of a turn end.
// The usage limit ended that turn end on a fixed account.
// Every run's own deadline is two minutes, shorter than any wait.
func TestWait_UsageLimitTheSwitchDoesNotTakeIsWaitedOut(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	finished := []string{"START", "STOP:done"}
	tests := []limitWaitRow{
		{
			name: "ATurnEndIsHeldUncountedPastTheDeadlineAndReSentOnceAfterTheReset", resetsIn: 5 * time.Minute,
			reacts: [][]string{finished},
			check: func(t *testing.T, h *limitWaitHarness) {
				if h.err != nil || h.result.Outcome != OutcomeDone {
					t.Fatalf("Wait() = outcome %q, error %v; want done", h.result.Outcome, h.err)
				}
				if len(h.reed.typed) != 1 {
					t.Fatalf("typed = %q; want the one re-send after the reset, and no API-error re-send", h.reed.typed)
				}
				h.sentAfter(t, 0, 5*time.Minute)
				if got := h.engine.switchAsks(); got != 1 {
					t.Errorf("switch asks = %d; want 1", got)
				}
				h.waitsRecorded(t, 1)
				if wait := h.record.UsageLimitWaits[0]; !wait.Start.Equal(h.start) || wait.End.Before(h.start.Add(5*time.Minute)) {
					t.Errorf("recorded wait = %+v; want it from the limit's reading to the re-send", wait)
				}
			},
		},
		{
			name: "AnAPIErrorStallOnTheLimitInARunWithNoReSendsIsWaitedOutAndReSentOnceAfterTheReset", resetsIn: 5 * time.Minute, signalOnly: true,
			reacts: [][]string{finished},
			check: func(t *testing.T, h *limitWaitHarness) {
				if h.err != nil || h.result.Outcome != OutcomeDone {
					t.Fatalf("Wait() = outcome %q, error %v; want done", h.result.Outcome, h.err)
				}
				if len(h.reed.typed) != 1 {
					t.Fatalf("typed = %q; want the one re-send after the reset, and no API-error re-send", h.reed.typed)
				}
				// The limit is read once the stall has stood for the settle, and its reset lies five minutes past that reading.
				h.sentAfter(t, 0, apiErrorRetryBackoff+5*time.Minute)
				if got := h.engine.switchAsks(); got != 1 {
					t.Errorf("switch asks = %d; want 1", got)
				}
				h.waitsRecorded(t, 1)
			},
		},
		{
			name: "AResetAYearOutIsReSentSevenDaysAfterTheLimit", resetsIn: 365 * 24 * time.Hour,
			skip: time.Hour, skipFor: usageLimitWaitCap - time.Minute,
			reacts: [][]string{finished},
			check: func(t *testing.T, h *limitWaitHarness) {
				if h.err != nil || h.result.Outcome != OutcomeDone {
					t.Fatalf("Wait() = outcome %q, error %v; want done", h.result.Outcome, h.err)
				}
				h.sentAfter(t, 0, 7*24*time.Hour)
			},
		},
		{
			name: "ALimitThatStatesNoResetIsReSentTheFallbackAfterIt",
			skip: time.Minute, skipFor: UsageLimitFallback - time.Minute,
			reacts: [][]string{finished},
			check: func(t *testing.T, h *limitWaitHarness) {
				if h.err != nil || h.result.Outcome != OutcomeDone {
					t.Fatalf("Wait() = outcome %q, error %v; want done", h.result.Outcome, h.err)
				}
				h.sentAfter(t, 0, UsageLimitFallback)
			},
		},
		{
			name: "AnotherLimitAfterTheReSendStartsAnotherWait", resetsIn: 5 * time.Minute,
			reacts: [][]string{{"START", usageLimitLine}, finished},
			check: func(t *testing.T, h *limitWaitHarness) {
				if h.err != nil || h.result.Outcome != OutcomeDone {
					t.Fatalf("Wait() = outcome %q, error %v; want done", h.result.Outcome, h.err)
				}
				if len(h.reed.typed) != 2 {
					t.Fatalf("typed = %q; want two re-sends", h.reed.typed)
				}
				h.sentAfter(t, 0, 5*time.Minute)
				if gap := h.sentAt[1].Sub(h.sentAt[0]); gap < 5*time.Minute {
					t.Errorf("the second re-send came %v after the first; want the second limit's reset waited out", gap)
				}
				if got := h.engine.switchAsks(); got != 2 {
					t.Errorf("switch asks = %d; want one per limit", got)
				}
				h.waitsRecorded(t, 2)
			},
		},
		{
			name: "AStopDuringTheWaitEndsTheRun", resetsIn: 5 * time.Minute,
			steps: func(h *limitWaitHarness) map[int]func() {
				return map[int]func(){3: func() {
					if err := h.run.Stop(); err != nil {
						t.Errorf("Run.Stop() error: %v", err)
					}
				}}
			},
			check: func(t *testing.T, h *limitWaitHarness) {
				if h.err != nil || h.result.Outcome != OutcomeDied {
					t.Fatalf("Wait() = outcome %q, error %v; want died", h.result.Outcome, h.err)
				}
				if len(h.reed.typed) != 0 {
					t.Errorf("typed = %q; want nothing", h.reed.typed)
				}
			},
		},
		{
			name: "ATurnTheSessionTakesUpDuringTheWaitEndsItWithNoReSend", resetsIn: 5 * time.Minute,
			steps: func(h *limitWaitHarness) map[int]func() {
				return map[int]func(){3: func() {
					writeOutputFile(t, h.output)
					appendEventsLine(t, h.run.state.EventsPath, "START")
					appendEventsLine(t, h.run.state.EventsPath, "STOP:done")
				}}
			},
			check: func(t *testing.T, h *limitWaitHarness) {
				if h.err != nil || h.result.Outcome != OutcomeDone {
					t.Fatalf("Wait() = outcome %q, error %v; want done", h.result.Outcome, h.err)
				}
				if len(h.reed.typed) != 0 {
					t.Errorf("typed = %q; want nothing", h.reed.typed)
				}
				h.waitsRecorded(t, 1)
				if end := h.record.UsageLimitWaits[0].End; !end.Before(h.start.Add(5 * time.Minute)) {
					t.Errorf("recorded wait ends at %v; want it ended at the turn start, before the reset", end)
				}
			},
		},
		{
			name: "AnUnendedWaitTheRecordHoldsGoesOnInALaterWaitWithNoNewAsk", seedWait: true, seedWaitEnd: 2 * time.Minute,
			reacts: [][]string{finished},
			check: func(t *testing.T, h *limitWaitHarness) {
				if h.err != nil || h.result.Outcome != OutcomeDone {
					t.Fatalf("Wait() = outcome %q, error %v; want done", h.result.Outcome, h.err)
				}
				if len(h.reed.typed) != 1 {
					t.Fatalf("typed = %q; want the one re-send, and no API-error re-send", h.reed.typed)
				}
				h.sentAfter(t, 0, 2*time.Minute)
				if got := h.engine.switchAsks(); got != 0 {
					t.Errorf("switch asks = %d; want none", got)
				}
				h.waitsRecorded(t, 1)
			},
		},
		{
			name: "ATurnStartReadInTheBatchOfTheLimitEndsTheWaitAtOnceWithNoReSend", resetsIn: 5 * time.Minute,
			events: "START\n" + usageLimitLine + "\nSTART\n",
			check: func(t *testing.T, h *limitWaitHarness) {
				if h.err != nil || h.result.Outcome != OutcomeTimeout {
					t.Fatalf("Wait() = outcome %q, error %v; want the run timing out on its own deadline", h.result.Outcome, h.err)
				}
				if len(h.reed.typed) != 0 {
					t.Errorf("typed = %q; want nothing", h.reed.typed)
				}
				h.waitsRecorded(t, 1)
				if end := h.record.UsageLimitWaits[0].End; !end.Before(h.start.Add(5 * time.Minute)) {
					t.Errorf("recorded wait ends at %v; want it ended at once, before the reset", end)
				}
			},
		},
		{
			name: "APauseCoveringTheRunAtTheResetHoldsTheReSendUntilItLifts", resetsIn: 5 * time.Minute, pause: true,
			steps: func(h *limitWaitHarness) map[int]func() {
				return map[int]func(){
					1:   func() { addLiveEntry(t, h.pausePath, pauserecord.ScopeHub, h.clock.Now()) },
					310: func() { liftPause(t, h.pausePath, h.clock.Now()) },
				}
			},
			reacts: [][]string{finished},
			check: func(t *testing.T, h *limitWaitHarness) {
				if h.err != nil || h.result.Outcome != OutcomeDone {
					t.Fatalf("Wait() = outcome %q, error %v; want done", h.result.Outcome, h.err)
				}
				if len(h.reed.typed) != 1 {
					t.Fatalf("typed = %q; want the one re-send, after the pause lifted", h.reed.typed)
				}
				if gap := h.sentAt[0].Sub(h.start); gap < 310*time.Second {
					t.Errorf("the re-send came %v after the start; want it held until the pause lifted at 310s", gap)
				}
				h.waitsRecorded(t, 1)
			},
		},
		{
			name: "AReSendThePaneRefusesOnceIsTypedOnALaterTick", resetsIn: 5 * time.Minute, failSends: 1,
			reacts: [][]string{finished},
			check: func(t *testing.T, h *limitWaitHarness) {
				if h.err != nil || h.result.Outcome != OutcomeDone {
					t.Fatalf("Wait() = outcome %q, error %v; want done", h.result.Outcome, h.err)
				}
				if len(h.reed.typed) != 1 {
					t.Fatalf("typed = %q; want the one re-send, on a tick after the refused one", h.reed.typed)
				}
				h.sentAfter(t, 0, 5*time.Minute)
				h.waitsRecorded(t, 1)
			},
		},
		{
			name: "ALimitTheAPIErrorWatchReadATickBeforeTheHoldIsNotReSentAsAnAPIError", resetsIn: 5 * time.Minute, parseFailures: 1,
			reacts: [][]string{finished},
			check: func(t *testing.T, h *limitWaitHarness) {
				if h.err != nil || h.result.Outcome != OutcomeDone {
					t.Fatalf("Wait() = outcome %q, error %v; want done", h.result.Outcome, h.err)
				}
				if len(h.reed.typed) != 1 {
					t.Fatalf("typed = %q; want the one resume line and no API-error re-send", h.reed.typed)
				}
				h.sentAfter(t, 0, 5*time.Minute)
				h.waitsRecorded(t, 1)
			},
		},
		{
			name: "AWaitTheRecordNeverTookStillCountsForTheRunsDeadlineOnceItEnds", resetsIn: 5 * time.Minute, readOnlyRunDir: true,
			// The output file comes only 30s after the re-send, so the deadline decides the run until then.
			steps: func(h *limitWaitHarness) map[int]func() {
				return map[int]func(){335: func() {
					writeOutputFile(t, h.output)
					appendEventsLine(t, h.run.state.EventsPath, "START")
					appendEventsLine(t, h.run.state.EventsPath, "STOP:done")
				}}
			},
			check: func(t *testing.T, h *limitWaitHarness) {
				if h.err != nil || h.result.Outcome != OutcomeDone {
					t.Fatalf("Wait() = outcome %q, error %v; want done after the one re-send, not a timeout", h.result.Outcome, h.err)
				}
				if len(h.reed.typed) != 1 {
					t.Fatalf("typed = %q; want the one re-send", h.reed.typed)
				}
				h.sentAfter(t, 0, 5*time.Minute)
			},
		},
		{
			name: "AWaitTheRecordNeverTookIsRecordedEndedWhenALaterWriteSucceeds", resetsIn: 5 * time.Minute, readOnlyRunDir: true,
			steps: func(h *limitWaitHarness) map[int]func() {
				return map[int]func(){
					// The begin write failed on the first tick; the end write comes after the directory is writable again.
					2: func() {
						if err := os.Chmod(h.run.runDir, 0o755); err != nil {
							t.Errorf("make the run directory writable: %v", err)
						}
					},
					335: func() {
						writeOutputFile(t, h.output)
						appendEventsLine(t, h.run.state.EventsPath, "START")
						appendEventsLine(t, h.run.state.EventsPath, "STOP:done")
					},
				}
			},
			check: func(t *testing.T, h *limitWaitHarness) {
				if h.err != nil || h.result.Outcome != OutcomeDone {
					t.Fatalf("Wait() = outcome %q, error %v; want done after the one re-send, not a timeout", h.result.Outcome, h.err)
				}
				h.waitsRecorded(t, 1)
			},
		},
		{
			name: "AWaitTheRecordNeverTookStillCountsOnceALaterWriteSucceeds", resetsIn: 5 * time.Minute, readOnlyRunDir: true,
			// The directory is read-only through the first wait's end and writable once the first re-send went out.
			// The second limit then comes on a later tick, so its record write succeeds.
			// The output file comes 30s after the second re-send, so the deadline decides the run unless both waits count.
			reacts: [][]string{{"START"}, {}, {}},
			steps: func(h *limitWaitHarness) map[int]func() {
				steps := make(map[int]func())
				writable, limitAt, finishAt := false, 0, 0
				for n := 1; n <= 900; n++ {
					steps[n] = func() {
						if !writable && len(h.reed.typed) >= 1 {
							if err := os.Chmod(h.run.runDir, 0o755); err != nil {
								t.Errorf("make the run directory writable: %v", err)
							}
							writable, limitAt = true, n
						}
						if n == limitAt {
							appendEventsLine(t, h.run.state.EventsPath, "START")
							appendEventsLine(t, h.run.state.EventsPath, usageLimitLine)
						}
						if len(h.reed.typed) >= 2 && finishAt == 0 {
							finishAt = n + 30
						}
						if n == finishAt {
							writeOutputFile(t, h.output)
							appendEventsLine(t, h.run.state.EventsPath, "START")
							appendEventsLine(t, h.run.state.EventsPath, "STOP:done")
						}
					}
				}
				return steps
			},
			check: func(t *testing.T, h *limitWaitHarness) {
				if h.err != nil || h.result.Outcome != OutcomeDone {
					t.Fatalf("Wait() = outcome %q, error %v; want done, since both waits count for the deadline", h.result.Outcome, h.err)
				}
				if len(h.reed.typed) != 2 {
					t.Fatalf("typed = %q; want two re-sends", h.reed.typed)
				}
				h.waitsRecorded(t, 2)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.check(t, runLimitWait(t, tt))
		})
	}
}

// TestRun_ObservePause_CountsAnEndedUsageLimitWaitTheRecordNeverTook pins that a wait kept apart from the record counts.
// A write that reloads the run's copy of the record, such as a relaunch mark, leaves the copy without the wait.
func TestRun_ObservePause_CountsAnEndedUsageLimitWaitTheRecordNeverTook(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	clock := newFakeClock(time.Now())
	start := clock.Now()
	const timeout = 2 * time.Minute
	fx := newFixture(t, &fakeReed{}, newLimitWaitEngine(nil))
	run := fx.newRun(Spec{Timeout: timeout}, withRunClock(clock, start.Add(timeout)))
	run.unrecordedUsageWaits = []UsageLimitWait{{Start: start, End: start.Add(5 * time.Minute), Offset: 25, Ended: true}}
	clock.Sleep(10 * time.Minute)

	run.observePause()

	if want := start.Add(timeout + 5*time.Minute); !run.deadline.Equal(want) {
		t.Errorf("deadline = %v; want %v, the wait's five minutes added", run.deadline, want)
	}
}

// TestRun_UpdateRelaunchRecord_CarriesAnEndedWaitTwoFailedWritesLeftOut pins that an ended wait reaches the record.
// The writes that begin and end the wait both fail, and the next record write that succeeds carries the wait.
func TestRun_UpdateRelaunchRecord_CarriesAnEndedWaitTwoFailedWritesLeftOut(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	clock := newFakeClock(time.Now())
	start := clock.Now()
	const timeout = 2 * time.Minute
	fx := newFixture(t, &fakeReed{}, newLimitWaitEngine(nil))
	run := fx.newRun(Spec{Timeout: timeout},
		withRunState(RunState{StrandGUID: "strand-1", Outcome: runOutcomeRunning, Started: true}),
		withRunEvents("START\n"+usageLimitLine+"\n"), withRunClock(clock, start.Add(timeout)))
	if err := saveRunState(run.runDir, run.state); err != nil {
		t.Fatalf("save the run record: %v", err)
	}
	permkit.Chmod(t, run.runDir, 0o555)
	probe := filepath.Join(run.runDir, "probe")
	if err := os.WriteFile(probe, nil, 0o644); err == nil {
		_ = os.Remove(probe)
		t.Skip("the run directory stays writable under this user, so the record write cannot be made to fail")
	}
	const offset = 25
	run.beginUsageLimitWait(Event{Kind: EventStop, Raw: []byte(usageLimitLine)}, offset)
	clock.Sleep(5 * time.Minute)
	run.finishUsageLimitWait()
	if _, err := run.updateRelaunchRecord(func(rs *RunState) { rs.RelaunchingAt = "marked" }); err == nil {
		t.Fatal("updateRelaunchRecord() on a read-only run directory succeeded; want an error")
	}
	if err := os.Chmod(run.runDir, 0o755); err != nil {
		t.Fatalf("make the run directory writable again: %v", err)
	}

	if _, err := run.updateRelaunchRecord(func(rs *RunState) { rs.RelaunchingAt = "marked" }); err != nil {
		t.Fatalf("updateRelaunchRecord() error: %v", err)
	}

	record, found, err := loadRunState(run.runDir)
	if err != nil || !found {
		t.Fatalf("read the run record: found %v, error %v", found, err)
	}
	if len(record.UsageLimitWaits) != 1 {
		t.Fatalf("recorded waits = %+v; want the one ended wait", record.UsageLimitWaits)
	}
	wait := record.UsageLimitWaits[0]
	if !wait.Start.Equal(start) || !wait.End.Equal(start.Add(5*time.Minute)) || wait.Offset != offset || !wait.Ended {
		t.Errorf("recorded wait = %+v; want ended, from %v to five minutes later, at offset %d", wait, start, offset)
	}
}

// limitReadingEngine reads a usage limit as limitWaitEngine does and has no account switch.
type limitReadingEngine struct {
	*limitWaitEngine
}

// SwitchAccount hides limitWaitEngine's switch, so the engine does not satisfy AccountSwitcher.
func (limitReadingEngine) SwitchAccount() {}

// TestRunner_HoldAtUsageLimit pins the hold of a run no Wait awaits at a usage limit, and the read of its recorded wait.
func TestRunner_HoldAtUsageLimit(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	limited := Event{Kind: EventStop, Raw: []byte(usageLimitLine)}
	tests := []struct {
		name    string
		turnEnd Event
		// events is the events file the call reads; the session's start, the limited turn end and a stop when empty.
		events string
		// noSwitch gives the engine no account switch.
		noSwitch  bool
		relaunch  bool
		switchErr bool
		// wantHeld is the first call's answer, and wantAsks the switch asks it makes.
		wantHeld bool
		wantErr  bool
		wantAsks int
		// wantWaited is the wait the record holds over the whole day after the call.
		wantWaited time.Duration
	}{
		{name: "AFixedAccountIsHeldAndItsWaitRecorded", turnEnd: limited, wantHeld: true, wantAsks: 1, wantWaited: 24 * time.Hour},
		{name: "ASwitchThatMovesTheWorktreeHoldsNothing", turnEnd: limited, relaunch: true, wantAsks: 1},
		{name: "AFailedSwitchHoldsNothingAndReturnsItsError", turnEnd: limited, switchErr: true, wantErr: true, wantAsks: 1},
		{name: "ATurnEndThatIsNoUsageLimitHoldsNothing", turnEnd: Event{Kind: EventStop, Raw: []byte("STOP:done")}},
		{name: "ATurnEndTheEventsFileLacksHoldsNothing", turnEnd: limited, events: "START\n"},
		{name: "AnEngineWithNoAccountSwitchHoldsNothing", turnEnd: limited, noSwitch: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fc := newFakeClock(time.Now())
			start := fc.Now()
			engine := newLimitWaitEngine(func() time.Time { return start.Add(365 * 24 * time.Hour) })
			engine.relaunch = tt.relaunch
			if tt.switchErr {
				engine.switchErr = os.ErrPermission
			}
			var held Engine = engine
			if tt.noSwitch {
				held = &limitReadingEngine{limitWaitEngine: engine}
			}
			reed := &echoReed{fakeReed: &fakeReed{StatusQueue: liveStrandStatus(true)}, pane: "❯ "}
			fx := newFixture(t, reed, held, withConfig(gateConfig), withClock(fc), withStrand("strand-1"))
			events := tt.events
			if events == "" {
				events = "START\n" + usageLimitLine + "\nSTOP:done\n"
			}
			if err := os.WriteFile(fx.EventsPath, []byte(events), 0o644); err != nil {
				t.Fatalf("seed the events file: %v", err)
			}

			isHeld, err := fx.Runner.HoldAtUsageLimit("strand-1", tt.turnEnd)

			if isHeld != tt.wantHeld || (err != nil) != tt.wantErr {
				t.Fatalf("HoldAtUsageLimit() = %v, error %v; want %v, error %v", isHeld, err, tt.wantHeld, tt.wantErr)
			}
			if got := engine.switchAsks(); got != tt.wantAsks {
				t.Errorf("switch asks = %d; want %d", got, tt.wantAsks)
			}
			waited, err := fx.Runner.UsageLimitWaitWithin("strand-1", start, start.Add(24*time.Hour))
			if err != nil || waited != tt.wantWaited {
				t.Errorf("UsageLimitWaitWithin(the first day) = %v, error %v; want %v", waited, err, tt.wantWaited)
			}
		})
	}
}

// TestRunner_HoldAtUsageLimit_ReSendsOnceAtTheCappedReset pins the re-send of a held run's turn.
// Its limit states a reset a year out, so the turn goes out seven days after the limit, once, with no second ask.
func TestRunner_HoldAtUsageLimit_ReSendsOnceAtTheCappedReset(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	fc := newFakeClock(time.Now())
	start := fc.Now()
	engine := newLimitWaitEngine(func() time.Time { return start.Add(365 * 24 * time.Hour) })
	reed := &echoReed{fakeReed: &fakeReed{StatusQueue: liveStrandStatus(true)}, pane: "❯ "}
	fx := newFixture(t, reed, engine, withConfig(gateConfig), withClock(fc), withStrand("strand-1"))
	if err := os.WriteFile(fx.EventsPath, []byte("START\n"+usageLimitLine+"\n"), 0o644); err != nil {
		t.Fatalf("seed the events file: %v", err)
	}
	limited := Event{Kind: EventStop, Raw: []byte(usageLimitLine)}

	// hold is one poll of the run's caller after the clock moved by advance.
	hold := func(advance time.Duration) {
		t.Helper()
		fc.Sleep(advance)
		held, err := fx.Runner.HoldAtUsageLimit("strand-1", limited)
		if !held || err != nil {
			t.Fatalf("HoldAtUsageLimit() at %v = %v, error %v; want held", fc.Now().Sub(start), held, err)
		}
	}
	hold(0)
	hold(usageLimitWaitCap - time.Second)
	if len(reed.typed) != 0 {
		t.Fatalf("typed before the capped reset = %q; want nothing", reed.typed)
	}
	hold(time.Second)
	hold(time.Hour)

	if len(reed.typed) != 1 || reed.typed[0] != usageLimitResumeLine {
		t.Errorf("typed = %q; want the re-send line once", reed.typed)
	}
	if got := engine.switchAsks(); got != 1 {
		t.Errorf("switch asks = %d; want 1", got)
	}
	waited, err := fx.Runner.UsageLimitWaitWithin("strand-1", start, fc.Now())
	if err != nil || waited != usageLimitWaitCap {
		t.Errorf("UsageLimitWaitWithin() = %v, error %v; want the seven days to the re-send", waited, err)
	}
}

// TestRunner_HoldAtUsageLimit_ASendThatFailsIsTriedAgainOnTheNextCall pins a hold whose re-send fails at the reset.
// The run stays held, its wait counts up to the window's end, and the next call sends once and ends the wait.
func TestRunner_HoldAtUsageLimit_ASendThatFailsIsTriedAgainOnTheNextCall(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	fc := newFakeClock(time.Now())
	start := fc.Now()
	engine := newLimitWaitEngine(func() time.Time { return start.Add(10 * time.Minute) })
	reed := &echoReed{fakeReed: &fakeReed{StatusQueue: liveStrandStatus(true)}, pane: "❯ ", sendFailures: 1}
	fx := newFixture(t, reed, engine, withConfig(gateConfig), withClock(fc), withStrand("strand-1"))
	if err := os.WriteFile(fx.EventsPath, []byte("START\n"+usageLimitLine+"\n"), 0o644); err != nil {
		t.Fatalf("seed the events file: %v", err)
	}
	limited := Event{Kind: EventStop, Raw: []byte(usageLimitLine)}

	hold := func(advance time.Duration) {
		t.Helper()
		fc.Sleep(advance)
		held, err := fx.Runner.HoldAtUsageLimit("strand-1", limited)
		if !held || err != nil {
			t.Fatalf("HoldAtUsageLimit() at %v = %v, error %v; want held", fc.Now().Sub(start), held, err)
		}
	}
	hold(0)
	hold(20 * time.Minute)
	if len(reed.typed) != 0 {
		t.Fatalf("typed after the refused send = %q; want nothing", reed.typed)
	}
	waited, err := fx.Runner.UsageLimitWaitWithin("strand-1", start, fc.Now())
	if err != nil || waited != 20*time.Minute {
		t.Errorf("UsageLimitWaitWithin() while the send keeps failing = %v, error %v; want the 20 minutes to the window's end", waited, err)
	}

	hold(time.Minute)
	hold(time.Hour)

	if len(reed.typed) != 1 || reed.typed[0] != usageLimitResumeLine {
		t.Errorf("typed = %q; want the re-send line once", reed.typed)
	}
	waited, err = fx.Runner.UsageLimitWaitWithin("strand-1", start, fc.Now())
	if err != nil || waited != 21*time.Minute {
		t.Errorf("UsageLimitWaitWithin() = %v, error %v; want the 21 minutes to the re-send", waited, err)
	}
}
