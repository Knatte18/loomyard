// baseline_test.go — tier 0 tests for the Drift-Baseline producer over fake Deps and the in-memory records store.

package driftengine

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// checkRecordedScope fails t unless the scope record matches want.
// It compares the scope, source, diff mode, key patterns and volatile keys.
func checkRecordedScope(t *testing.T, f *baselineFixture, want ScopeRecord) {
	t.Helper()
	got, found, err := ReadScope(f.paths)
	if err != nil || !found || got.Scope != want.Scope || got.ScopeSource != want.ScopeSource || got.Diff != want.Diff || !slices.Equal(got.KeyPatterns, want.KeyPatterns) || !slices.Equal(got.Volatile.Keys, want.Volatile.Keys) {
		t.Errorf("ReadScope() = %+v, %v, %v; want scope %q from %q, diff %q, patterns %q, volatile keys %q", got, found, err, want.Scope, want.ScopeSource, want.Diff, want.KeyPatterns, want.Volatile.Keys)
	}
}

// TestDriftBaseline covers the scope the row records from config and the capture start and refusal.
// It also covers the pass with drift switched off and the paths committed on every way out.
func TestDriftBaseline(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	whole := []string{DirRel()}
	haltWays := []string{CaptureHaltPrefix + DeferHaltPrefix, "lym drift capture", "lym drift defer", "lym loom resume"}
	fullFromConfig := ScopeRecord{Scope: ScopeFull, Diff: DiffLines, KeyPatterns: []string{keyValuePattern}, Volatile: Volatile{Keys: []string{"captured_at"}}}

	tests := []struct {
		name       string
		setup      func(f *baselineFixture)
		want       shedengine.Outcome
		wantErr    string
		wantReason []string
		// wantNoReason lists text the reason must not hold.
		wantNoReason []string
		wantStarts   int
		wantRuns     int
		// wantCommit nil wants no commit at all.
		wantCommit []string
		// wantDeferrable is true for a Stuck that lym drift defer settles.
		wantDeferrable bool
		check          func(t *testing.T, f *baselineFixture)
	}{
		{
			name:  "drift.scope off records off with its source and takes no capture",
			setup: func(f *baselineFixture) { f.configScope = ScopeOff },
			want:  shedengine.Done,
			check: func(t *testing.T, f *baselineFixture) {
				checkRecordedScope(t, f, ScopeRecord{Scope: ScopeOff, ScopeSource: driftScopeKey})
				requireRecordsCommits(t, f.store, 0, 1)
			},
		},
		{
			name:       "an unset scope records full with the config's diff and patterns and starts the capture",
			want:       shedengine.Done,
			wantStarts: 1,
			check: func(t *testing.T, f *baselineFixture) {
				checkRecordedScope(t, f, fullFromConfig)
				requireRecordsCommits(t, f.store, 0, 1)
			},
		},
		{
			name: "a recorded scope survives a config change, and so do its mode and patterns",
			setup: func(f *baselineFixture) {
				f.seedScopeRecord(ScopeRecord{Scope: ScopeFull, Diff: DiffCommand, KeyPatterns: []string{"other"}})
				f.configScope = ScopeOff
			},
			want:       shedengine.Done,
			wantStarts: 1,
			check: func(t *testing.T, f *baselineFixture) {
				checkRecordedScope(t, f, ScopeRecord{Scope: ScopeFull, Diff: DiffCommand, KeyPatterns: []string{"other"}})
				requireRecordsCommits(t, f.store, 0, 0)
			},
		},
		{
			name: "a live chair of either removed role is ended before the scope is recorded",
			want: shedengine.Done, wantStarts: 1,
			check: func(t *testing.T, f *baselineFixture) {
				if want := [][]string{{"drift-baseline", "drift-verify"}}; !slices.EqualFunc(f.endedRoles, want, slices.Equal) {
					t.Errorf("ended roles = %v; want %v", f.endedRoles, want)
				}
				if !slices.Equal(f.scopeAtEnd, []bool{false}) {
					t.Errorf("scope recorded when the chairs were ended = %v; want none yet", f.scopeAtEnd)
				}
			},
		},
		{
			name: "awaited_at set takes no capture",
			setup: func(f *baselineFixture) {
				f.seedScopeRecord(ScopeRecord{Scope: ScopeFull, AwaitedAt: "2026-01-01T00:00:00Z", Deferred: true})
			},
			want: shedengine.Done,
		},
		{
			name: "a held lock is left running",
			setup: func(f *baselineFixture) {
				f.seedScopeRecord(ScopeRecord{Scope: ScopeFull})
				f.holdCaptureLock()
			},
			want: shedengine.Done,
			check: func(t *testing.T, f *baselineFixture) {
				if len(f.sleeps) != 0 {
					t.Errorf("sleeps = %v; want none, since the capture is left running", f.sleeps)
				}
			},
		},
		{
			name: "a passed record is left alone",
			setup: func(f *baselineFixture) {
				f.seedScopeRecord(ScopeRecord{Scope: ScopeFull})
				if err := WriteCapture(f.paths, CaptureRecord{State: CapturePassed}); err != nil {
					f.t.Fatal(err)
				}
			},
			want: shedengine.Done,
		},
		{
			name: "a running record with a free lock captures again",
			setup: func(f *baselineFixture) {
				f.seedScopeRecord(ScopeRecord{Scope: ScopeFull})
				if err := WriteCapture(f.paths, CaptureRecord{State: CaptureRunning, Pid: 1}); err != nil {
					f.t.Fatal(err)
				}
			},
			want:       shedengine.Done,
			wantStarts: 1,
		},
		{
			name: "a failed record captures again",
			setup: func(f *baselineFixture) {
				f.seedScopeRecord(ScopeRecord{Scope: ScopeFull})
				if err := WriteCapture(f.paths, CaptureRecord{State: CaptureFailed}); err != nil {
					f.t.Fatal(err)
				}
			},
			want:       shedengine.Done,
			wantStarts: 1,
		},
		{
			name:       "a moved HEAD is Stuck naming defer",
			setup:      func(f *baselineFixture) { f.head = "bbb" },
			want:       shedengine.Stuck,
			wantReason: []string{CaptureHaltPrefix + DeferHaltPrefix, "lym drift defer", "lym loom resume"},
		},
		{
			name:       "a dirty tree on the branch point names restoring or stashing, resume and defer",
			setup:      func(f *baselineFixture) { f.dirty = []string{"a.go", "b.go"} },
			want:       shedengine.Stuck,
			wantReason: []string{CaptureHaltPrefix + DeferHaltPrefix, "a.go, b.go", "restore those paths to HEAD or stash them", "lym loom resume", "lym drift defer"},
		},
		{
			name:       "a breakaway refusal falls back to the foreground capture",
			setup:      func(f *baselineFixture) { f.startErr = ErrBreakawayRefused },
			want:       shedengine.Done,
			wantStarts: 1,
			wantRuns:   1,
			wantCommit: whole,
		},
		{
			name: "a failed foreground fallback is Stuck naming capture and defer",
			setup: func(f *baselineFixture) {
				f.startErr = ErrBreakawayRefused
				f.runRecord = CaptureRecord{State: CaptureFailed, Reason: "exit 2", Log: "capture.log"}
			},
			want:       shedengine.Stuck,
			wantReason: haltWays,
			wantStarts: 1,
			wantRuns:   1,
			wantCommit: whole,
		},
		{
			name: "a child that did not record its start is a capture halt naming the child's log, which lym drift defer settles",
			setup: func(f *baselineFixture) {
				f.startErr = startFailure(SpawnRequest{}, "child.log", "ended before it recorded its start")
			},
			want:           shedengine.Stuck,
			wantReason:     []string{CaptureHaltPrefix + DeferHaltPrefix, "child.log", "lym loom resume", "lym drift defer"},
			wantStarts:     1,
			wantDeferrable: true,
		},
		{
			name: "a child that ended on an error a resume cannot change is a capture halt offering only defer and a fix",
			setup: func(f *baselineFixture) {
				f.startErr = childNoRecordError{text: "drift: the capture child ended before it recorded its start: cwd /w does not equal the anchored directory /w/backend; its log is child.log", lasting: true}
			},
			want:           shedengine.Stuck,
			wantReason:     []string{CaptureHaltPrefix + DeferHaltPrefix, "does not equal the anchored directory", "child.log", "lym loom resume cannot change this error", "lym drift defer followed by lym loom resume", "fix of the error's cause"},
			wantNoReason:   []string{"lym loom resume to capture again"},
			wantStarts:     1,
			wantDeferrable: true,
		},
		{
			name:       "an environment fault starting the capture is an error that offers no defer",
			setup:      func(f *baselineFixture) { f.startErr = errors.New("drift: resolve this binary: no such file") },
			wantErr:    "resolve this binary",
			wantStarts: 1,
		},
		{
			name:       "a held capture lock at the start keeps its own refusal",
			setup:      func(f *baselineFixture) { f.startErr = lockHeldRefusal("capture.lock") },
			wantErr:    "a capture already holds capture.lock",
			wantStarts: 1,
		},
		{
			name: "drift switched off passes a run halted on a failed capture, with no capture or commit",
			setup: func(f *baselineFixture) {
				f.seedScopeRecord(ScopeRecord{Scope: ScopeFull})
				f.writeCapture(CaptureRecord{State: CaptureFailed})
				f.disabled = true
			},
			want:       shedengine.Done,
			wantReason: []string{"drift.enabled = false"},
			check: func(t *testing.T, f *baselineFixture) {
				if len(f.endedRoles) != 0 {
					t.Errorf("ended roles = %v; want none while drift is off", f.endedRoles)
				}
			},
		},
		{
			name:       "a drift config that fails to load is Stuck naming lym loom resume",
			setup:      func(f *baselineFixture) { f.configErr = errors.New(`drift config key "capture.timeout_min": missing`) },
			want:       shedengine.Stuck,
			wantReason: []string{"capture.timeout_min", "lym loom resume"},
		},
		{
			name:       "an undeclared capture names lym config drift",
			setup:      func(f *baselineFixture) { f.declared = false },
			want:       shedengine.Stuck,
			wantReason: []string{"lym config drift", "lym loom resume"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newBaselineFixture(t)
			if tt.setup != nil {
				tt.setup(f)
			}

			outcome, pointer, err := NewDriftBaseline("Drift-Baseline", Row{}, f.deps).Call(context.Background())
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Call() error = %v; want one naming %q", err, tt.wantErr)
				}
			} else {
				if err != nil {
					t.Fatalf("Call() error = %v; want nil", err)
				}
				if outcome != tt.want {
					t.Errorf("Call() outcome = %q (%s); want %q", outcome, pointer.Reason, tt.want)
				}
			}
			for _, want := range tt.wantReason {
				if !strings.Contains(pointer.Reason, want) {
					t.Errorf("Call() reason = %q; want it to name %q", pointer.Reason, want)
				}
			}
			for _, unwanted := range tt.wantNoReason {
				if strings.Contains(pointer.Reason, unwanted) {
					t.Errorf("Call() reason = %q; want it without %q", pointer.Reason, unwanted)
				}
			}
			if strings.HasPrefix(pointer.Reason, CaptureHaltPrefix) && !strings.HasPrefix(pointer.Reason, CaptureHaltPrefix+DeferHaltPrefix) {
				t.Errorf("Call() reason = %q; want a capture halt to carry the defer prefix right after the capture prefix", pointer.Reason)
			}
			if strings.Contains(pointer.Reason, "remov") {
				t.Errorf("Call() reason = %q; want no removing offered as a way forward", pointer.Reason)
			}
			if f.seats.Calls+f.seats.ProbeCalls+f.seats.ResumeCalls != 0 {
				t.Errorf("seat runner calls = %d runs, %d probes, %d resumes; want no agent", f.seats.Calls, f.seats.ProbeCalls, f.seats.ResumeCalls)
			}
			if f.starts != tt.wantStarts || f.runs != tt.wantRuns {
				t.Errorf("starts/runs = %d/%d; want %d/%d", f.starts, f.runs, tt.wantStarts, tt.wantRuns)
			}
			if tt.wantCommit == nil {
				if len(f.commits) != 0 {
					t.Errorf("commits = %v; want none through Deps.Commit", f.commits)
				}
			} else if len(f.commits) != 1 || !slices.Equal(f.commits[0], tt.wantCommit) {
				t.Errorf("commits = %v; want one commit of %v", f.commits, tt.wantCommit)
			}
			if tt.wantDeferrable {
				if err := Defer(f.deps, statusAt("Drift-Baseline", shedengine.StateBlocked, pointer.Reason)); err != nil {
					t.Errorf("Defer() at the halt = %v; want it admitted", err)
				}
			}
			if tt.check != nil {
				tt.check(t, f)
			}
		})
	}
}
