package orchengine

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// testPaths returns Paths whose Dir is a not yet created directory inside a new temporary directory.
func testPaths(t *testing.T) Paths {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "orch")
	return Paths{
		Dir:              dir,
		StatePath:        filepath.Join(dir, "state.json"),
		StateLockPath:    filepath.Join(dir, "state.json.lock"),
		WatchLockPath:    filepath.Join(dir, "watch.lock"),
		StartLockPath:    filepath.Join(dir, "start.lock"),
		CycleRequestPath: filepath.Join(dir, "cycle-request"),
		ResumeMarkPath:   filepath.Join(dir, "resume-mark"),
		HandoffsDir:      filepath.Join(dir, "handoffs"),
		WatchLogPath:     filepath.Join(dir, "watch.log"),
		RolePath:         filepath.Join(dir, "role.md"),
		NoteTemplatePath: filepath.Join(dir, "note-template.md"),
	}
}

//testtiming:keep pins the full-field save and load round trip and the idle state of an absent file, which its covering test does not assert
func TestSaveLoadState_RoundTrip(t *testing.T) {
	tiergate.Require(t, 0)
	p := testPaths(t)
	absent, err := LoadState(p)
	if err != nil {
		t.Fatalf("LoadState of an absent file: %v", err)
	}
	if absent.Phase != PhaseIdle {
		t.Errorf("absent Phase = %q, want idle", absent.Phase)
	}
	want := State{
		Strand:              "g1",
		Phase:               PhaseResuming,
		PhaseEnteredAt:      time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		PhaseEventsOffset:   11,
		PhaseInjected:       true,
		PendingHandoff:      "h.md",
		PendingResume:       "resume",
		LastHandoff:         "prev.md",
		LastInjectionOffset: 22,
		LastContextTokens:   333,
		LastContextKnown:    true,
		CycleCount:          4,
		LastAbortReason:     "why",
		WatcherExit:         "bye",
		CycleTrigger:        TriggerSoft,
		LastDeferral:        time.Date(2026, 1, 2, 3, 5, 6, 0, time.UTC),
		CycleMode:           CycleCompact,
		CycleRequestedAt:    time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC),
		ReloadStep:          ReloadStepRetry,
		ReloadRetry:         []string{"ly:board"},
		Pending:             &PendingStep{Command: "load-skills", Argument: "ly:board", PersistedAt: time.Date(2026, 1, 2, 3, 4, 6, 0, time.UTC), ID: 7},
		RequestID:           8,
		Stuck:               "creel is down",
		StuckByCreel:        true,
	}
	if err := SaveState(p, want); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	got, err := LoadState(p)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if !got.PhaseEnteredAt.Equal(want.PhaseEnteredAt) {
		t.Errorf("PhaseEnteredAt = %v, want %v", got.PhaseEnteredAt, want.PhaseEnteredAt)
	}
	if !got.LastDeferral.Equal(want.LastDeferral) {
		t.Errorf("LastDeferral = %v, want %v", got.LastDeferral, want.LastDeferral)
	}
	if !got.CycleRequestedAt.Equal(want.CycleRequestedAt) {
		t.Errorf("CycleRequestedAt = %v, want %v", got.CycleRequestedAt, want.CycleRequestedAt)
	}
	if got.Pending == nil || !got.Pending.PersistedAt.Equal(want.Pending.PersistedAt) {
		t.Fatalf("Pending = %+v, want %+v", got.Pending, want.Pending)
	}
	got.PhaseEnteredAt, got.LastDeferral, got.CycleRequestedAt = want.PhaseEnteredAt, want.LastDeferral, want.CycleRequestedAt
	got.Pending.PersistedAt = want.Pending.PersistedAt
	if !reflect.DeepEqual(got, want) {
		t.Errorf("round trip = %+v, want %+v", got, want)
	}
}

func TestPeekState(t *testing.T) {
	tiergate.Require(t, 0)
	p := testPaths(t)

	_, found, err := PeekState(p)
	if err != nil || found {
		t.Fatalf("PeekState of an absent file = found %v, err %v; want false, nil", found, err)
	}
	for _, path := range []string{p.Dir, p.StateLockPath} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("PeekState of an absent file left %s behind (stat err %v)", path, err)
		}
	}

	want := State{
		Strand:            "g1",
		Phase:             PhaseCompacting,
		LastContextTokens: 212500,
		LastContextKnown:  true,
		CycleCount:        3,
		WatcherExit:       "bye",
	}
	if err := SaveState(p, want); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	if err := os.Remove(p.StateLockPath); err != nil {
		t.Fatalf("remove the state lock: %v", err)
	}
	got, found, err := PeekState(p)
	if err != nil || !found {
		t.Fatalf("PeekState = found %v, err %v; want true, nil", found, err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("PeekState = %+v, want %+v", got, want)
	}
	if _, err := os.Stat(p.StateLockPath); !os.IsNotExist(err) {
		t.Errorf("PeekState created the state lock (stat err %v)", err)
	}

	saved, err := os.ReadFile(p.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	withFutureKey := strings.Replace(string(saved), "{", `{"future_key":1,`, 1)
	if err := os.WriteFile(p.StatePath, []byte(withFutureKey), 0o644); err != nil {
		t.Fatal(err)
	}
	got, found, err = PeekState(p)
	if err != nil || !found || !reflect.DeepEqual(got, want) {
		t.Errorf("PeekState with an unknown key = %+v, found %v, err %v; want %+v, true, nil", got, found, err, want)
	}

	if err := os.WriteFile(p.StatePath, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := PeekState(p); err == nil {
		t.Error("PeekState of undecodable JSON returned no error")
	}

	if err := os.Remove(p.StatePath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(p.StatePath, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := PeekState(p); err == nil {
		t.Error("PeekState of a directory returned no error")
	}
}

//testtiming:keep pins the write, probe and clear round trip of the cycle request marker, which its covering test does not assert
func TestCycleRequest_WriteProbeClear(t *testing.T) {
	tiergate.Require(t, 0)
	p := testPaths(t)
	if withdrawn, err := WithdrawCycleRequest(p); err != nil || withdrawn {
		t.Fatalf("withdraw absent = %v, %v; want false and no error", withdrawn, err)
	}
	if _, ok, err := CycleRequested(p); err != nil || ok {
		t.Fatalf("CycleRequested before = %v, %v", ok, err)
	}
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := RequestCycle(p, CycleCompact, at); err != nil {
		t.Fatalf("RequestCycle: %v", err)
	}
	req, ok, err := CycleRequested(p)
	if err != nil || !ok {
		t.Fatalf("CycleRequested after = %v, %v", ok, err)
	}
	if req.Mode != CycleCompact || !req.RequestedAt.Equal(at) {
		t.Errorf("request = %+v, want mode %q at %v", req, CycleCompact, at)
	}
	if withdrawn, err := WithdrawCycleRequest(p); err != nil || !withdrawn {
		t.Fatalf("WithdrawCycleRequest with a marker = %v, %v; want true and no error", withdrawn, err)
	}
	if _, ok, _ := CycleRequested(p); ok {
		t.Error("request still present after withdraw")
	}

	removeIf := []struct {
		name        string
		written     *CycleRequest
		asked       CycleRequest
		wantRemoved bool
	}{
		{"MatchingRequestIsRemoved", &CycleRequest{Mode: CycleCompact, RequestedAt: at}, CycleRequest{Mode: CycleCompact, RequestedAt: at}, true},
		{"OtherRequestedAtIsLeft", &CycleRequest{Mode: CycleCompact, RequestedAt: at.Add(time.Second)}, CycleRequest{Mode: CycleCompact, RequestedAt: at}, false},
		{"OtherModeIsLeft", &CycleRequest{Mode: CycleClear, RequestedAt: at}, CycleRequest{Mode: CycleCompact, RequestedAt: at}, false},
		{"AbsentMarkerAnswersFalse", nil, CycleRequest{Mode: CycleCompact, RequestedAt: at}, false},
	}
	for _, tt := range removeIf {
		t.Run(tt.name, func(t *testing.T) {
			q := testPaths(t)
			if tt.written != nil {
				if err := RequestCycle(q, tt.written.Mode, tt.written.RequestedAt); err != nil {
					t.Fatalf("RequestCycle: %v", err)
				}
			}
			removed, err := RemoveCycleRequestIf(q, tt.asked)
			if err != nil || removed != tt.wantRemoved {
				t.Fatalf("RemoveCycleRequestIf = %v, %v; want %v and no error", removed, err, tt.wantRemoved)
			}
			_, pending, _ := CycleRequested(q)
			if wantPending := tt.written != nil && !tt.wantRemoved; pending != wantPending {
				t.Errorf("marker pending after = %v, want %v", pending, wantPending)
			}
		})
	}

	q := testPaths(t)
	if err := RequestCycle(q, CycleCompact, at); err != nil {
		t.Fatalf("RequestCycle: %v", err)
	}
	// JSON holds no year past 9999, so the write of this state fails.
	unwritable := State{Phase: PhaseHandoffRequested, CycleTrigger: TriggerRequested, PhaseEnteredAt: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}
	if err := saveCycleStart(q, unwritable, req, true); err == nil {
		t.Fatal("saveCycleStart of a state that cannot be written = nil; want the write error")
	}
	if kept, pending, err := CycleRequested(q); err != nil || !pending || !kept.RequestedAt.Equal(at) {
		t.Errorf("CycleRequested after the failed write = %+v, %v, %v; want the request still pending", kept, pending, err)
	}
}

func TestResumeMark_WriteReadClear(t *testing.T) {
	tiergate.Require(t, 0)
	p := testPaths(t)
	if _, found, err := ReadResumeMark(p); err != nil || found {
		t.Fatalf("ReadResumeMark before = %v, %v; want none", found, err)
	}
	if err := ClearResumeMark(p); err != nil {
		t.Fatalf("clear absent: %v", err)
	}
	want := ResumeMark{At: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), Text: "read the role"}
	if err := WriteResumeMark(p, want); err != nil {
		t.Fatalf("WriteResumeMark: %v", err)
	}
	got, found, err := ReadResumeMark(p)
	if err != nil || !found || !got.At.Equal(want.At) || got.Text != want.Text {
		t.Fatalf("ReadResumeMark = %+v, %v, %v; want %+v", got, found, err, want)
	}
	if err := ClearResumeMark(p); err != nil {
		t.Fatalf("ClearResumeMark: %v", err)
	}
	if _, found, _ := ReadResumeMark(p); found {
		t.Error("mark still present after clear")
	}
}

func TestCycleRequested_UnparseableMarkerIsPendingWithZeroRequest(t *testing.T) {
	tiergate.Require(t, 0)
	for name, content := range map[string]string{"legacy": "cycle\n", "garbage": "{", "unknown mode": `{"mode":"nap","requested_at":"2026-01-02T03:04:05Z"}`} {
		t.Run(name, func(t *testing.T) {
			p := testPaths(t)
			if err := os.MkdirAll(p.Dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p.CycleRequestPath, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			req, ok, err := CycleRequested(p)
			if err != nil || !ok || req != (CycleRequest{}) {
				t.Errorf("CycleRequested = %+v, %v, %v; want a pending zero request", req, ok, err)
			}
		})
	}
}

//testtiming:keep pins that handoff paths are distinct and sit directly under the handoffs directory, which its covering test does not assert
func TestNewHandoffPath_DistinctUnderHandoffsDir(t *testing.T) {
	tiergate.Require(t, 0)
	p := testPaths(t)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	a := NewHandoffPath(p, now)
	b := NewHandoffPath(p, now.Add(time.Second))
	if a == b {
		t.Errorf("paths equal: %s", a)
	}
	for _, x := range []string{a, b} {
		if filepath.Dir(x) != p.HandoffsDir {
			t.Errorf("%s not directly under %s", x, p.HandoffsDir)
		}
	}
}

func TestResetForFreshLaunch(t *testing.T) {
	tiergate.Require(t, 0)
	deferred := time.Date(2026, 1, 2, 3, 5, 6, 0, time.UTC)
	launched := time.Date(2026, 1, 2, 3, 6, 7, 0, time.UTC)
	t.Run("idle", func(t *testing.T) {
		in := State{Phase: PhaseIdle, LastHandoff: "h", PhaseEventsOffset: 5, LastInjectionOffset: 6, CycleCount: 2, LastContextTokens: 9, LastContextKnown: true, ReloadStep: ReloadStepRetry, ReloadTypedAt: deferred, ReloadRetry: []string{"ly:board"}, RequestReadAt: deferred, UsageLimitAt: deferred, UsageLimitResetsAt: deferred, UsageLimitWakeAt: deferred, RoleRereadOwed: true, RoleRereadOnLaunch: true, ExitRelaunch: true, LimitSwitched: true}
		got := ResetForFreshLaunch(in, "g2", launched)
		if got.LimitSwitched {
			t.Error("LimitSwitched = true, want the new session's limit switched anew")
		}
		if !got.RoleRereadOwed || got.RoleRereadOnLaunch {
			t.Errorf("RoleRereadOwed = %v, RoleRereadOnLaunch = %v, want true and false", got.RoleRereadOwed, got.RoleRereadOnLaunch)
		}
		if !got.RequestReadAt.IsZero() {
			t.Errorf("RequestReadAt = %v, want cleared", got.RequestReadAt)
		}
		if !got.CompactionBaseline.Equal(launched) {
			t.Errorf("CompactionBaseline = %v, want the launch time %v", got.CompactionBaseline, launched)
		}
		if got.ReloadStep != ReloadStepSkills || !got.ReloadTypedAt.IsZero() || got.ReloadRetry != nil {
			t.Errorf("reload step = %d at %v retrying %v, want cleared", got.ReloadStep, got.ReloadTypedAt, got.ReloadRetry)
		}
		if got.LastAbortReason != "" {
			t.Errorf("LastAbortReason = %q, want empty", got.LastAbortReason)
		}
		if !got.UsageLimitAt.IsZero() || !got.UsageLimitResetsAt.IsZero() || !got.UsageLimitWakeAt.IsZero() {
			t.Errorf("usage limit = %v/%v/%v, want cleared", got.UsageLimitAt, got.UsageLimitResetsAt, got.UsageLimitWakeAt)
		}
		if got.Strand != "g2" || got.Phase != PhaseIdle {
			t.Errorf("Strand/Phase = %q/%q", got.Strand, got.Phase)
		}
		if got.PhaseEventsOffset != 0 || got.LastInjectionOffset != 0 {
			t.Errorf("offsets not zeroed: %+v", got)
		}
		if got.LastHandoff != "h" || got.CycleCount != 2 || !got.ExitRelaunch {
			t.Errorf("survivors lost: %+v", got)
		}
		if got.LastContextTokens != 0 || got.LastContextKnown {
			t.Errorf("reading = %d known=%v, want unknown", got.LastContextTokens, got.LastContextKnown)
		}
	})
	t.Run("non-idle", func(t *testing.T) {
		in := State{CycleTrigger: TriggerSoft, LastDeferral: deferred, Phase: PhaseClearing, PhaseInjected: true, PendingHandoff: "p", PendingResume: "r", WatcherExit: "x", LastHandoff: "h", PhaseEventsOffset: 5, LastInjectionOffset: 6, Pending: &PendingStep{Command: "clear", ID: 3}, RequestID: 2, RequestReadAt: deferred, Stuck: "creel is down", StuckByCreel: true, FreshLaunchFailure: "withdraw after the fresh launch: boom", PointerMarkSince: deferred}
		got := ResetForFreshLaunch(in, "g2", launched)
		if !strings.Contains(got.LastAbortReason, string(PhaseClearing)) {
			t.Errorf("LastAbortReason = %q, want it to name clearing", got.LastAbortReason)
		}
		if got.Phase != PhaseIdle || got.PhaseInjected || got.PendingHandoff != "" || got.PendingResume != "" || got.WatcherExit != "" {
			t.Errorf("not cleared: %+v", got)
		}
		if got.Pending != nil || got.RequestID != 0 || !got.RequestReadAt.IsZero() || got.Stuck != "" || got.StuckByCreel || got.FreshLaunchFailure != "" {
			t.Errorf("pending step, request id, request read, stuck or fresh-launch failure not cleared: %+v", got)
		}
		if !got.PointerMarkSince.IsZero() {
			t.Errorf("PointerMarkSince = %v, want cleared", got.PointerMarkSince)
		}
		if got.PhaseEventsOffset != 0 || got.LastInjectionOffset != 0 {
			t.Errorf("offsets not zeroed: %+v", got)
		}
		if got.LastHandoff != "h" {
			t.Errorf("LastHandoff = %q", got.LastHandoff)
		}
		if got.CycleTrigger != TriggerSoft || !got.LastDeferral.Equal(deferred) {
			t.Errorf("CycleTrigger/LastDeferral = %q/%v, want them kept", got.CycleTrigger, got.LastDeferral)
		}
	})
}
