// weaver_test.go pins how WeaverProducer maps Weaver's run onto the shed producer contract.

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
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// weaverDeps returns RunDeps whose anchor and run directories are fresh temporary ones.
func weaverDeps(t *testing.T) weaverengine.RunDeps {
	t.Helper()
	anchor := t.TempDir()
	return weaverengine.RunDeps{Geom: weaverengine.Geometry{AnchorRoot: anchor, RunDir: weaverengine.Dir(anchor)}}
}

// weaverRunner returns a WeaverRunner answering result and err, and counting its calls.
func weaverRunner(result weaverengine.RunResult, err error, calls *int) WeaverRunner {
	return func(weaverengine.RunDeps) (weaverengine.RunResult, error) {
		*calls++
		return result, err
	}
}

// seedConflictRecord writes a conflict record naming findings into the conflict directory dir.
func seedConflictRecord(t *testing.T, dir string, findings ...string) {
	t.Helper()
	conflict := &runplan.PlanConflictError{Batch: 1, Cause: runplan.ConflictCausePlanDefect, Findings: findings}
	if err := runplan.WriteConflictRecord(dir, conflict); err != nil {
		t.Fatalf("WriteConflictRecord() error = %v", err)
	}
}

// writeConflictFile writes content to path, failing the test on error.
func writeConflictFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// occupyPath makes path a non-empty directory.
func occupyPath(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(path, "occupant"), 0o755); err != nil {
		t.Fatalf("occupy %s: %v", path, err)
	}
}

func TestWeaverProducerClaimsThePlanConflict(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const stuckReason = "batch 01-a refused"
	tests := []struct {
		name string
		// seed shapes the conflict directory before the run.
		seed func(t *testing.T, dir string)
		// cancelled cancels the context while the run is under way.
		cancelled bool
		// wantReroute is whether the pointer asks for a reroute.
		wantReroute bool
		// wantRepeat marks the reason of a conflict that recurred.
		wantRepeat bool
		// wantRouted is the routed file's content afterwards, "" meaning it must be absent.
		wantRouted string
	}{
		{
			name:        "a new record reroutes and leaves the routed file holding its findings",
			seed:        func(t *testing.T, dir string) { seedConflictRecord(t, dir, "finding-a", "finding-b") },
			wantReroute: true,
			wantRouted:  "- finding-a\n- finding-b\n",
		},
		{
			name: "a record with the routed findings reordered is a repeat",
			seed: func(t *testing.T, dir string) {
				seedConflictRecord(t, dir, "finding-b", "finding-a")
				writeConflictFile(t, runplan.RoutedConflictPath(dir), "- finding-a\n- finding-b\n")
			},
			wantRepeat: true,
			wantRouted: "- finding-a\n- finding-b\n",
		},
		{
			name: "a record differing from the routed findings reroutes and rewrites the routed file",
			seed: func(t *testing.T, dir string) {
				seedConflictRecord(t, dir, "finding-c")
				writeConflictFile(t, runplan.RoutedConflictPath(dir), "- finding-a\n")
			},
			wantReroute: true,
			wantRouted:  "- finding-c\n",
		},
		{
			name: "a record with a heading and no finding line is a plain stuck",
			seed: func(t *testing.T, dir string) {
				writeConflictFile(t, runplan.ConflictRecordPath(dir), "# Plan conflict at the start of batch 01\ncause: plan_defect\n\n")
			},
		},
		{
			name: "a record path that is a directory is a plain stuck",
			seed: func(t *testing.T, dir string) { occupyPath(t, runplan.ConflictRecordPath(dir)) },
		},
		{
			name: "a new record whose routed path is a non-empty directory is a plain stuck",
			seed: func(t *testing.T, dir string) {
				seedConflictRecord(t, dir, "finding-a")
				occupyPath(t, runplan.RoutedConflictPath(dir))
			},
		},
		{
			name:      "a run cancelled under way claims nothing",
			seed:      func(t *testing.T, dir string) { seedConflictRecord(t, dir, "finding-a") },
			cancelled: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			deps := weaverDeps(t)
			dir := runplan.ConflictDir(deps.Geom.AnchorRoot)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatalf("mkdir conflict dir: %v", err)
			}
			tt.seed(t, dir)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			p := NewWeaverProducer("loom", func(weaverengine.RunDeps) (weaverengine.RunResult, error) {
				if tt.cancelled {
					cancel()
				}
				return weaverengine.RunResult{Outcome: "stuck", StuckReason: stuckReason}, nil
			}, deps)

			outcome, ptr, err := p.Call(ctx)

			if tt.cancelled {
				if !errors.Is(err, context.Canceled) || outcome != "" || !reflect.DeepEqual(ptr, shedengine.OutputPointer{}) {
					t.Errorf("Call() = %q, %+v, %v; want only the context error", outcome, ptr, err)
				}
			} else {
				if err != nil || outcome != shedengine.Stuck || ptr.Path != "" || ptr.Reroute != tt.wantReroute {
					t.Errorf("Call() = %q, %+v, %v; want Stuck with an empty Path and Reroute %v", outcome, ptr, err, tt.wantReroute)
				}
				if !strings.Contains(ptr.Reason, stuckReason) || strings.Contains(ptr.Reason, "recurred") != tt.wantRepeat {
					t.Errorf("Call() Reason = %q; want it to carry %q and report a recurrence: %v", ptr.Reason, stuckReason, tt.wantRepeat)
				}
				if want := tt.wantReroute || tt.wantRepeat; strings.HasSuffix(ptr.Reason, planConflictWayForward) != want {
					t.Errorf("Call() Reason = %q; want it to end in the way forward: %v", ptr.Reason, want)
				}
			}
			routedPath := runplan.RoutedConflictPath(dir)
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

func TestWeaverProducer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	at := func(minute int) time.Time { return time.Date(2026, 11, 28, 10, minute, 0, 0, time.UTC) }
	verifySpans := []shuttleengine.GateSpan{
		{Kind: shuttleengine.GateSpanGate, Start: at(0), End: at(1)},
		{Kind: shuttleengine.GateSpanRework, Start: at(1), End: at(5)},
	}
	wantSpans := []shedengine.GateSpan{
		{Gate: "verify", Kind: "gate", Start: "2026-11-28T10:00:00Z", End: "2026-11-28T10:01:00Z"},
		{Gate: "verify", Kind: "rework", Start: "2026-11-28T10:01:00Z", End: "2026-11-28T10:05:00Z"},
	}

	t.Run("DonePointsAtTheSummaryAndCarriesTheVerifySpans", func(t *testing.T) {
		t.Parallel()
		deps := weaverDeps(t)
		var step string
		p := NewWeaverProducer("loom", func(deps weaverengine.RunDeps) (weaverengine.RunResult, error) {
			step = deps.ReentryStep
			return weaverengine.RunResult{Outcome: "done", BatchesDone: 2, VerifySpans: verifySpans}, nil
		}, deps)

		ptr := shedfake.RequireOutcome(t, p, shedengine.Done)

		if step != "re-step the loom row" {
			t.Errorf("ReentryStep = %q; want it to name the row", step)
		}
		if want := summaryparser.Path(deps.Geom.RunDir); ptr.Path != want {
			t.Errorf("Call() Path = %q; want Weaver's summary %q", ptr.Path, want)
		}
		if !reflect.DeepEqual(ptr.GateSpans, wantSpans) {
			t.Errorf("Call() GateSpans = %+v; want %+v", ptr.GateSpans, wantSpans)
		}
	})

	t.Run("StuckReasonPassesThroughWithTheVerifySpansWhenNoConflictRecordWasLeft", func(t *testing.T) {
		t.Parallel()
		var calls int
		p := NewWeaverProducer("loom", weaverRunner(weaverengine.RunResult{Outcome: "stuck", StuckReason: "batch 01-a stopped", VerifySpans: verifySpans}, nil, &calls), weaverDeps(t))

		ptr := shedfake.RequireOutcome(t, p, shedengine.Stuck)

		if ptr.Reason != "batch 01-a stopped" || ptr.Reroute || !reflect.DeepEqual(ptr.GateSpans, wantSpans) {
			t.Errorf("Call() pointer = %+v; want the stuck reason as it is, no reroute and the gate spans %+v", ptr, wantSpans)
		}
	})

	t.Run("NewConflictRecordReroutesAndARepeatDoesNot", func(t *testing.T) {
		t.Parallel()
		deps := weaverDeps(t)
		conflict := &runplan.PlanConflictError{Batch: 1, Cause: runplan.ConflictCausePlanDefect, Findings: []string{"finding-a"}}
		if err := runplan.WriteConflictRecord(runplan.ConflictDir(deps.Geom.AnchorRoot), conflict); err != nil {
			t.Fatal(err)
		}
		var calls int
		p := NewWeaverProducer("loom", weaverRunner(weaverengine.RunResult{Outcome: "stuck", StuckReason: "batch 01-a refused"}, nil, &calls), deps)

		first := shedfake.RequireOutcome(t, p, shedengine.Stuck)
		if !first.Reroute || !strings.Contains(first.Reason, "batch 01-a refused") {
			t.Errorf("first Call() pointer = %+v; want a reroute naming the stuck reason", first)
		}

		second := shedfake.RequireOutcome(t, p, shedengine.Stuck)
		if second.Reroute || !strings.Contains(second.Reason, "recurred") {
			t.Errorf("second Call() pointer = %+v; want a repeat with no reroute", second)
		}
	})

	t.Run("RunErrorIsStuckWithItsText", func(t *testing.T) {
		t.Parallel()
		fault := errors.New("weaver: save state /run/state.json: disk full")
		var calls int
		p := NewWeaverProducer("loom", weaverRunner(weaverengine.RunResult{}, fault, &calls), weaverDeps(t))

		ptr := shedfake.RequireOutcome(t, p, shedengine.Stuck)

		if ptr.Reason != fault.Error() || ptr.Reroute {
			t.Errorf("Call() pointer = %+v; want the error's text as the reason and no reroute", ptr)
		}
	})

	t.Run("BuildSkewIsTheCallsError", func(t *testing.T) {
		t.Parallel()
		skew := fmt.Errorf("%w: batch 01-a stopped: %w", weaverengine.ErrBuildSkew, errors.New("stencil written by a newer build"))
		var calls int
		p := NewWeaverProducer("loom", weaverRunner(weaverengine.RunResult{}, skew, &calls), weaverDeps(t))

		outcome, _, err := p.Call(context.Background())

		if outcome != "" || !errors.Is(err, weaverengine.ErrBuildSkew) {
			t.Errorf("Call() = %q, %v; want no outcome and the skew as the error", outcome, err)
		}
	})

	t.Run("UnrecognizedOutcomeIsAnError", func(t *testing.T) {
		t.Parallel()
		var calls int
		p := NewWeaverProducer("loom", weaverRunner(weaverengine.RunResult{Outcome: "WEIRD"}, nil, &calls), weaverDeps(t))

		if _, _, err := p.Call(context.Background()); err == nil || !strings.Contains(err.Error(), "WEIRD") {
			t.Errorf("Call() error = %v; want one quoting the unrecognized value", err)
		}
	})

	t.Run("CancelledContextReturnsTheContextError", func(t *testing.T) {
		t.Parallel()
		var calls int
		p := NewWeaverProducer("loom", weaverRunner(weaverengine.RunResult{Outcome: "stuck", StuckReason: "x"}, nil, &calls), weaverDeps(t))
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		if _, _, err := p.Call(ctx); !errors.Is(err, context.Canceled) || calls != 0 {
			t.Errorf("Call() error = %v after %d run(s); want the context error before any run", err, calls)
		}
	})
}
