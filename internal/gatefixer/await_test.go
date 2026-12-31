// await_test.go covers Await's classification order and what each outcome stops, reads and removes.
// It also covers the errors Await returns before it stops anything.

package gatefixer

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// appendEventsLine appends line to rec's events file.
func appendEventsLine(t *testing.T, rec *Record, line string) {
	t.Helper()
	f, err := os.OpenFile(rec.EventsPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("open events file: %v", err)
	}
	defer f.Close()
	if _, err := f.WriteString(line + "\n"); err != nil {
		t.Fatalf("append events line: %v", err)
	}
}

// appendTurnEnd makes the fixture's engine read a turn end from rec's events file and writes a line there for it to read.
func appendTurnEnd(t *testing.T, fx *fixture, rec *Record) {
	t.Helper()
	fx.engine.Events = []shuttleengine.Event{{Kind: shuttleengine.EventStop}}
	appendEventsLine(t, rec, "{\"type\":\"stop\"}")
}

// removeRunRecord removes rec's shuttle run record, so no lookup of the fixer's run succeeds.
func removeRunRecord(t *testing.T, rec *Record) {
	t.Helper()
	if err := os.Remove(filepath.Join(rec.ShuttleRunDir, "run.json")); err != nil {
		t.Fatalf("remove run record: %v", err)
	}
}

// markRunInterrupted rewrites rec's shuttle run record to that of a run a machine stop ended:
// stopped and interrupted.
func markRunInterrupted(t *testing.T, rec *Record) {
	t.Helper()
	setRunRecordFields(t, rec, map[string]any{"outcome": "stopped", "interrupted": true})
}

// setRunRecordFields sets fields in rec's shuttle run record.
func setRunRecordFields(t *testing.T, rec *Record, fields map[string]any) {
	t.Helper()
	path := filepath.Join(rec.ShuttleRunDir, "run.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read run record: %v", err)
	}
	var run map[string]any
	if err := json.Unmarshal(data, &run); err != nil {
		t.Fatalf("decode run record: %v", err)
	}
	maps.Copy(run, fields)
	data, err = json.Marshal(run)
	if err != nil {
		t.Fatalf("encode run record: %v", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write run record: %v", err)
	}
}

func TestAwait(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const timeout = time.Hour
	pastTimeout := func(fx *fixture) { fx.clock.now = time.Unix(0, 0).Add(2 * timeout) }
	goneStrand := func(fx *fixture) { fx.reed.Strands = nil }

	recording := loadUsageLimitRecording(t)

	// limitedPastTimeout appends lines to the fixer's events file, so they are its newest signals.
	// It also moves the clock to twice the timeout after the spawn.
	// The runner stamps a recorded wait with its own clock, so the spawn moves onto that clock's time first.
	limitedPastTimeout := func(lines ...string) func(*testing.T, *fixture, *Record) {
		return func(t *testing.T, fx *fixture, rec *Record) {
			spawnedAt := fx.runnerClock.now
			rec.SpawnedAt = spawnedAt.Format(time.RFC3339)
			for _, line := range lines {
				appendEventsLine(t, rec, line)
			}
			fx.clock.now = spawnedAt.Add(2 * timeout)
		}
	}

	tests := []struct {
		name string
		// newFixture builds the row's fixture; nil builds the plain one.
		newFixture func(t *testing.T) *fixture
		arrange    func(t *testing.T, fx *fixture, rec *Record)
		wait       time.Duration
		wantStatus string
		wantReason string
		wantReply  string
	}{
		{
			name: "ReplyFileIsDoneOverEveryDeadSignal",
			arrange: func(t *testing.T, fx *fixture, rec *Record) {
				if err := os.WriteFile(fx.replyPath, []byte("fixed a"), 0o644); err != nil {
					t.Fatalf("write reply: %v", err)
				}
				appendTurnEnd(t, fx, rec)
				pastTimeout(fx)
				goneStrand(fx)
			},
			wantStatus: StatusDone,
			wantReply:  "fixed a",
		},
		{
			// The start's lock is free once Start returned, so a pending mark reads as a cut-off start.
			name: "CutOffStartOfALiveStrandIsInterrupted",
			arrange: func(t *testing.T, _ *fixture, rec *Record) {
				setRunRecordFields(t, rec, map[string]any{"startPending": true})
			},
			wantStatus: StatusDead,
			wantReason: DeadReasonInterrupted,
		},
		{
			name: "CutOffStartWithATurnEndIsInterruptedAndNotAsking",
			arrange: func(t *testing.T, fx *fixture, rec *Record) {
				setRunRecordFields(t, rec, map[string]any{"startPending": true})
				appendTurnEnd(t, fx, rec)
			},
			wantStatus: StatusDead,
			wantReason: DeadReasonInterrupted,
		},
		{
			name:       "TurnEndWithoutReplyIsAsking",
			arrange:    func(t *testing.T, fx *fixture, rec *Record) { appendTurnEnd(t, fx, rec) },
			wantStatus: StatusDead,
			wantReason: DeadReasonAsking,
		},
		{
			name:       "TurnEndNoUsageLimitEndedIsAskingUnderAHolder",
			newFixture: newLimitFixture,
			arrange: func(t *testing.T, _ *fixture, rec *Record) {
				appendEventsLine(t, rec, recording.turnEnd)
			},
			wantStatus: StatusDead,
			wantReason: DeadReasonAsking,
		},
		{
			name:       "HeldStopTurnEndIsNotAsking",
			newFixture: newLimitFixture,
			arrange: func(t *testing.T, _ *fixture, rec *Record) {
				appendEventsLine(t, rec, recording.limitedStop)
			},
			wantStatus: StatusRunning,
		},
		{
			// The Stop's transcript reads limited, so only a failed hold leaves it to read as asking.
			// With no run record the hold fails.
			name:       "FailedHoldCountsAsNotHeld",
			newFixture: newLimitFixture,
			arrange: func(t *testing.T, _ *fixture, rec *Record) {
				removeRunRecord(t, rec)
				appendEventsLine(t, rec, recording.limitedStop)
			},
			wantStatus: StatusDead,
			wantReason: DeadReasonAsking,
		},
		{
			// The run record is removed, so nothing holds the fixer.
			name:       "UnheldAPIErrorTurnEndIsNotAsking",
			newFixture: newLimitFixture,
			arrange: func(t *testing.T, _ *fixture, rec *Record) {
				removeRunRecord(t, rec)
				appendEventsLine(t, rec, recording.limited)
			},
			wantStatus: StatusRunning,
		},
		{
			name: "AskingIsDecidedBeforeTimeoutAndDied",
			arrange: func(t *testing.T, fx *fixture, rec *Record) {
				appendTurnEnd(t, fx, rec)
				pastTimeout(fx)
				goneStrand(fx)
			},
			wantStatus: StatusDead,
			wantReason: DeadReasonAsking,
		},
		{
			name: "DiedIsDecidedBeforeTimeout",
			arrange: func(_ *testing.T, fx *fixture, _ *Record) {
				pastTimeout(fx)
				goneStrand(fx)
			},
			wantStatus: StatusDead,
			wantReason: DeadReasonDied,
		},
		{
			name:       "GoneStrandIsDied",
			arrange:    func(_ *testing.T, fx *fixture, _ *Record) { goneStrand(fx) },
			wantStatus: StatusDead,
			wantReason: DeadReasonDied,
		},
		{
			name: "GoneStrandWithNoRunRecordIsDied",
			arrange: func(t *testing.T, fx *fixture, rec *Record) {
				removeRunRecord(t, rec)
				goneStrand(fx)
			},
			wantStatus: StatusDead,
			wantReason: DeadReasonDied,
		},
		{
			name: "GoneStrandOfAnInterruptedRunIsInterrupted",
			arrange: func(t *testing.T, fx *fixture, rec *Record) {
				markRunInterrupted(t, rec)
				goneStrand(fx)
			},
			wantStatus: StatusDead,
			wantReason: DeadReasonInterrupted,
		},
		{
			name: "InterruptedRunAStopOutlastingTheTimeoutEndedIsInterrupted",
			arrange: func(t *testing.T, fx *fixture, rec *Record) {
				markRunInterrupted(t, rec)
				pastTimeout(fx)
				goneStrand(fx)
			},
			wantStatus: StatusDead,
			wantReason: DeadReasonInterrupted,
		},
		{
			name:       "LiveFixerOutlastingTheTimeoutIsDeadOnIt",
			arrange:    func(*testing.T, *fixture, *Record) {},
			wait:       timeout + pollTick,
			wantStatus: StatusDead,
			wantReason: DeadReasonTimeout,
		},
		{
			name:       "UsageLimitWaitBeforeItsResetKeepsFixerRunningPastTheTimeout",
			newFixture: newLimitFixture,
			arrange:    limitedPastTimeout(recording.limited),
			wantStatus: StatusRunning,
		},
		{
			name:       "TurnStartAfterTheLimitedTurnEndHoldsNothing",
			newFixture: newLimitFixture,
			arrange:    limitedPastTimeout(recording.limited, recording.turnStart),
			wantStatus: StatusDead,
			wantReason: DeadReasonTimeout,
		},
		{
			name: "GateWaitKeepsFixerRunningPastTheTimeout",
			arrange: func(_ *testing.T, fx *fixture, _ *Record) {
				fx.starter.inner.SetGateWaits(func(_ string, from, to time.Time) []pauserecord.Interval {
					return []pauserecord.Interval{{Start: from, End: to}}
				})
				pastTimeout(fx)
			},
			wantStatus: StatusRunning,
		},
		{
			name:       "ShorterWaitReturnsRunning",
			arrange:    func(*testing.T, *fixture, *Record) {},
			wait:       2 * time.Second,
			wantStatus: StatusRunning,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			newFx := tt.newFixture
			if newFx == nil {
				newFx = newFixture
			}
			fx := newFx(t)
			rec := fx.spawn(t)
			tt.arrange(t, fx, rec)

			result, err := Await(fx.deps, rec, timeout, tt.wait)
			if err != nil {
				t.Fatalf("Await() error = %v; want nil", err)
			}
			if result.Status != tt.wantStatus || result.DeadReason != tt.wantReason || result.Reply != tt.wantReply || len(result.Warnings) != 0 {
				t.Errorf("Await() = %+v; want status %q, reason %q, reply %q and no warnings", result, tt.wantStatus, tt.wantReason, tt.wantReply)
			}
			wantEnded := fx.clock.now
			if tt.wantStatus == StatusRunning {
				wantEnded = time.Time{}
			}
			if !result.EndedAt.Equal(wantEnded) {
				t.Errorf("Await().EndedAt = %v; want %v", result.EndedAt, wantEnded)
			}
			wantStops := []string{rec.StrandGUID}
			if tt.wantStatus == StatusRunning {
				wantStops = nil
			}
			if !slices.Equal(fx.stopper.guids, wantStops) {
				t.Errorf("stopped = %v; want %v", fx.stopper.guids, wantStops)
			}
			if !slices.Equal(fx.stopper.finished, wantStops) {
				t.Errorf("stopped as ended runs = %v; want %v", fx.stopper.finished, wantStops)
			}
			_, statErr := os.Stat(rec.ShuttleRunDir)
			if removed := os.IsNotExist(statErr); removed != (tt.wantStatus == StatusDone) {
				t.Errorf("run dir removed = %v; want removed only on done", removed)
			}
		})
	}

	for _, tt := range []struct {
		name    string
		arrange func(fx *fixture) error
		// wantReply reports whether the reply is the row's.
		wantReply func(reply string) bool
		// wantWarning returns the text the one warning holds.
		wantWarning func(rec *Record) string
	}{
		{
			"FailedStopIsAWarning",
			func(fx *fixture) error {
				fx.stopper.err = os.ErrPermission
				return os.WriteFile(fx.replyPath, []byte("fixed"), 0o644)
			},
			func(reply string) bool { return reply == "fixed" },
			func(rec *Record) string { return "stop strand " + rec.StrandGUID },
		},
		{
			"UnreadableReplyIsNamedInTheReplyAndAWarning",
			func(fx *fixture) error { return os.Mkdir(fx.replyPath, 0o755) },
			func(reply string) bool { return strings.Contains(reply, "could not be read") },
			func(rec *Record) string { return "read reply " + rec.ReplyPath },
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t)
			rec := fx.spawn(t)
			if err := tt.arrange(fx); err != nil {
				t.Fatalf("write reply: %v", err)
			}

			result, err := Await(fx.deps, rec, timeout, 0)
			if err != nil || result.Status != StatusDone || !tt.wantReply(result.Reply) {
				t.Fatalf("Await() = %+v, %v; want done with the row's reply", result, err)
			}
			if want := tt.wantWarning(rec); len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], want) {
				t.Errorf("warnings = %v; want the one holding %q", result.Warnings, want)
			}
		})
	}

	// The reed status read fails on each of the row's failingReads, counted from 1;
	// every other read finds the fixer's strand live.
	// The fake clock advances a second per poll, so a wait of 5s ends on the first successful poll from the seventh on.
	pollFailureRows := []struct {
		name            string
		failingReads    []int
		wait            time.Duration
		wantErr         bool
		wantStatusReads int
	}{
		{"FailuresBelowTheLimitAreReadAgainAndKeepFixerRunning", []int{1, 2, 3, 4}, 0, false, 5},
		{"FailuresReachingTheLimitAreAnError", []int{1, 2, 3, 4, 5}, 0, true, 5},
		{"ASuccessfulPollResetsTheFailureCount", []int{1, 2, 3, 4, 6, 7, 8, 9}, 5 * time.Second, false, 10},
	}
	for _, tt := range pollFailureRows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t)
			rec := fx.spawn(t)
			strands := fx.reed.Strands
			statusReads := 0
			fx.reed.StatusFn = func() (reedengine.StatusResult, error) {
				statusReads++
				if slices.Contains(tt.failingReads, statusReads) {
					return reedengine.StatusResult{}, os.ErrDeadlineExceeded
				}
				return reedengine.StatusResult{Strands: strands}, nil
			}

			result, err := Await(fx.deps, rec, timeout, tt.wait)
			if gotErr := err != nil; gotErr != tt.wantErr {
				t.Fatalf("Await() = %+v, %v; want error %v", result, err, tt.wantErr)
			}
			if !tt.wantErr && result.Status != StatusRunning {
				t.Errorf("Await().Status = %q; want %q", result.Status, StatusRunning)
			}
			if statusReads != tt.wantStatusReads {
				t.Errorf("reed status reads = %d; want %d", statusReads, tt.wantStatusReads)
			}
			if len(fx.stopper.guids) != 0 {
				t.Errorf("stopped = %v; want nothing stopped", fx.stopper.guids)
			}
		})
	}

	errorRows := []struct {
		name    string
		mutate  func(rec *Record)
		wantErr string
	}{
		{"EngineTheDepsDoNotHoldIsAnError", func(rec *Record) { rec.Engine = "missing-engine" }, "missing-engine"},
		{"UnparsableSpawnedAtIsAnError", func(rec *Record) { rec.SpawnedAt = "yesterday" }, "yesterday"},
	}
	for _, tt := range errorRows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t)
			rec := *fx.spawn(t)
			tt.mutate(&rec)

			result, err := Await(fx.deps, &rec, timeout, 0)
			if err == nil || result != nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Await() = %+v, %v; want an error containing %q", result, err, tt.wantErr)
			}
			if len(fx.stopper.guids) != 0 {
				t.Errorf("stopped = %v; want nothing stopped", fx.stopper.guids)
			}
		})
	}
}
