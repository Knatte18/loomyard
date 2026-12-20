package shedadapters

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// fakeWebsterRunner returns a configured websterengine.RunResult and error.
// It records the RunDeps and RunOptions it was handed.
// The optional duringRun hook runs mid-run, so a test can cancel the context or otherwise act during the run.
type fakeWebsterRunner struct {
	result websterengine.RunResult
	err    error

	calls      int
	gotDeps    websterengine.RunDeps
	gotOptions websterengine.RunOptions
	duringRun  func()
}

func (f *fakeWebsterRunner) run(deps websterengine.RunDeps, opts websterengine.RunOptions) (websterengine.RunResult, error) {
	f.calls++
	f.gotDeps = deps
	f.gotOptions = opts
	if f.duringRun != nil {
		f.duringRun()
	}
	return f.result, f.err
}

// TestWebsterProducer_OutcomeDone covers a completed run, which survives a cancellation that arrives during the run.
// The run is never asked for a fresh start: RunOptions.Fresh is false as a safety property, not a default.
func TestWebsterProducer_OutcomeDone(t *testing.T) {
	tiergate.Require(t, 0)
	started := time.Date(2026, 8, 16, 15, 0, 0, 0, time.UTC)
	gate := &shuttleengine.GateOutcome{Passed: true, Attempts: 1, Entries: []shuttleengine.GateEntryOutcome{
		{Name: "verify", Attempts: 1, Spans: []shuttleengine.GateSpan{{Kind: shuttleengine.GateSpanGate, Start: started, End: started.Add(90 * time.Second)}}},
	}}
	dir := t.TempDir()
	deps := websterengine.RunDeps{Geom: websterengine.Geometry{AnchorRoot: t.TempDir(), WebsterDir: dir}}
	if err := runplan.WriteHaltReason(deps.Geom.ConflictDir(), "an earlier halt"); err != nil {
		t.Fatalf("seed halt reason: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fake := &fakeWebsterRunner{result: websterengine.RunResult{Outcome: "done", Gate: gate}, duringRun: cancel}
	p := NewWebsterProducer("loom", fake.run, deps)

	outcome, ptr, err := p.Call(ctx)

	if err != nil || outcome != shedengine.Done || ptr.Path != summaryparser.Path(dir) {
		t.Fatalf("Call() = %q, %+v, %v; want Done at the summary", outcome, ptr, err)
	}
	wantSpans := []shedengine.GateSpan{{Gate: "verify", Kind: shedengine.GateSpanKindGate, Start: "2026-08-16T15:00:00Z", End: "2026-08-16T15:01:30Z"}}
	if ptr.GateAttempts == nil || *ptr.GateAttempts != 1 || !reflect.DeepEqual(ptr.GateSpans, wantSpans) {
		t.Errorf("Call() pointer gate attempts %v and spans %+v; want 1 and %+v", ptr.GateAttempts, ptr.GateSpans, wantSpans)
	}
	if fake.gotOptions.Fresh || !fake.gotOptions.AutoRebaseline {
		t.Errorf("run options = %+v; want Fresh false and AutoRebaseline true", fake.gotOptions)
	}
	if got, err := runplan.ReadHaltReason(deps.Geom.ConflictDir()); err != nil || got != "" {
		t.Errorf("halt reason file = %q, %v; want it removed", got, err)
	}
}

// websterDepsWithScratch returns RunDeps whose scratch directory and anchor root are fresh temporary ones.
// A stuck outcome's conflict claim then never resolves against the test's working directory.
func websterDepsWithScratch(t *testing.T) websterengine.RunDeps {
	t.Helper()
	return websterengine.RunDeps{Geom: websterengine.Geometry{AnchorRoot: t.TempDir(), WebsterDir: t.TempDir(), ScratchDir: t.TempDir()}}
}

// seedWebsterConflictRecord writes a conflict record naming findings into deps' conflict directory.
func seedWebsterConflictRecord(t *testing.T, deps websterengine.RunDeps, findings ...string) {
	t.Helper()
	conflict := &websterengine.PlanConflictError{Batch: 1, Cause: websterengine.ConflictCausePlanDefect, Findings: findings}
	if err := websterengine.WriteConflictRecord(deps.Geom.ConflictDir(), conflict); err != nil {
		t.Fatalf("WriteConflictRecord() error = %v", err)
	}
}

// writeWebsterFile writes content to filePath, failing the test on error.
func writeWebsterFile(t *testing.T, filePath, content string) {
	t.Helper()
	if err := os.WriteFile(filePath, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", filePath, err)
	}
}

// TestWebsterProducer_OutcomeStuck proves a stuck outcome maps by the conflict record it follows:
// no record gives a plain Stuck with the stuck reason; a new conflict gives a Reroute;
// a repeated one, a record naming no finding, and an unreadable or unwritable file give a plain Stuck.
// Every mapping carries the run's gate count and spans.
func TestWebsterProducer_OutcomeStuck(t *testing.T) {
	tiergate.Require(t, 0)
	const stuckReason = "cards ran out"
	started := time.Date(2026, 8, 16, 15, 0, 0, 0, time.UTC)
	gate := &shuttleengine.GateOutcome{Passed: false, Attempts: 2, Entries: []shuttleengine.GateEntryOutcome{
		{Name: "verify", Attempts: 2, Spans: []shuttleengine.GateSpan{{Kind: shuttleengine.GateSpanRework, Start: started, End: started.Add(time.Minute)}}},
	}}
	wantSpans := []shedengine.GateSpan{{Gate: "verify", Kind: shedengine.GateSpanKindRework, Start: "2026-08-16T15:00:00Z", End: "2026-08-16T15:01:00Z"}}
	tests := []struct {
		name string
		// seed shapes the scratch directory before the run.
		seed func(t *testing.T, scratch string, deps websterengine.RunDeps)
		// wantReroute is whether the pointer asks for a reroute.
		wantReroute bool
		// wantRepeat marks the reason of a conflict that recurred.
		wantRepeat bool
		// wantRouted is the routed file's content afterwards, "" meaning it must be absent.
		wantRouted string
	}{
		{name: "no record is a plain stuck"},
		{
			name: "a new record reroutes and leaves the routed file holding its findings",
			seed: func(t *testing.T, _ string, deps websterengine.RunDeps) {
				seedWebsterConflictRecord(t, deps, "finding-a", "finding-b")
			},
			wantReroute: true,
			wantRouted:  "- finding-a\n- finding-b\n",
		},
		{
			name: "a record with the routed findings reordered is a repeat",
			seed: func(t *testing.T, scratch string, deps websterengine.RunDeps) {
				seedWebsterConflictRecord(t, deps, "finding-b", "finding-a")
				writeWebsterFile(t, websterengine.RoutedConflictPath(scratch), "- finding-a\n- finding-b\n")
			},
			wantRepeat: true,
			wantRouted: "- finding-a\n- finding-b\n",
		},
		{
			name: "a record differing from the routed findings reroutes and rewrites the routed file",
			seed: func(t *testing.T, scratch string, deps websterengine.RunDeps) {
				seedWebsterConflictRecord(t, deps, "finding-c")
				writeWebsterFile(t, websterengine.RoutedConflictPath(scratch), "- finding-a\n")
			},
			wantReroute: true,
			wantRouted:  "- finding-c\n",
		},
		{
			name: "a record with a heading and no finding line is a plain stuck",
			seed: func(t *testing.T, scratch string, _ websterengine.RunDeps) {
				writeWebsterFile(t, websterengine.ConflictRecordPath(scratch), "# Plan conflict at begin-batch 01\ncause: plan_defect\n\n")
			},
		},
		{
			name: "a record path that is a directory is a plain stuck",
			seed: func(t *testing.T, scratch string, _ websterengine.RunDeps) {
				if err := os.MkdirAll(filepath.Join(websterengine.ConflictRecordPath(scratch), "occupant"), 0o755); err != nil {
					t.Fatalf("occupy the record path: %v", err)
				}
			},
		},
		{
			name: "a new record whose routed path is a non-empty directory is a plain stuck",
			seed: func(t *testing.T, scratch string, deps websterengine.RunDeps) {
				seedWebsterConflictRecord(t, deps, "finding-a")
				if err := os.MkdirAll(filepath.Join(websterengine.RoutedConflictPath(scratch), "occupant"), 0o755); err != nil {
					t.Fatalf("occupy the routed path: %v", err)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := websterDepsWithScratch(t)
			scratch := deps.Geom.ConflictDir()
			if err := os.MkdirAll(scratch, 0o755); err != nil {
				t.Fatalf("mkdir conflict dir: %v", err)
			}
			if tt.seed != nil {
				tt.seed(t, scratch, deps)
			}
			fake := &fakeWebsterRunner{result: websterengine.RunResult{Outcome: "stuck", StuckReason: stuckReason, BatchesDone: 3, Gate: gate}}
			p := NewWebsterProducer("loom", fake.run, deps)

			ptr := shedfake.RequireOutcome(t, p, shedengine.Stuck)

			if ptr.Path != "" || ptr.Reroute != tt.wantReroute {
				t.Errorf("Call() pointer = %+v; want empty Path and Reroute %v", ptr, tt.wantReroute)
			}
			if ptr.GateAttempts == nil || *ptr.GateAttempts != 2 || !reflect.DeepEqual(ptr.GateSpans, wantSpans) {
				t.Errorf("Call() pointer gate attempts %v and spans %+v; want 2 and %+v", ptr.GateAttempts, ptr.GateSpans, wantSpans)
			}
			if !strings.Contains(ptr.Reason, stuckReason) || strings.Contains(ptr.Reason, "recurred") != tt.wantRepeat {
				t.Errorf("Call() Reason = %q; want it to carry %q and report a recurrence: %v", ptr.Reason, stuckReason, tt.wantRepeat)
			}
			if got, err := runplan.ReadHaltReason(scratch); err != nil || got != strings.TrimSpace(ptr.Reason) {
				t.Errorf("halt reason file = %q, %v; want the pointer's reason %q", got, err, ptr.Reason)
			}
			routedPath := websterengine.RoutedConflictPath(scratch)
			if tt.wantRouted != "" {
				if got, err := os.ReadFile(routedPath); err != nil || string(got) != tt.wantRouted {
					t.Errorf("routed file = %q, %v; want %q", got, err, tt.wantRouted)
				}
			} else if info, err := os.Stat(routedPath); err == nil && !info.IsDir() {
				t.Errorf("routed file %s exists; want it absent", routedPath)
			}
		})
	}
}

// TestWebsterProducer_OtherEngineErrors proves an operator-only sentinel blocks the row resumable.
// The error's own text is the reason and the halt is recorded.
// Any other error fails the call.
// The run is handed the row's re-entry step, or keeps one a caller set.
func TestWebsterProducer_OtherEngineErrors(t *testing.T) {
	tiergate.Require(t, 0)
	autoRebaselineErr := fmt.Errorf("%w: %w; way forward: transient, re-step the loom row", websterengine.ErrAutoRebaseline, errors.New("save the restamped state"))
	pendingAuditErr := fmt.Errorf("%w: 1 correctness finding(s); way forward: 1) lym webster accept-audit; 2) re-step the loom row", websterengine.ErrPendingAuditFindings)
	tests := []struct {
		name string
		err  error
		// wantStuck marks a sentinel that blocks the row resumable.
		wantStuck   bool
		reentryStep string
	}{
		{name: "PlainUnmatchedError", err: errors.New("webster: plan validation refused this run")},
		{name: "AutoRebaselineWrap", err: autoRebaselineErr, wantStuck: true},
		{name: "BatchDeadEnd", err: fmt.Errorf("%w: batch 01-a is dead", websterengine.ErrBatchDeadEnd), wantStuck: true},
		{name: "PendingAuditFindings", err: pendingAuditErr, wantStuck: true},
		{name: "CallersReentryStepIsKept", err: pendingAuditErr, wantStuck: true, reentryStep: "lym webster run"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := websterDepsWithScratch(t)
			deps.ReentryStep = tt.reentryStep
			seedWebsterConflictRecord(t, deps, "finding-a")
			fake := &fakeWebsterRunner{err: tt.err}
			p := NewWebsterProducer("loom", fake.run, deps)

			outcome, ptr, err := p.Call(context.Background())

			if _, statErr := os.Stat(websterengine.RoutedConflictPath(deps.Geom.ConflictDir())); !os.IsNotExist(statErr) {
				t.Errorf("stat routed file = %v; want it absent, since an error never consults the record", statErr)
			}
			wantStep := tt.reentryStep
			if wantStep == "" {
				wantStep = "re-step the loom row"
			}
			if got := fake.gotDeps.ReentryStep; got != wantStep {
				t.Errorf("ReentryStep = %q; want %q", got, wantStep)
			}
			if !tt.wantStuck {
				if err == nil || outcome == shedengine.Stuck {
					t.Errorf("Call() = %q, %v; want the error and no Stuck", outcome, err)
				}
				return
			}
			if err != nil || outcome != shedengine.Stuck || ptr.Path != "" || ptr.Reason != tt.err.Error() || ptr.Reroute {
				t.Errorf("Call() = %q, %+v, %v; want %q with the error text %q as the reason", outcome, ptr, err, shedengine.Stuck, tt.err.Error())
			}
			if got, err := runplan.ReadHaltReason(deps.Geom.ConflictDir()); err != nil || got != ptr.Reason {
				t.Errorf("halt reason file = %q, %v; want the refusal's text %q", got, err, ptr.Reason)
			}
		})
	}
}

// TestWebsterProducer_CancelledDuringRun_StuckPausedAndErrorBecomeContextError covers a cancelled run.
// A cancellation wins over a verdict that is not a success.
// It also proves that a context cancelled before the call starts no run.
func TestWebsterProducer_CancelledDuringRun_StuckPausedAndErrorBecomeContextError(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name         string
		result       websterengine.RunResult
		err          error
		cancelBefore bool
	}{
		{name: "Stuck", result: websterengine.RunResult{Outcome: "stuck", StuckReason: "x"}},
		{name: "EngineError", err: &websterengine.MasterDiedError{SessionID: "s", RunDir: "d"}},
		{name: "AlreadyCancelled", cancelBefore: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := websterDepsWithScratch(t)
			seedWebsterConflictRecord(t, deps, "finding-a")
			ctx, cancel := context.WithCancel(context.Background())
			wantCalls := 1
			if tt.cancelBefore {
				cancel()
				wantCalls = 0
			}
			fake := &fakeWebsterRunner{result: tt.result, err: tt.err, duringRun: cancel}
			p := NewWebsterProducer("loom", fake.run, deps)

			outcome, ptr, err := p.Call(ctx)

			if _, statErr := os.Stat(websterengine.RoutedConflictPath(deps.Geom.ConflictDir())); !os.IsNotExist(statErr) {
				t.Errorf("stat routed file = %v; want it absent, since the cancellation check precedes the claim", statErr)
			}
			if !errors.Is(err, context.Canceled) || outcome != "" || !reflect.DeepEqual(ptr, shedengine.OutputPointer{}) {
				t.Errorf("Call() = %q, %+v, %v; want only the context error", outcome, ptr, err)
			}
			if fake.calls != wantCalls {
				t.Errorf("runner calls = %d; want %d", fake.calls, wantCalls)
			}
		})
	}
}
