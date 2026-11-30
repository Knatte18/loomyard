// recapture_test.go — tier 0 tests for Recapture over the Drift-Baseline fixture, at a running Dependency-Await row.

package driftengine

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRecapture covers when the re-capture takes no capture, waits on a held lock, starts one and halts.
// It also checks that lym drift defer is admitted at each capture halt it leaves.
func TestRecapture(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const tip = "tip"
	full := ScopeRecord{Scope: ScopeFull}
	tests := []struct {
		name  string
		setup func(f *recaptureFixture)
		// wantReason lists text the reason holds; nil wants no reason.
		wantReason []string
		// wantErr lists text the error holds; nil wants no error.
		wantErr    []string
		wantStarts int
		wantRuns   int
		// wantCommits is the number of commits of the drift directory.
		wantCommits int
	}{
		{
			name: "an in-process capture that fails is a capture halt naming its reason",
			setup: func(f *recaptureFixture) {
				f.seedScopeRecord(full)
				f.startErr = ErrBreakawayRefused
				f.runRecord = CaptureRecord{State: CaptureFailed, Head: tip, Reason: "exit 3"}
			},
			wantReason: []string{"drift capture halt: ", "exit 3", "lym drift capture followed by lym loom resume"},
			wantStarts: 1, wantRuns: 1, wantCommits: 1,
		},
		{
			name: "a child passed on another head is a capture halt naming that head",
			setup: func(f *recaptureFixture) {
				f.seedScopeRecord(full)
				f.childRecord = &CaptureRecord{State: CapturePassed, Head: "elsewhere"}
			},
			wantReason: []string{"drift capture halt: ", "at elsewhere"},
			wantStarts: 1, wantCommits: 1,
		},
		{
			name: "an undeclared capture command names lym loom resume",
			setup: func(f *recaptureFixture) {
				f.seedScopeRecord(full)
				f.declared = false
			},
			wantReason:  []string{"capture", "then lym loom resume"},
			wantCommits: 1,
		},
		{
			name: "a capture that cannot run is the error, with the drift records committed",
			setup: func(f *recaptureFixture) {
				f.seedScopeRecord(full)
				f.startErr = ErrBreakawayRefused
				f.deps.RunCapture = func(context.Context) (CaptureRecord, error) {
					f.runs++
					return CaptureRecord{}, errors.New("no free slot")
				}
			},
			wantErr:    []string{"no free slot"},
			wantStarts: 1, wantRuns: 1, wantCommits: 1,
		},
		{
			name: "a failed commit of the drift records is joined with the capture's error",
			setup: func(f *recaptureFixture) {
				f.seedScopeRecord(full)
				f.startErr = ErrBreakawayRefused
				f.deps.RunCapture = func(context.Context) (CaptureRecord, error) {
					f.runs++
					return CaptureRecord{}, errors.New("no free slot")
				}
				f.deps.Commit = func(rel []string) error {
					f.commits = append(f.commits, rel)
					return errors.New("records locked")
				}
			},
			wantErr:    []string{"no free slot", "commit the drift records: records locked"},
			wantStarts: 1, wantRuns: 1, wantCommits: 1,
		},
		{name: "drift switched off takes none", setup: func(f *recaptureFixture) { f.disabled = true; f.seedScopeRecord(full) }},
		{name: "no recorded scope takes none"},
		{name: "a scope of off takes none", setup: func(f *recaptureFixture) { f.seedScopeRecord(ScopeRecord{Scope: ScopeOff}) }},
		{
			name: "a deferred scope takes none",
			setup: func(f *recaptureFixture) {
				f.seedScopeRecord(ScopeRecord{Scope: ScopeFull, AwaitedAt: "2026-01-01T00:00:00Z", Deferred: true})
			},
		},
		{
			name: "a passed capture on the merged tip takes none",
			setup: func(f *recaptureFixture) {
				f.seedScopeRecord(full)
				f.writeCapture(CaptureRecord{State: CapturePassed, Head: tip})
			},
			wantCommits: 1,
		},
		{
			name: "a capture holding the lock is waited on, and its pass on the merged tip starts no other",
			setup: func(f *recaptureFixture) {
				f.seedScopeRecord(full)
				release := f.holdCaptureLock()
				f.onSleep = func(int) {
					f.writeCapture(CaptureRecord{State: CapturePassed, Head: tip})
					release()
				}
			},
			wantCommits: 1,
		},
		{
			name: "a capture passed on the old branch point starts one on the merged tip, whose child passes",
			setup: func(f *recaptureFixture) {
				f.seedScopeRecord(full)
				f.writeCapture(CaptureRecord{State: CapturePassed, Head: "old"})
				f.childRecord = &CaptureRecord{State: CapturePassed, Head: tip}
			},
			wantStarts: 1, wantCommits: 1,
		},
		{
			name: "a child whose capture fails is a capture halt naming capture and defer",
			setup: func(f *recaptureFixture) {
				f.seedScopeRecord(full)
				f.childRecord = &CaptureRecord{State: CaptureFailed, Head: tip, Reason: "exit 2", Log: "capture.log"}
			},
			wantReason: []string{"exit 2", "capture.log", "lym drift capture followed by lym loom resume", "lym drift defer followed by lym loom resume"},
			wantStarts: 1, wantCommits: 1,
		},
		{
			name:        "a child that leaves no record is a capture halt naming resume and defer",
			setup:       func(f *recaptureFixture) { f.seedScopeRecord(full) },
			wantReason:  []string{"left no capture record", "lym loom resume to capture again", "lym drift defer followed by lym loom resume"},
			wantStarts:  1,
			wantCommits: 1,
		},
		{
			name: "a breakaway refusal runs the capture in this process",
			setup: func(f *recaptureFixture) {
				f.seedScopeRecord(full)
				f.startErr = ErrBreakawayRefused
				f.runRecord = CaptureRecord{State: CapturePassed, Head: tip}
			},
			wantStarts: 1, wantRuns: 1, wantCommits: 1,
		},
		{
			name: "a HEAD off the merged tip is a refused capture naming defer",
			setup: func(f *recaptureFixture) {
				f.seedScopeRecord(full)
				f.head = "other"
			},
			wantReason:  []string{"drift capture refused", "HEAD other", "lym drift defer, then lym loom resume"},
			wantCommits: 1,
		},
		{
			name: "a drift config that fails to load names lym loom resume",
			setup: func(f *recaptureFixture) {
				f.seedScopeRecord(full)
				f.configErr = errors.New(`drift config key "capture.timeout_min": missing`)
			},
			wantReason: []string{"capture.timeout_min", "lym loom resume"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newRecaptureFixture(t, tip)
			if tt.setup != nil {
				tt.setup(f)
			}

			reason, err := Recapture(context.Background(), captureRowDependencyAwait, f.deps, tip)

			if tt.wantErr == nil && err != nil {
				t.Fatalf("Recapture() error = %v", err)
			}
			for _, want := range tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("Recapture() error = %v; want it to name %q", err, want)
				}
			}
			if tt.wantReason == nil && reason != "" {
				t.Errorf("Recapture() reason = %q; want none", reason)
			}
			for _, want := range tt.wantReason {
				if !strings.Contains(reason, want) {
					t.Errorf("Recapture() reason = %q; want it to name %q", reason, want)
				}
			}
			if f.starts != tt.wantStarts || f.runs != tt.wantRuns || len(f.commits) != tt.wantCommits {
				t.Errorf("starts/runs/commits = %d/%d/%d; want %d/%d/%d", f.starts, f.runs, len(f.commits), tt.wantStarts, tt.wantRuns, tt.wantCommits)
			}
			if strings.HasPrefix(reason, CaptureHaltPrefix) {
				if !strings.HasPrefix(reason, CaptureHaltPrefix+DeferHaltPrefix) {
					t.Errorf("Recapture() reason = %q; want a capture halt to carry the defer prefix", reason)
				}
				if err := Defer(f.deps, statusAt(captureRowDependencyAwait, shedengine.StateBlocked, reason)); err != nil {
					t.Errorf("Defer() at the halt = %v; want it admitted", err)
				}
			}
		})
	}
}

// recaptureFixture is the Drift-Baseline fixture with the run at Dependency-Await and HEAD on the merged tip.
// Its detached start writes childRecord as the capture record when set.
type recaptureFixture struct {
	*baselineFixture
	childRecord *CaptureRecord
}

// newRecaptureFixture returns a fixture whose HEAD and branch point are tip and whose run is running at Dependency-Await.
func newRecaptureFixture(t *testing.T, tip string) *recaptureFixture {
	t.Helper()
	f := &recaptureFixture{baselineFixture: newBaselineFixture(t)}
	f.head, f.branchPoint = tip, tip
	f.deps.Status = func() (shedengine.Status, error) {
		return shedengine.Status{CurrentProducer: captureRowDependencyAwait, State: shedengine.StateRunning}, nil
	}
	f.deps.StartCapture = func() error {
		f.starts++
		if f.startErr != nil {
			return f.startErr
		}
		if f.childRecord != nil {
			f.writeCapture(*f.childRecord)
		}
		return nil
	}
	return f
}
