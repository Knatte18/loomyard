// await_test.go tests the Drift-Await producer at tier 0, over the fake dependencies of the baseline fixture.

package driftengine

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDriftAwait(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const awaited = "2026-01-01T00:00:00Z"
	passedAtHead := CaptureRecord{State: CapturePassed, Head: "aaa"}
	capturePath := "lym drift capture followed by lym loom resume"
	deferPath := "lym drift defer followed by lym loom resume"
	// interruptAwait ends a pass between its write of the records and their commit, and sets the clock a day on.
	interruptAwait := func(f *baselineFixture) {
		f.t.Helper()
		err := WriteRecords(f.deps, func(scope *ScopeRecord, _ *JudgedRecord) error {
			scope.Scope = ScopeFull
			return nil
		})
		if err != nil {
			f.t.Fatalf("WriteRecords() = %v; want nil", err)
		}
		f.writeCapture(passedAtHead)
		f.seedBaseline()
		interruptedAt := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		f.deps.Now = func() time.Time { return interruptedAt }
		if _, _, err := NewDriftAwait("Drift-Await", killedBeforeCommit(f.deps)).Call(context.Background()); err == nil {
			f.t.Fatal("the interrupted Call() error = nil; want the stop before the commit")
		}
		f.deps.Now = func() time.Time { return interruptedAt.AddDate(0, 0, 1) }
	}

	tests := []struct {
		name          string
		setup         func(f *baselineFixture)
		want          shedengine.Outcome
		wantReason    []string
		wantNoWays    []string
		wantForParent bool
		wantAwaited   bool
		wantNoCommit  bool
		check         func(t *testing.T, f *baselineFixture)
	}{
		{name: "no scope record is Done", want: shedengine.Done},
		{
			name: "drift switched off is Done with no commit, whatever the capture",
			setup: func(f *baselineFixture) {
				f.seedScopeRecord(ScopeRecord{Scope: ScopeFull})
				f.writeCapture(CaptureRecord{State: CaptureFailed, Reason: "exit 1"})
				f.disabled = true
			},
			want:         shedengine.Done,
			wantReason:   []string{"drift.enabled = false"},
			wantNoCommit: true,
		},
		{
			name:  "scope off is Done",
			setup: func(f *baselineFixture) { f.seedScopeRecord(ScopeRecord{Scope: ScopeOff}) },
			want:  shedengine.Done,
		},
		{
			name: "awaited_at set is Done with HEAD moved",
			setup: func(f *baselineFixture) {
				f.head = "ccc"
				f.seedScopeRecord(ScopeRecord{Scope: ScopeFull, AwaitedAt: awaited})
			},
			want: shedengine.Done,
		},
		{
			name: "a missing record under full is Stuck naming capture and defer",
			setup: func(f *baselineFixture) {
				f.seedScopeRecord(ScopeRecord{Scope: ScopeFull})
			},
			want:       shedengine.Stuck,
			wantReason: []string{"no baseline capture", capturePath, deferPath},
		},
		{
			name: "a failed record is Stuck naming the log",
			setup: func(f *baselineFixture) {
				f.seedScopeRecord(ScopeRecord{Scope: ScopeFull})
				f.writeCapture(CaptureRecord{State: CaptureFailed, Reason: "exit 1", Log: "capture.log"})
			},
			want:       shedengine.Stuck,
			wantReason: []string{"ended failed (exit 1)", "log capture.log", capturePath},
		},
		{
			name: "a record that wrote no file names the plain capture way",
			setup: func(f *baselineFixture) {
				f.seedScopeRecord(ScopeRecord{Scope: ScopeFull})
				f.writeCapture(CaptureRecord{State: CaptureFailed, WroteNoFile: true, Reason: "exit 0 but wrote no file to baseline", Log: "capture.log"})
			},
			want:       shedengine.Stuck,
			wantReason: []string{"wrote no file", capturePath, deferPath},
			wantNoWays: []string{"--scope"},
		},
		{
			name: "a timed-out record is Stuck naming the log",
			setup: func(f *baselineFixture) {
				f.seedScopeRecord(ScopeRecord{Scope: ScopeFull})
				f.writeCapture(CaptureRecord{State: CaptureFailed, Reason: "timed out after 30m", Log: "capture.log"})
			},
			want:       shedengine.Stuck,
			wantReason: []string{"timed out after 30m", "log capture.log"},
		},
		{
			name: "a running record with a free lock is Stuck naming the log",
			setup: func(f *baselineFixture) {
				f.seedScopeRecord(ScopeRecord{Scope: ScopeFull})
				f.writeCapture(CaptureRecord{State: CaptureRunning, Pid: 1, Log: "capture.log"})
			},
			want:       shedengine.Stuck,
			wantReason: []string{"reads running", "log capture.log"},
		},
		{
			name: "a held lock is waited on and the passed record is Done with awaited_at written",
			setup: func(f *baselineFixture) {
				f.seedScopeRecord(ScopeRecord{Scope: ScopeFull})
				release := f.holdCaptureLock()
				f.onSleep = func(int) {
					f.writeCapture(passedAtHead)
					release()
				}
			},
			want:        shedengine.Done,
			wantAwaited: true,
			check: func(t *testing.T, f *baselineFixture) {
				if len(f.sleeps) != 1 {
					t.Errorf("sleeps = %v; want one, through the fake Sleep that released the lock", f.sleeps)
				}
			},
		},
		{
			name: "a queued capture is waited on over the failed record before it, and its pass is Done",
			setup: func(f *baselineFixture) {
				f.seedScopeRecord(ScopeRecord{Scope: ScopeFull})
				f.writeCapture(CaptureRecord{State: CaptureFailed, Reason: "exit 1"})
				leaveQueue := f.queueCapture()
				f.onSleep = func(int) {
					f.writeCapture(passedAtHead)
					leaveQueue()
				}
			},
			want:        shedengine.Done,
			wantAwaited: true,
		},
		{
			name: "a record flipped from running to passed as the lock is released is read as passed",
			setup: func(f *baselineFixture) {
				f.seedScopeRecord(ScopeRecord{Scope: ScopeFull})
				f.writeCapture(CaptureRecord{State: CaptureRunning, Pid: 1})
				release := f.holdCaptureLock()
				f.onSleep = func(int) {
					f.writeCapture(passedAtHead)
					release()
				}
			},
			want:        shedengine.Done,
			wantAwaited: true,
		},
		{
			name: "a passed record at HEAD is Done with awaited_at written",
			setup: func(f *baselineFixture) {
				f.seedScopeRecord(ScopeRecord{Scope: ScopeFull})
				f.writeCapture(passedAtHead)
			},
			want:        shedengine.Done,
			wantAwaited: true,
		},
		{
			name: "the counted capture's commit carries the baseline directory's digest",
			setup: func(f *baselineFixture) {
				f.seedScopeRecord(ScopeRecord{Scope: ScopeFull})
				f.writeCapture(passedAtHead)
			},
			want:        shedengine.Done,
			wantAwaited: true,
			check: func(t *testing.T, f *baselineFixture) {
				digest, err := BaselineDigest(f.paths.BaselineDir)
				if err != nil {
					t.Fatalf("BaselineDigest() = _, %v; want nil", err)
				}
				commit, found, err := f.store.trailerCommit(BaselineTrailerKey, false)
				if err != nil || !found || commit.Value != digest {
					t.Errorf("%s commit = %+v, %v, %v; want one carrying the digest %q", BaselineTrailerKey, commit, found, err, digest)
				}
				requireRecordsCommits(t, f.store, 0, 1)
			},
		},
		{
			name: "a passed record with HEAD moved before the first await is Stuck naming only defer",
			setup: func(f *baselineFixture) {
				f.head = "bbb"
				f.seedScopeRecord(ScopeRecord{Scope: ScopeFull})
				f.writeCapture(passedAtHead)
			},
			want:       shedengine.Stuck,
			wantReason: []string{"moved off", deferPath},
			wantNoWays: []string{"lym drift capture"},
		},
		{
			name:        "a pass after an interrupted records write is Done with awaited_at written again",
			setup:       interruptAwait,
			want:        shedengine.Done,
			wantAwaited: true,
			check: func(t *testing.T, f *baselineFixture) {
				records, err := ReadRecords(f.deps)
				if err != nil || records.Mismatch || records.Scope.AwaitedAt != "2026-01-02T00:00:00Z" {
					t.Errorf("ReadRecords() = %+v, %v; want the later pass's awaited_at committed", records, err)
				}
			},
		},
		{
			name: "Defer is admitted over an interrupted records write",
			setup: func(f *baselineFixture) {
				interruptAwait(f)
				if err := Defer(f.deps, statusAt("Drift-Await", shedengine.StateBlocked, "")); err != nil {
					f.t.Fatalf("Defer() = %v; want nil", err)
				}
			},
			want: shedengine.Done,
		},
		{
			name: "hand-edited records are Stuck for the parent until amend --restore",
			setup: func(f *baselineFixture) {
				err := WriteRecords(f.deps, func(scope *ScopeRecord, _ *JudgedRecord) error {
					scope.Scope = ScopeFull
					return nil
				})
				if err != nil {
					f.t.Fatalf("WriteRecords() = %v; want nil", err)
				}
				f.writeCapture(passedAtHead)
				f.seedBaseline()
				filekit.Write(f.t, f.paths.Scope, `{"scope":"full"}`)
			},
			want:          shedengine.Stuck,
			wantReason:    []string{"lym drift amend <slug> --restore", "lym loom resume"},
			wantForParent: true,
			check: func(t *testing.T, f *baselineFixture) {
				blocked := statusAt("Drift-Await", shedengine.StateBlocked, "")
				if err := Amend(f.deps, blocked, AmendRequest{By: AmendedByParent, Restore: true}); err != nil {
					t.Fatalf("Amend() = %v; want nil", err)
				}
				if outcome, pointer, err := NewDriftAwait("Drift-Await", f.deps).Call(context.Background()); err != nil || outcome != shedengine.Done {
					t.Errorf("Call() after the restore = %q (%s), %v; want Done", outcome, pointer.Reason, err)
				}
			},
		},
		{
			name: "after Defer the row is Done on every later entry",
			setup: func(f *baselineFixture) {
				f.head = "bbb"
				f.seedScopeRecord(ScopeRecord{Scope: ScopeFull})
				blocked := statusAt("Drift-Await", shedengine.StateBlocked, "")
				if err := Defer(f.deps, blocked); err != nil {
					f.t.Fatal(err)
				}
			},
			want: shedengine.Done,
			check: func(t *testing.T, f *baselineFixture) {
				for range 2 {
					if outcome, _, err := NewDriftAwait("Drift-Await", f.deps).Call(context.Background()); err != nil || outcome != shedengine.Done {
						t.Errorf("a later Call() = %q, %v; want Done after the deferral", outcome, err)
					}
				}
				if len(f.commits) != 3 {
					t.Errorf("commits = %d; want one per Call", len(f.commits))
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newBaselineFixture(t)
			if tt.setup != nil {
				tt.setup(f)
			}
			if tt.wantAwaited {
				f.seedBaseline()
			}

			before, _, _ := ReadScope(f.paths)
			outcome, pointer, err := NewDriftAwait("Drift-Await", f.deps).Call(context.Background())
			if err != nil {
				t.Fatalf("Call() error = %v; want nil", err)
			}
			if outcome != tt.want {
				t.Errorf("Call() outcome = %q (%s); want %q", outcome, pointer.Reason, tt.want)
			}
			for _, want := range tt.wantReason {
				if !strings.Contains(pointer.Reason, want) {
					t.Errorf("Call() reason = %q; want it to name %q", pointer.Reason, want)
				}
			}
			for _, banned := range tt.wantNoWays {
				if strings.Contains(pointer.Reason, banned) {
					t.Errorf("Call() reason = %q; want it to omit %q", pointer.Reason, banned)
				}
			}
			if strings.HasPrefix(pointer.Reason, shedadapters.DecisionHaltPrefix) != tt.wantForParent {
				t.Errorf("Call() reason = %q; want the decision halt prefix = %v, since the arbiter may settle only a halt without it", pointer.Reason, tt.wantForParent)
			}
			if after, _, _ := ReadScope(f.paths); (after.AwaitedAt != "" && after.AwaitedAt != before.AwaitedAt) != tt.wantAwaited {
				t.Errorf("awaited_at %q after %q; want written = %v", after.AwaitedAt, before.AwaitedAt, tt.wantAwaited)
			}
			if tt.wantNoCommit {
				if len(f.commits) != 0 {
					t.Errorf("commits = %v; want none", f.commits)
				}
			} else if len(f.commits) == 0 || !slices.Equal(f.commits[0], []string{DirRel()}) {
				t.Errorf("commits = %v; want the whole durable directory", f.commits)
			}
			if tt.check != nil {
				tt.check(t, f)
			}
		})
	}
}
