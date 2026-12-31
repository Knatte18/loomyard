package mergeresolve

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// fakeMergeSurface is a fake merge surface that records call order and returns the results and errors set on it.
type fakeMergeSurface struct {
	mergeInResult      fabriclayout.MergeResult
	mergeInErr         error
	mergeInProgress    bool
	mergeInProgressErr error
	stageResolvedErr   error
	stageTrackedErr    error
	untrackedFiles     []string
	untrackedErr       error
	continueErr        error
	abortErr           error

	calls       []string
	stagedPaths []string
	// mergedAt is the source and tip MergeInAt was given, written source@tip.
	mergedAt string
}

func (f *fakeMergeSurface) MergeStageTracked() (fabriclayout.StageResult, error) {
	f.calls = append(f.calls, "MergeStageTracked")
	return fabriclayout.StageResult{}, f.stageTrackedErr
}

func (f *fakeMergeSurface) MergeUntrackedFiles() ([]string, error) {
	f.calls = append(f.calls, "MergeUntrackedFiles")
	return f.untrackedFiles, f.untrackedErr
}

func (f *fakeMergeSurface) MergeIn(source string) (fabriclayout.MergeResult, error) {
	f.calls = append(f.calls, "MergeIn")
	return f.mergeInResult, f.mergeInErr
}

func (f *fakeMergeSurface) MergeInAt(source, tip string) (fabriclayout.MergeResult, error) {
	f.calls = append(f.calls, "MergeInAt")
	f.mergedAt = source + "@" + tip
	return f.mergeInResult, f.mergeInErr
}

func (f *fakeMergeSurface) MergeStageResolved(paths []string) (fabriclayout.StageResult, error) {
	f.calls = append(f.calls, "MergeStageResolved")
	f.stagedPaths = paths
	return fabriclayout.StageResult{}, f.stageResolvedErr
}

func (f *fakeMergeSurface) MergeContinue(msg string) (fabriclayout.MergeResult, error) {
	f.calls = append(f.calls, "MergeContinue")
	return fabriclayout.MergeResult{}, f.continueErr
}

func (f *fakeMergeSurface) MergeAbort() (fabriclayout.MergeResult, error) {
	f.calls = append(f.calls, "MergeAbort")
	return fabriclayout.MergeResult{}, f.abortErr
}

func (f *fakeMergeSurface) MergeInProgress() (bool, error) {
	f.calls = append(f.calls, "MergeInProgress")
	return f.mergeInProgress, f.mergeInProgressErr
}

// calledAny reports whether name is in f.calls.
func (f *fakeMergeSurface) calledAny(name string) bool {
	for _, c := range f.calls {
		if c == name {
			return true
		}
	}
	return false
}

// indexOf returns the first index of name in f.calls, or -1.
func (f *fakeMergeSurface) indexOf(name string) int {
	for i, c := range f.calls {
		if c == name {
			return i
		}
	}
	return -1
}

// conflictStencilFixture is a minimal, valid conflict stencil carrying exactly the markers
// that a conflict spec fills.
const conflictStencilFixture = "# Conflict\n\n{{.parent_directive}}\n{{.edit_directive}}\n\nPaths:\n{{.conflicted_paths}}\n\nMarkerless:\n{{.markerless_paths}}\nChoices: {{.markerless_choices}}\n\nRecord: {{.decision_record_path}}\nHeading: {{.open_conflict_heading}}\nReport: {{.report_path}}\n"

// newTestDeps returns a Deps wired against fake, shuttle, and a fresh worktree/scratch/stencils
// directory tree under t.TempDir(), with the conflict stencil fixture seeded.
func newTestDeps(t *testing.T, fake *fakeMergeSurface, shuttle *shedfake.MergeShuttle) Deps {
	t.Helper()

	root := t.TempDir()
	worktreeRoot := filepath.Join(root, "worktree")
	scratchDir := filepath.Join(root, "scratch")
	stencilsDir := filepath.Join(root, "stencils", "landing")

	if err := os.MkdirAll(worktreeRoot, 0o755); err != nil {
		t.Fatalf("MkdirAll(worktreeRoot): %v", err)
	}
	stencilkit.SeedInto(t, filepath.Dir(stencilsDir))
	if err := os.WriteFile(filepath.Join(stencilsDir, "landing-template-conflict.md"), []byte(conflictStencilFixture), 0o644); err != nil {
		t.Fatalf("WriteFile(conflict stencil): %v", err)
	}

	return Deps{
		Fabric:             fake,
		Shuttle:            shuttle,
		WorktreeRoot:       worktreeRoot,
		ScratchDir:         scratchDir,
		StencilsDir:        filepath.Dir(stencilsDir),
		DecisionRecordPath: filepath.Join(root, "decision-record.md"),
		ConflictSpec:       "claude:sonnet",
		Registry:           modelspec.Registry{},
		Timeout:            time.Minute,
	}
}

// writeConflictedFixture writes relPath under deps.WorktreeRoot with content, creating parent
// directories as needed.
func writeConflictedFixture(t *testing.T, deps Deps, relPath, content string) {
	t.Helper()
	full := filepath.Join(deps.WorktreeRoot, relPath)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%s): %v", full, err)
	}
}

const conflictedContent = "<<<<<<< HEAD\nmine\n=======\ntheirs\n>>>>>>> feature\n"
const resolvedContent = "resolved content, no markers\n"

func TestResolve_MergesTheToldTip(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	fake := &fakeMergeSurface{mergeInResult: fabriclayout.MergeResult{Conflicts: nil}}
	r, err := New(newTestDeps(t, fake, &shedfake.MergeShuttle{}))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	res, err := r.Resolve(context.Background(), "source", "abc123")
	if err != nil {
		t.Fatalf("Resolve() error = %v; want nil", err)
	}
	if res.Outcome != OutcomeResolved {
		t.Errorf("Resolve() outcome = %q; want %q", res.Outcome, OutcomeResolved)
	}
	if fake.mergedAt != "source@abc123" {
		t.Errorf("MergeInAt saw %q; want %q", fake.mergedAt, "source@abc123")
	}
	if fake.calledAny("MergeIn") {
		t.Error("MergeIn was called; want only MergeInAt for a told tip")
	}
}

func TestResolve_CleanMergeNoSession(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	fake := &fakeMergeSurface{mergeInResult: fabriclayout.MergeResult{Conflicts: nil}}
	shuttle := &shedfake.MergeShuttle{}
	r, err := New(newTestDeps(t, fake, shuttle))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	res, err := r.Resolve(context.Background(), "source", "")
	if err != nil {
		t.Fatalf("Resolve() error = %v; want nil", err)
	}
	if res.Outcome != OutcomeResolved {
		t.Errorf("Resolve() outcome = %q; want %q", res.Outcome, OutcomeResolved)
	}
	if len(shuttle.Specs) != 0 {
		t.Errorf("shuttle was called %d time(s); want 0 for a clean merge", len(shuttle.Specs))
	}
	if !fake.calledAny("MergeIn") || fake.calledAny("MergeInAt") {
		t.Errorf("calls = %v; want MergeIn and no MergeInAt for an empty tip", fake.calls)
	}
}

func TestResolve_ConflictThenCleanScan_StagesThenConcludes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	paths := []string{"a.txt", "kept.bin"}
	fake := &fakeMergeSurface{mergeInResult: fabriclayout.MergeResult{Conflicts: paths}}
	deps := newTestDeps(t, fake, nil)
	writeConflictedFixture(t, deps, "a.txt", conflictedContent)
	// The underline is the file's own text, and no marker, also after the session.
	writeConflictedFixture(t, deps, "kept.bin", "Title\n=======\none side\x00\n")

	shuttle := &shedfake.MergeShuttle{
		Results: []shuttleengine.Result{{Outcome: shuttleengine.OutcomeDone}},
		DuringRun: func(callNumber int, spec shuttleengine.Spec) {
			writeConflictedFixture(t, deps, "a.txt", resolvedContent)
			report := "a.txt conflicted.\n\n- `kept.bin`: kept — the other side changed nothing the task needs\n"
			if err := os.WriteFile(spec.OutputFiles[0], []byte(report), 0o644); err != nil {
				t.Errorf("WriteFile(report): %v", err)
			}
		},
	}
	deps.Shuttle = shuttle
	r, err := New(deps)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	res, err := r.Resolve(context.Background(), "source", "")
	if err != nil {
		t.Fatalf("Resolve() error = %v; want nil", err)
	}
	if res.Outcome != OutcomeResolved {
		t.Errorf("Resolve() outcome = %q (%s); want %q", res.Outcome, res.Reason, OutcomeResolved)
	}
	if !slices.Equal(fake.stagedPaths, paths) {
		t.Errorf("staged paths = %v; want %v", fake.stagedPaths, paths)
	}
	if !fake.calledAny("MergeContinue") {
		t.Error("MergeContinue was never called")
	}

	stageIdx := fake.indexOf("MergeStageResolved")
	continueIdx := fake.indexOf("MergeContinue")
	if stageIdx == -1 || continueIdx == -1 || continueIdx < stageIdx {
		t.Errorf("call order = %v; want MergeStageResolved before MergeContinue", fake.calls)
	}
}

func TestResolve_SessionThatSettlesNoMerge_AbortsStuckWithoutStaging(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const handBack = "a.txt conflicts.\n\n## Open conflict\n\n- a.txt: the task asks for \"Welcome\",\n  the parent for \"Welcome back\".\n\n## b.txt\n\nNo merged text gives both.\n"
	const longMarkers = "<<<<<<<< HEAD:task.txt\nmine\n========\ntheirs\n>>>>>>>> main:parent.txt\n"
	tests := []struct {
		name string
		// start is what the merge leaves in the conflicted file.
		start string
		// content is what the session leaves in the conflicted file, and report its report; an empty report writes none.
		content      string
		report       string
		untracked    []string
		wantSessions int
		wantInReason []string
	}{
		{name: "markers left by both sessions", start: conflictedContent, content: conflictedContent, wantSessions: 2, wantInReason: []string{"a.txt"}},
		{name: "markers longer than seven characters left by both sessions", start: longMarkers, content: longMarkers, report: "- `a.txt`: edited — holds both changes\n", wantSessions: 2, wantInReason: []string{"a.txt"}},
		{name: "a markerless file changed with no choice reported", start: "one side\n", content: resolvedContent, report: "- `a.txt`: undecided\n- `a.txt.bak`: kept\n- `a.txt`: edited by both sides, undecided\n", wantSessions: 2, wantInReason: []string{"a.txt"}},
		{name: "a markerless file reported deleted and left in place", start: "one side\n", content: "one side\n", report: "- `a.txt`: deleted — nothing reads it\n", wantSessions: 2, wantInReason: []string{"a.txt"}},
		{name: "a heading underline is no conflict marker before the first session", start: "Title\n=======\nbody\n", content: resolvedContent, wantSessions: 2, wantInReason: []string{"a.txt"}},
		{name: "untracked files", start: conflictedContent, content: resolvedContent, untracked: []string{"new/one.go", "two.go"}, wantSessions: 1, wantInReason: []string{"new/one.go", "two.go"}},
		{name: "a conflict handed back", start: conflictedContent, content: conflictedContent, report: handBack, wantSessions: 1, wantInReason: []string{`the task asks for "Welcome", the parent for "Welcome back". ## b.txt No merged text gives both.; report: `}},
		{name: "a conflict handed back with the markers removed", start: conflictedContent, content: resolvedContent, report: handBack, wantSessions: 1, wantInReason: []string{`"Welcome back"`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fake := &fakeMergeSurface{
				mergeInResult:  fabriclayout.MergeResult{Conflicts: []string{"a.txt"}},
				untrackedFiles: tt.untracked,
			}
			deps := newTestDeps(t, fake, nil)
			writeConflictedFixture(t, deps, "a.txt", tt.start)
			shuttle := &shedfake.MergeShuttle{RunFn: func(spec shuttleengine.Spec) (shuttleengine.Result, error) {
				writeConflictedFixture(t, deps, "a.txt", tt.content)
				if tt.report != "" {
					if err := os.WriteFile(spec.OutputFiles[0], []byte(tt.report), 0o644); err != nil {
						return shuttleengine.Result{}, err
					}
				}
				return shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, nil
			}}
			deps.Shuttle = shuttle
			r, err := New(deps)
			if err != nil {
				t.Fatalf("New() error = %v", err)
			}

			res, err := r.Resolve(context.Background(), "source", "")
			if err != nil {
				t.Fatalf("Resolve() error = %v; want nil", err)
			}
			if res.Outcome != OutcomeStuck {
				t.Errorf("Resolve() outcome = %q; want %q", res.Outcome, OutcomeStuck)
			}
			if len(shuttle.Specs) != tt.wantSessions {
				t.Errorf("shuttle was called %d time(s); want %d", len(shuttle.Specs), tt.wantSessions)
			}
			for _, want := range tt.wantInReason {
				if !strings.Contains(res.Reason, want) {
					t.Errorf("Reason = %q; want it to contain %q", res.Reason, want)
				}
			}
			if !fake.calledAny("MergeAbort") {
				t.Error("MergeAbort was never called")
			}
			for _, verb := range []string{"MergeStageResolved", "MergeStageTracked", "MergeContinue"} {
				if fake.calledAny(verb) {
					t.Errorf("%s was called; want it never reached for a merge the session did not settle", verb)
				}
			}
		})
	}
}

func TestResolve_MergeInProgressAtEntry_AbortsBeforeNewAttempt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	fake := &fakeMergeSurface{
		mergeInProgress: true,
		mergeInResult:   fabriclayout.MergeResult{Conflicts: nil},
	}
	shuttle := &shedfake.MergeShuttle{}
	r, err := New(newTestDeps(t, fake, shuttle))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	if _, err := r.Resolve(context.Background(), "source", ""); err != nil {
		t.Fatalf("Resolve() error = %v; want nil", err)
	}

	abortIdx := fake.indexOf("MergeAbort")
	mergeInIdx := fake.indexOf("MergeIn")
	if abortIdx == -1 || mergeInIdx == -1 || abortIdx > mergeInIdx {
		t.Errorf("call order = %v; want MergeAbort before MergeIn", fake.calls)
	}
}

// unrecognizedMergeError is a typed error that no merge-in error case names explicitly.
// It proves the catch-all default is to escalate rather than fall through unhandled.
type unrecognizedMergeError struct{}

func (unrecognizedMergeError) Error() string { return "unrecognized merge failure" }

func TestResolve_MergeInError_StuckWithReasonNoAbort(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		err  error
	}{
		{"foreign merge state", &fabricengine.ErrForeignMergeState{}},
		{"unrecognized error hits the catch-all", unrecognizedMergeError{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fake := &fakeMergeSurface{mergeInErr: tt.err}
			r, err := New(newTestDeps(t, fake, &shedfake.MergeShuttle{}))
			if err != nil {
				t.Fatalf("New() error = %v", err)
			}

			res, err := r.Resolve(context.Background(), "source", "")
			if err != nil {
				t.Fatalf("Resolve() error = %v; want nil", err)
			}
			if res.Outcome != OutcomeStuck {
				t.Errorf("Resolve() outcome = %q; want %q", res.Outcome, OutcomeStuck)
			}
			if res.Reason == "" {
				t.Error("Reason is empty; want the error surfaced")
			}
			// A merge the run does not own must not be aborted.
			if fake.calledAny("MergeAbort") {
				t.Error("MergeAbort was called; want it never reached for a MergeIn error")
			}
		})
	}
}

// Not parallel: logcapture.Capture replaces the process-global logger.
func TestResolve_ShuttleOutcomes_MapToStuckNoConclude(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name    string
		outcome shuttleengine.Outcome
	}{
		{"Died", shuttleengine.OutcomeDied},
		{"Timeout", shuttleengine.OutcomeTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			paths := []string{"a.txt"}
			fake := &fakeMergeSurface{mergeInResult: fabriclayout.MergeResult{Conflicts: paths}}
			deps := newTestDeps(t, fake, nil)
			writeConflictedFixture(t, deps, "a.txt", conflictedContent)

			shuttle := &shedfake.MergeShuttle{Results: []shuttleengine.Result{{Outcome: tt.outcome, SessionID: "session-1", RunDir: "/run/dir"}}}
			deps.Shuttle = shuttle
			r, err := New(deps)
			if err != nil {
				t.Fatalf("New() error = %v", err)
			}
			buf := logcapture.Capture(t)

			res, err := r.Resolve(context.Background(), "source", "")
			if err != nil {
				t.Fatalf("Resolve() error = %v; want nil", err)
			}
			if res.Outcome != OutcomeStuck {
				t.Errorf("Resolve() outcome = %q; want %q", res.Outcome, OutcomeStuck)
			}
			if fake.calledAny("MergeContinue") {
				t.Error("MergeContinue was called; want it never reached")
			}
			logged := buf.String()
			if !strings.Contains(logged, "WARN") {
				t.Errorf("captured log %q does not contain level token %q", logged, "WARN")
			}
			for _, key := range []string{"outcome", "attempt", "sessionID", "runDir"} {
				if !strings.Contains(logged, key) {
					t.Errorf("captured log %q does not contain field key %q", logged, key)
				}
			}
		})
	}
}

// Not parallel: logcapture.Capture replaces the process-global logger.
func TestResolve_ShuttleOutcomes_WarnSurvivesAbortFailure(t *testing.T) {
	tiergate.Require(t, 0)
	paths := []string{"a.txt"}
	abortErr := errors.New("abort failed")
	fake := &fakeMergeSurface{mergeInResult: fabriclayout.MergeResult{Conflicts: paths}, abortErr: abortErr}
	deps := newTestDeps(t, fake, nil)
	writeConflictedFixture(t, deps, "a.txt", conflictedContent)

	shuttle := &shedfake.MergeShuttle{Results: []shuttleengine.Result{{Outcome: shuttleengine.OutcomeDied, SessionID: "session-1", RunDir: "/run/dir"}}}
	deps.Shuttle = shuttle
	r, err := New(deps)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	buf := logcapture.Capture(t)

	_, err = r.Resolve(context.Background(), "source", "")
	if err == nil {
		t.Fatal("Resolve() error = nil; want non-nil (MergeAbort failed)")
	}
	if !errors.Is(err, abortErr) {
		t.Errorf("Resolve() error = %v; want it to wrap %v", err, abortErr)
	}
	logged := buf.String()
	if !strings.Contains(logged, "WARN") {
		t.Errorf("captured log %q does not contain level token %q; want the warn line to survive the abort failure", logged, "WARN")
	}
}

func TestResolve_ContextCancellation_SurfacedAsError(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	fake := &fakeMergeSurface{}
	shuttle := &shedfake.MergeShuttle{}
	r, err := New(newTestDeps(t, fake, shuttle))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	res, err := r.Resolve(ctx, "source", "")
	if err == nil {
		t.Fatal("Resolve() error = nil; want non-nil")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Resolve() error = %v; want errors.Is(err, context.Canceled)", err)
	}
	if res.Outcome == OutcomeStuck {
		t.Errorf("Resolve() outcome = %q; want no stuck verdict under a cancelled context", res.Outcome)
	}
}

func TestResolve_AlreadyUpToDate_ResolvedNoSessionNoConclude(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	fake := &fakeMergeSurface{mergeInResult: fabriclayout.MergeResult{AlreadyUpToDate: true}}
	shuttle := &shedfake.MergeShuttle{}
	r, err := New(newTestDeps(t, fake, shuttle))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	res, err := r.Resolve(context.Background(), "source", "")
	if err != nil {
		t.Fatalf("Resolve() error = %v; want nil", err)
	}
	if res.Outcome != OutcomeResolved || !res.AlreadyUpToDate {
		t.Errorf("Resolve() = %+v; want resolved with AlreadyUpToDate", res)
	}
	if len(shuttle.Specs) != 0 {
		t.Errorf("shuttle was called %d time(s); want 0", len(shuttle.Specs))
	}
	if fake.calledAny("MergeContinue") {
		t.Error("MergeContinue was called; want it never reached")
	}
}

func TestResolve_RetryUsesDistinctReportPath(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	paths := []string{"a.txt"}
	fake := &fakeMergeSurface{mergeInResult: fabriclayout.MergeResult{Conflicts: paths}}
	deps := newTestDeps(t, fake, nil)
	writeConflictedFixture(t, deps, "a.txt", conflictedContent)

	shuttle := &shedfake.MergeShuttle{
		Results: []shuttleengine.Result{
			{Outcome: shuttleengine.OutcomeDone},
			{Outcome: shuttleengine.OutcomeDone},
		},
	}
	deps.Shuttle = shuttle
	r, err := New(deps)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	if _, err := r.Resolve(context.Background(), "source", ""); err != nil {
		t.Fatalf("Resolve() error = %v; want nil", err)
	}

	if len(shuttle.Specs) != 2 {
		t.Fatalf("shuttle was called %d time(s); want 2", len(shuttle.Specs))
	}
	first := shuttle.Specs[0].OutputFiles[0]
	second := shuttle.Specs[1].OutputFiles[0]
	if first == second {
		t.Errorf("both attempts named the same report path %q; want distinct per-attempt paths", first)
	}
}

func TestResolve_ScratchDirAbsent_FirstSpecBuildCreatesIt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	paths := []string{"a.txt"}
	fake := &fakeMergeSurface{mergeInResult: fabriclayout.MergeResult{Conflicts: paths}}
	deps := newTestDeps(t, fake, nil)
	writeConflictedFixture(t, deps, "a.txt", conflictedContent)

	if _, err := os.Stat(deps.ScratchDir); !os.IsNotExist(err) {
		t.Fatalf("ScratchDir already exists before Resolve; test setup is invalid")
	}

	shuttle := &shedfake.MergeShuttle{
		Results: []shuttleengine.Result{{Outcome: shuttleengine.OutcomeDone}},
		DuringRun: func(callNumber int, spec shuttleengine.Spec) {
			writeConflictedFixture(t, deps, "a.txt", resolvedContent)
		},
	}
	deps.Shuttle = shuttle
	r, err := New(deps)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	if _, err := r.Resolve(context.Background(), "source", ""); err != nil {
		t.Fatalf("Resolve() error = %v; want nil", err)
	}
	if info, err := os.Stat(deps.ScratchDir); err != nil || !info.IsDir() {
		t.Errorf("ScratchDir was not created by the first spec build: %v", err)
	}
}

func TestResolve_SessionEditsTrackedFile_StagesTrackedBeforeConclude(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	paths := []string{"a.txt"}
	fake := &fakeMergeSurface{mergeInResult: fabriclayout.MergeResult{Conflicts: paths}}
	deps := newTestDeps(t, fake, nil)
	writeConflictedFixture(t, deps, "a.txt", conflictedContent)
	writeConflictedFixture(t, deps, "other.txt", "before\n")

	shuttle := &shedfake.MergeShuttle{
		Results: []shuttleengine.Result{{Outcome: shuttleengine.OutcomeDone}},
		DuringRun: func(callNumber int, spec shuttleengine.Spec) {
			writeConflictedFixture(t, deps, "a.txt", resolvedContent)
			writeConflictedFixture(t, deps, "other.txt", "after\n")
		},
	}
	deps.Shuttle = shuttle
	r, err := New(deps)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	res, err := r.Resolve(context.Background(), "source", "")
	if err != nil {
		t.Fatalf("Resolve() error = %v; want nil", err)
	}
	if res.Outcome != OutcomeResolved {
		t.Errorf("Resolve() outcome = %q; want %q", res.Outcome, OutcomeResolved)
	}

	resolvedIdx := fake.indexOf("MergeStageResolved")
	trackedIdx := fake.indexOf("MergeStageTracked")
	continueIdx := fake.indexOf("MergeContinue")
	if resolvedIdx == -1 || trackedIdx < resolvedIdx || continueIdx < trackedIdx {
		t.Errorf("call order = %v; want MergeStageResolved, MergeStageTracked, MergeContinue in that order", fake.calls)
	}
}

func TestResolve_StaleReportFromEarlierCall_IsClearedAtEntry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	paths := []string{"a.txt"}
	fake := &fakeMergeSurface{mergeInResult: fabriclayout.MergeResult{Conflicts: paths}}
	deps := newTestDeps(t, fake, nil)
	writeConflictedFixture(t, deps, "a.txt", conflictedContent)

	stale := filepath.Join(deps.ScratchDir, "conflict-resolution", reportNamePrefix+"1.md")
	if err := os.MkdirAll(filepath.Dir(stale), 0o755); err != nil {
		t.Fatalf("MkdirAll(report folder): %v", err)
	}
	if err := os.WriteFile(stale, []byte("an earlier call's report\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(stale report): %v", err)
	}

	var staleAtRun bool
	shuttle := &shedfake.MergeShuttle{
		Results: []shuttleengine.Result{{Outcome: shuttleengine.OutcomeDone}},
		DuringRun: func(callNumber int, spec shuttleengine.Spec) {
			_, err := os.Stat(stale)
			staleAtRun = err == nil
			writeConflictedFixture(t, deps, "a.txt", resolvedContent)
		},
	}
	deps.Shuttle = shuttle
	r, err := New(deps)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	res, err := r.Resolve(context.Background(), "source", "")
	if err != nil {
		t.Fatalf("Resolve() error = %v; want nil", err)
	}
	if res.Outcome != OutcomeResolved {
		t.Errorf("Resolve() outcome = %q; want %q", res.Outcome, OutcomeResolved)
	}
	if staleAtRun {
		t.Error("the earlier call's report still existed when the session ran; want it cleared at entry")
	}
}

func TestBuildConflictSpec_SkillsAndParentDirective(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name       string
		parentName string
		want       string
		language   []string
		wantSkills string
		// conflictSpec replaces the deps' conflict model when set.
		conflictSpec string
		engine       string
		otherEngine  string
	}{
		{"with parent", "ab:cd:weaver", "ab:cd:weaver", nil, "", "", "claude", "codex"},
		{"no parent", "", "No parent is recorded", nil, "", "", "claude", "codex"},
		{"language skills only", "", "No parent is recorded", []string{"scribe:golang-testing", "scribe:code-quality"}, "scribe:golang-testing,scribe:code-quality", "", "claude", "codex"},
		{"on codex", "", "No parent is recorded", nil, "", "codex:sonnet", "codex", "claude"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			deps := newTestDeps(t, &fakeMergeSurface{}, &shedfake.MergeShuttle{})
			deps.ParentName = tt.parentName
			deps.LanguageSkills = tt.language
			if tt.conflictSpec != "" {
				deps.ConflictSpec = tt.conflictSpec
			}

			spec, err := buildConflictSpec(deps, ConflictPaths{All: []string{"a.txt"}}, 1)
			if err != nil {
				t.Fatalf("buildConflictSpec error = %v; want nil", err)
			}
			if !strings.Contains(spec.Prompt, tt.want) {
				t.Errorf("Prompt = %q; want it to contain %q", spec.Prompt, tt.want)
			}
			stencilkit.RequireEditDirectiveOf(t, deps.StencilsDir, spec.Prompt, tt.engine, tt.otherEngine)
			if spec.PromptEngine != tt.engine {
				t.Errorf("PromptEngine = %q; want %q, the engine the conflict choice resolves to", spec.PromptEngine, tt.engine)
			}
			if tt.parentName == "" && strings.Contains(spec.Prompt, "Your parent is") {
				t.Errorf("Prompt = %q; want the no-parent variant", spec.Prompt)
			}
			if spec.ConfigRole != agentconfig.RoleConflictResolver {
				t.Errorf("ConfigRole = %q; want %q", spec.ConfigRole, agentconfig.RoleConflictResolver)
			}
			if got := strings.Join(spec.Skills, ","); got != tt.wantSkills {
				t.Errorf("Skills = %q; want %q", got, tt.wantSkills)
			}
			if spec.Segment != segmentcolor.Landing {
				t.Errorf("Segment = %q; want %q", spec.Segment, segmentcolor.Landing)
			}
			if spec.Engine != tt.engine {
				t.Errorf("Engine = %q; want %q, the conflict alias's engine", spec.Engine, tt.engine)
			}
			if len(spec.Requires) != 0 {
				t.Errorf("Requires = %v; want none, merge-resolve declares nothing", spec.Requires)
			}
		})
	}
}
