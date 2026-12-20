// status_test.go covers the generic status body's refusing absent-file disposition and its found envelope.
// It also covers StatusExtras merging and its un-re-prefixed error, the told decode prefix,
// and the --watch tail's rendering and dedupe.

package shedverbs

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func statusTexts() VerbTexts {
	return VerbTexts{Status: VerbText{Use: "status", Short: "status of the fake shed"}}
}

// TestStatusCmd_AbsentFile_Refuse covers the refusing disposition: the told message lands on the
// error envelope. The status-lock path's parent already exists, matching the state both shipped
// consumers are in whenever this disposition actually fires.
func TestStatusCmd_AbsentFile_Refuse(t *testing.T) {
	tiergate.Require(t, 0)
	paths := newTestPaths(t)
	if err := os.MkdirAll(filepath.Dir(paths.StatusLockPath), 0o755); err != nil {
		t.Fatalf("mkdir status lock parent: %v", err)
	}

	spec := &Spec{
		StatusPath:      paths.StatusPath,
		StatusLockPath:  paths.StatusLockPath,
		DecodeErrPrefix: "loom:",
		AbsentStatus:    AbsentDisposition{Refuse: true, RefuseMessage: "loom: no status file; run \"lym loom start\" first"},
	}

	env, code := execEnvelope(t, statusCmd(statusTexts(), spec), nil)
	if code != 1 {
		t.Fatalf("exit code = %d; want 1", code)
	}
	if env["error"] != spec.AbsentStatus.RefuseMessage {
		t.Errorf("error = %v; want %q", env["error"], spec.AbsentStatus.RefuseMessage)
	}
	if env["found"] != false {
		t.Errorf("found = %v; want false", env["found"])
	}
	if _, ok := env["trace_dir"]; !ok {
		t.Errorf("envelope missing trace_dir: %v", env)
	}
}

// TestStatusCmd_StatusExtrasMerging covers a StatusExtras hook merging onto the four-key core.
func TestStatusCmd_StatusExtrasMerging(t *testing.T) {
	tiergate.Require(t, 0)
	paths := newTestPaths(t)
	if err := os.MkdirAll(filepath.Dir(paths.StatusLockPath), 0o755); err != nil {
		t.Fatalf("mkdir status lock parent: %v", err)
	}
	seedStatus(t, paths, "Only")

	spec := &Spec{
		StatusPath:      paths.StatusPath,
		StatusLockPath:  paths.StatusLockPath,
		DecodeErrPrefix: "loom:",
		Hooks: Hooks{
			StatusExtras: func(st shedengine.Status) (map[string]any, error) {
				return map[string]any{"slug": "some-slug"}, nil
			},
		},
	}

	env, code := execEnvelope(t, statusCmd(statusTexts(), spec), nil)
	if code != 0 {
		t.Fatalf("exit code = %d; want 0", code)
	}
	for _, key := range []string{"current_producer", "state", "error", "activity", "slug", "ok"} {
		if _, ok := env[key]; !ok {
			t.Errorf("envelope missing key %q: %v", key, env)
		}
	}
	if env["slug"] != "some-slug" {
		t.Errorf("slug = %v; want %q", env["slug"], "some-slug")
	}
}

// TestStatusCmd_StatusExtrasErrorVerbatim covers a StatusExtras error reaching the error envelope
// verbatim, with no re-prefixing.
func TestStatusCmd_StatusExtrasErrorVerbatim(t *testing.T) {
	tiergate.Require(t, 0)
	paths := newTestPaths(t)
	if err := os.MkdirAll(filepath.Dir(paths.StatusLockPath), 0o755); err != nil {
		t.Fatalf("mkdir status lock parent: %v", err)
	}
	seedStatus(t, paths, "Only")

	wantErr := errors.New("extras exploded")
	spec := &Spec{
		StatusPath:      paths.StatusPath,
		StatusLockPath:  paths.StatusLockPath,
		DecodeErrPrefix: "loom:",
		Hooks: Hooks{
			StatusExtras: func(st shedengine.Status) (map[string]any, error) {
				return nil, wantErr
			},
		},
	}

	env, code := execEnvelope(t, statusCmd(statusTexts(), spec), nil)
	if code != 1 {
		t.Fatalf("exit code = %d; want 1", code)
	}
	if env["error"] != wantErr.Error() {
		t.Errorf("error = %v; want verbatim %q (no re-prefixing)", env["error"], wantErr.Error())
	}
}

// TestStatusCmd_DecodeErrorPrefixIsTold asserts the decode-error prefix is the told one.
func TestStatusCmd_DecodeErrorPrefixIsTold(t *testing.T) {
	tiergate.Require(t, 0)
	paths := newTestPaths(t)
	if err := os.MkdirAll(filepath.Dir(paths.StatusLockPath), 0o755); err != nil {
		t.Fatalf("mkdir status lock parent: %v", err)
	}
	// Malformed JSON: state.ReadJSON fails to decode.
	if err := os.WriteFile(paths.StatusPath, []byte("not json"), 0o644); err != nil {
		t.Fatalf("write malformed status file: %v", err)
	}

	spec := &Spec{
		StatusPath:      paths.StatusPath,
		StatusLockPath:  paths.StatusLockPath,
		DecodeErrPrefix: "battencli:",
	}

	env, code := execEnvelope(t, statusCmd(statusTexts(), spec), nil)
	if code != 1 {
		t.Fatalf("exit code = %d; want 1", code)
	}
	gotErr, _ := env["error"].(string)
	if !strings.HasPrefix(gotErr, "battencli: decode status file "+paths.StatusPath+": ") {
		t.Errorf("error = %q; want the told prefix", gotErr)
	}
}

// TestRenderStatusLine_LabelAndOptionalTails asserts the told label appears in the rendered line and the optional last/wait tails are included only when non-empty.
//
//testtiming:keep pins the told label and the optional last and wait tails of the status line, which its covering test does not
func TestRenderStatusLine_LabelAndOptionalTails(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		label    string
		activity shedengine.Activity
		want     string
	}{
		{"both tails", "loom", shedengine.Activity{Now: "Plan-Write", Last: "Discussion-Write → done", Wait: "5m"},
			"loom running | now Plan-Write | last Discussion-Write → done | wait 5m"},
		{"no tails", "batten", shedengine.Activity{Now: "Plan-Write"}, "batten running | now Plan-Write"},
		{"last only", "loom", shedengine.Activity{Now: "Discussion-Write", Last: "Preflight → done"},
			"loom running | now Discussion-Write | last Preflight → done"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			st := shedengine.Status{State: shedengine.StateRunning, Activity: tt.activity}
			if line := RenderStatusLine(tt.label, st); line != tt.want {
				t.Errorf("RenderStatusLine = %q; want %q", line, tt.want)
			}
		})
	}
}

// TestPrintStatusLinesOnChange_LineSequences drives PrintStatusLinesOnChange through a finite polls count.
// The sleep is injected.
// Only changes print, a repeated unavailable line prints once, and a line whose key is unchanged is suppressed.
func TestPrintStatusLinesOnChange_LineSequences(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name  string
		polls []string
		// keys are the polls' change keys; nil makes each polled line its own key.
		keys []string
		want []string
	}{
		{
			name:  "ElapsedOnlyChangeIsSuppressed",
			polls: []string{"loom running | waiting verify running 0s", "loom running | waiting verify running 1s", "loom running | waiting verify running 2s (attempt 2)"},
			keys:  []string{"loom running | waiting verify running <elapsed>", "loom running | waiting verify running <elapsed>", "loom running | waiting verify running <elapsed> (attempt 2)"},
			want:  []string{"loom running | waiting verify running 0s", "loom running | waiting verify running 2s (attempt 2)"},
		},
		{
			name:  "ChangeOnlyPrinting",
			polls: []string{"a", "a", "b", "b", "b", "c"},
			want:  []string{"a", "b", "c"},
		},
		{
			name:  "TransientUnavailableIsAlsoDeduped",
			polls: []string{UnavailableLine("loom"), UnavailableLine("loom"), "loom running | now Plan-Write"},
			want:  []string{UnavailableLine("loom"), "loom running | now Plan-Write"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			next := 0
			poll := func() (string, string) {
				line, key := tt.polls[next], tt.polls[next]
				if tt.keys != nil {
					key = tt.keys[next]
				}
				next++
				return line, key
			}
			sleeps := 0

			var out strings.Builder
			PrintStatusLinesOnChange(&out, poll, func() { sleeps++ }, len(tt.polls))

			got := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
			if len(got) != len(tt.want) {
				t.Fatalf("printed %d line(s) %q; want %d line(s) %q", len(got), got, len(tt.want), tt.want)
			}
			for i := range tt.want {
				if got[i] != tt.want[i] {
					t.Errorf("line %d = %q; want %q", i, got[i], tt.want[i])
				}
			}
			if sleeps != len(tt.polls) {
				t.Errorf("sleeps = %d; want %d", sleeps, len(tt.polls))
			}
		})
	}
}

func TestIdleGapsOf(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		history []shedengine.HistoryEntry
		want    []IdleGap
	}{
		{
			name: "GapAtTheFloorIsReported",
			history: []shedengine.HistoryEntry{
				{Producer: "A", Outcome: shedengine.Stuck, At: "2026-11-11T08:00:00Z"},
				{Producer: "A", Outcome: shedengine.Done, StartedAt: "2026-11-11T08:05:00Z", At: "2026-11-11T08:30:00Z"},
			},
			want: []IdleGap{{After: "A", AfterOutcome: "stuck", Before: "A", From: "2026-11-11T08:00:00Z", To: "2026-11-11T08:05:00Z", Idle: "5m0s"}},
		},
		{
			name: "GapUnderTheFloorIsNot",
			history: []shedengine.HistoryEntry{
				{Producer: "A", Outcome: shedengine.Done, At: "2026-11-11T08:00:00Z"},
				{Producer: "B", Outcome: shedengine.Done, StartedAt: "2026-11-11T08:04:59Z", At: "2026-11-11T09:00:00Z"},
			},
			want: []IdleGap{},
		},
		{
			name: "FoldedEntryEndsAtItsLastCall",
			history: []shedengine.HistoryEntry{
				{Producer: "A", Outcome: shedengine.Stuck, At: "2026-11-11T08:00:00Z", LastAt: "2026-11-11T09:00:00Z"},
				{Producer: "B", Outcome: shedengine.Done, StartedAt: "2026-11-11T09:30:00Z", At: "2026-11-11T09:40:00Z"},
			},
			want: []IdleGap{{After: "A", AfterOutcome: "stuck", Before: "B", From: "2026-11-11T09:00:00Z", To: "2026-11-11T09:30:00Z", Idle: "30m0s"}},
		},
		{
			name: "GotoEndsTheGapAtItsOwnTime",
			history: []shedengine.HistoryEntry{
				{Producer: "A", Outcome: shedengine.Stuck, At: "2026-11-11T08:00:00Z"},
				{Producer: "B", Outcome: shedengine.OutcomeGoto, At: "2026-11-11T10:00:00Z"},
			},
			want: []IdleGap{{After: "A", AfterOutcome: "stuck", Before: "B", From: "2026-11-11T08:00:00Z", To: "2026-11-11T10:00:00Z", Idle: "2h0m0s"}},
		},
		{
			name: "CallEntryWithNoStartTimeEndsNoGap",
			history: []shedengine.HistoryEntry{
				{Producer: "A", Outcome: shedengine.Stuck, At: "2026-11-11T08:00:00Z"},
				{Producer: "A", Outcome: shedengine.Done, At: "2026-11-11T12:00:00Z"},
			},
			want: []IdleGap{},
		},
		{
			name: "UnparseableTimeEndsNoGap",
			history: []shedengine.HistoryEntry{
				{Producer: "A", Outcome: shedengine.Stuck, At: "not a time"},
				{Producer: "A", Outcome: shedengine.Done, StartedAt: "2026-11-11T12:00:00Z", At: "2026-11-11T12:10:00Z"},
			},
			want: []IdleGap{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := idleGapsOf(tt.history); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("idleGapsOf() = %+v; want %+v", got, tt.want)
			}
		})
	}
}

// seededStatusSpec builds a Spec over a seeded status file whose history holds two entries.
func seededStatusSpec(t *testing.T, hooks Hooks) *Spec {
	t.Helper()
	paths := newTestPaths(t)
	if err := os.MkdirAll(filepath.Dir(paths.StatusLockPath), 0o755); err != nil {
		t.Fatalf("mkdir status lock parent: %v", err)
	}
	seedStatus(t, paths, "Only")
	st, _, err := state.ReadJSON[shedengine.Status](paths.StatusPath, paths.StatusLockPath)
	if err != nil {
		t.Fatalf("read seeded status: %v", err)
	}
	st.History = []shedengine.HistoryEntry{{Producer: "A"}, {Producer: "B"}}
	if err := state.WriteJSON(paths.StatusPath, paths.StatusLockPath, st); err != nil {
		t.Fatalf("write status with history: %v", err)
	}
	return &Spec{
		StatusPath:      paths.StatusPath,
		StatusLockPath:  paths.StatusLockPath,
		DecodeErrPrefix: "loom:",
		Hooks:           hooks,
	}
}

// TestStatusCmd_FoundEnvelope_GenericCore asserts the found envelope carries pause_reason, history_length,
// interrupt_policy and trace_dir from the generic core, with an empty policy for a nil hook.
func TestStatusCmd_FoundEnvelope_GenericCore(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name       string
		hook       func(row string) string
		wantPolicy string
	}{
		{"HookFilled", func(row string) string { return "reinvoke" }, "reinvoke"},
		{"NilHook", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := seededStatusSpec(t, Hooks{InterruptPolicyFor: tt.hook})
			const wantPauseReason = "pause requested by operator"
			if err := state.UpdateJSON(spec.StatusPath, spec.StatusLockPath, func(cur shedengine.Status, found bool) (shedengine.Status, error) {
				cur.PauseReason = wantPauseReason
				return cur, nil
			}); err != nil {
				t.Fatalf("record pause reason: %v", err)
			}
			env, code := execEnvelope(t, statusCmd(statusTexts(), spec), nil)
			if code != 0 {
				t.Fatalf("exit code = %d; want 0", code)
			}
			if env["pause_reason"] != wantPauseReason {
				t.Errorf("pause_reason = %v; want %q", env["pause_reason"], wantPauseReason)
			}
			if env["history_length"] != float64(2) {
				t.Errorf("history_length = %v; want 2", env["history_length"])
			}
			if gaps, ok := env["idle_gaps"].([]any); !ok || len(gaps) != 0 {
				t.Errorf("idle_gaps = %v; want an empty list for entries with no times", env["idle_gaps"])
			}
			if env["interrupt_policy"] != tt.wantPolicy {
				t.Errorf("interrupt_policy = %v; want %q", env["interrupt_policy"], tt.wantPolicy)
			}
			if _, ok := env["trace_dir"]; !ok {
				t.Errorf("envelope missing trace_dir: %v", env)
			}
			if v, ok := env["last_step"]; !ok || v != nil {
				t.Errorf("last_step = %v (present %v); want present and null with no StepsDir", v, ok)
			}
			if env["hand_back"] != false {
				t.Errorf("hand_back = %v; want false with no check told", env["hand_back"])
			}
			if env["restep_hold"] != false {
				t.Errorf("restep_hold = %v; want false with no check told", env["restep_hold"])
			}
		})
	}

	landingStopError := "landing stop: the fixer spent every attempt of Finalize and the landing gate still fails"
	handBackCheck := func(producer, reason string) bool {
		return producer == "Finalize" && strings.HasPrefix(reason, "landing stop: ")
	}
	handBackTests := []struct {
		name     string
		producer string
		state    shedengine.State
		check    func(producer, reason string) bool
		want     bool
	}{
		{"BlockedFinalizeLandingStop", "Finalize", shedengine.StateBlocked, handBackCheck, true},
		{"BlockedWebsterLandingStop", "Webster", shedengine.StateBlocked, handBackCheck, false},
		{"NoCheckTold", "Finalize", shedengine.StateBlocked, nil, false},
	}
	for _, tt := range handBackTests {
		t.Run("HandBack_"+tt.name, func(t *testing.T) {
			spec := seededStatusSpec(t, Hooks{})
			spec.HandBack = tt.check
			if err := state.UpdateJSON(spec.StatusPath, spec.StatusLockPath, func(cur shedengine.Status, found bool) (shedengine.Status, error) {
				cur.CurrentProducer, cur.State, cur.Error = tt.producer, tt.state, landingStopError
				return cur, nil
			}); err != nil {
				t.Fatalf("record the halt: %v", err)
			}
			env, code := execEnvelope(t, statusCmd(statusTexts(), spec), nil)
			if code != 0 || env["hand_back"] != tt.want {
				t.Errorf("status = exit %d, hand_back %v; want exit 0, hand_back %v", code, env["hand_back"], tt.want)
			}
		})
	}

	restepHoldCheck := func(producer, reason string) bool {
		return producer == "Finalize" && strings.HasPrefix(reason, "escalate: ")
	}
	restepHoldTests := []struct {
		name  string
		state shedengine.State
		check func(producer, reason string) bool
		want  bool
	}{
		{"BlockedFinalizeEscalate", shedengine.StateBlocked, restepHoldCheck, true},
		{"NoCheckTold", shedengine.StateBlocked, nil, false},
		{"FailedFinalize", shedengine.StateFailed, restepHoldCheck, false},
	}
	for _, tt := range restepHoldTests {
		t.Run("RestepHold_"+tt.name, func(t *testing.T) {
			spec := seededStatusSpec(t, Hooks{})
			spec.RestepHold = tt.check
			if err := state.UpdateJSON(spec.StatusPath, spec.StatusLockPath, func(cur shedengine.Status, found bool) (shedengine.Status, error) {
				cur.CurrentProducer, cur.State, cur.Error = "Finalize", tt.state, "escalate: the fixer needs a decision"
				return cur, nil
			}); err != nil {
				t.Fatalf("record the halt: %v", err)
			}
			env, code := execEnvelope(t, statusCmd(statusTexts(), spec), nil)
			if code != 0 || env["restep_hold"] != tt.want {
				t.Errorf("status = exit %d, restep_hold %v; want exit 0, restep_hold %v", code, env["restep_hold"], tt.want)
			}
		})
	}
}

// TestStatusCmd_WaitingNote_RunningOnly asserts the envelope carries waiting only for a running state with a non-empty note,
// and that the hook never runs against a settled run.
func TestStatusCmd_WaitingNote_RunningOnly(t *testing.T) {
	tiergate.Require(t, 0)
	calls := 0
	gotProducer := ""
	note := "the parent's review"
	hook := func(st shedengine.Status) (WaitNote, error) {
		calls++
		gotProducer = st.CurrentProducer
		return WaitNote{Text: note, Steady: "steady form of " + note}, nil
	}

	t.Run("running with a note", func(t *testing.T) {
		spec := seededStatusSpec(t, Hooks{Waiting: hook})
		env, code := execEnvelope(t, statusCmd(statusTexts(), spec), nil)
		if code != 0 || env["waiting"] != note {
			t.Errorf("waiting = %v (exit %d); want %q", env["waiting"], code, note)
		}
		if gotProducer != "Only" {
			t.Errorf("hook received producer %q; want the status file's %q", gotProducer, "Only")
		}
	})

	t.Run("running with an empty note", func(t *testing.T) {
		note = ""
		defer func() { note = "the parent's review" }()
		spec := seededStatusSpec(t, Hooks{Waiting: hook})
		env, _ := execEnvelope(t, statusCmd(statusTexts(), spec), nil)
		if _, ok := env["waiting"]; ok {
			t.Errorf("envelope carries waiting for an empty note: %v", env)
		}
	})

	t.Run("not running skips the hook", func(t *testing.T) {
		spec := seededStatusSpec(t, Hooks{Waiting: hook})
		st, _, err := state.ReadJSON[shedengine.Status](spec.StatusPath, spec.StatusLockPath)
		if err != nil {
			t.Fatalf("read status: %v", err)
		}
		st.State = shedengine.StateDone
		if err := state.WriteJSON(spec.StatusPath, spec.StatusLockPath, st); err != nil {
			t.Fatalf("write status: %v", err)
		}
		before := calls
		env, _ := execEnvelope(t, statusCmd(statusTexts(), spec), nil)
		if _, ok := env["waiting"]; ok || calls != before {
			t.Errorf("done state: waiting key present = %v, hook calls = %d; want none", ok, calls-before)
		}
	})
}

// TestStatusWatchLine_AppendsWaitingNote asserts the polled watch line gains the note's text while it is non-empty, so the line changes when the wait starts or ends.
// It also asserts the line's change key carries the note's steady form in its place, and that both survive a hook error.
func TestStatusWatchLine_AppendsWaitingNote(t *testing.T) {
	tiergate.Require(t, 0)
	note := WaitNote{Text: "verify running 6s", Steady: "verify running <elapsed>"}
	var hookErr error
	spec := seededStatusSpec(t, Hooks{Waiting: func(shedengine.Status) (WaitNote, error) { return note, hookErr }})
	spec.StatusLabel = "loom"

	with, withKey := statusWatchLine(spec)
	if !strings.HasSuffix(with, " | waiting "+note.Text) {
		t.Errorf("line = %q; want a trailing waiting note %q", with, note.Text)
	}
	if want := strings.TrimSuffix(with, note.Text) + note.Steady; withKey != want {
		t.Errorf("key = %q; want %q", withKey, want)
	}
	note = WaitNote{}
	without, withoutKey := statusWatchLine(spec)
	if strings.Contains(without, "waiting") || !strings.HasPrefix(without, "loom running") || with == without {
		t.Errorf("line without a note = %q (with: %q)", without, with)
	}
	if withoutKey != without {
		t.Errorf("key without a note = %q; want the line %q", withoutKey, without)
	}
	note, hookErr = WaitNote{Text: "x", Steady: "x"}, errors.New("boom")
	if got, gotKey := statusWatchLine(spec); got != without || gotKey != without {
		t.Errorf("line, key on hook error = %q, %q; want %q for both", got, gotKey, without)
	}

	absentDir := t.TempDir()
	unreadable := &Spec{StatusPath: filepath.Join(absentDir, "absent.json"), StatusLockPath: filepath.Join(absentDir, "status.lock"), StatusLabel: "loom"}
	if got, gotKey := statusWatchLine(unreadable); got != UnavailableLine("loom") || gotKey != got {
		t.Errorf("line, key for an unreadable status file = %q, %q; want %q for both", got, gotKey, UnavailableLine("loom"))
	}
}
