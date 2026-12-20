package shedengine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func gotoRequest(shed *Shed, target string) GotoRequest {
	return GotoRequest{
		StatusPath:     shed.StatusPath,
		LockPath:       shed.LockPath,
		StatusLockPath: shed.StatusLockPath,
		Producers:      shed.Producers,
		Target:         target,
	}
}

//testtiming:keep pins that goto clears Error, Transient and PauseRequested and records the goto history entry and activity, which its covering tests do not
func TestGoto_MovesBlockedRunToTarget(t *testing.T) {
	tiergate.Require(t, 0)
	shed, _, _ := gotoShed(t)
	shed.Producers[0].Block = "Outer"
	seed := commonSeed("B")
	seed.State = StateBlocked
	seed.Error = "stuck on B"
	seed.Transient = "network"
	seed.PauseRequested = true
	seed.PauseBefore = "B"
	seed.PauseAfter = "A"
	seed.PendingBy = "driver"
	seed.EnteredRow = "B"
	seed.PauseRequestedBy = "orch"
	seed.PauseBeforeBy = "orch"
	seed.PauseAfterBy = "orch"
	seedStatus(t, shed.StatusPath, shed.StatusLockPath, seed)

	req := gotoRequest(shed, "A")
	req.By = "orch"
	returned, err := Goto(req)
	if err != nil {
		t.Fatalf("Goto(...) = _, %v; want nil error", err)
	}

	got := readStatus(t, shed.StatusPath, shed.StatusLockPath)
	if !reflect.DeepEqual(returned, got) {
		t.Errorf("returned Status = %+v; want the written file %+v", returned, got)
	}
	if got.CurrentProducer != "A" || got.State != StatePaused || got.EnteredRow != "A" {
		t.Errorf("CurrentProducer, State, EnteredRow = %q, %q, %q; want A, paused, A", got.CurrentProducer, got.State, got.EnteredRow)
	}
	if got.Error != "" || got.Transient != "" || got.PauseRequested || got.PauseBefore != "" || got.PauseAfter != "" {
		t.Errorf("Error, Transient, PauseRequested, PauseBefore, PauseAfter = %q, %q, %v, %q, %q; want all cleared", got.Error, got.Transient, got.PauseRequested, got.PauseBefore, got.PauseAfter)
	}
	if len(got.History) != 1 || got.History[0].Producer != "A" || got.History[0].Outcome != OutcomeGoto || got.History[0].Block != "Outer" {
		t.Fatalf("History = %+v; want one goto entry for A carrying block Outer", got.History)
	}
	assertRFC3339UTC(t, got.History[0].At)
	if got.Activity.Now != "A" || got.Activity.Last != "A → goto" {
		t.Errorf("Activity = %+v; want Now A, Last %q", got.Activity, "A → goto")
	}
	if got.History[0].By != "orch" || got.PendingBy != "" {
		t.Errorf("History[0].By, PendingBy = %q, %q; want orch, empty", got.History[0].By, got.PendingBy)
	}
	if got.PauseReason != "goto to A by orch" {
		t.Errorf("PauseReason = %q; want %q", got.PauseReason, "goto to A by orch")
	}
	if got.PauseRequestedBy != "" || got.PauseBeforeBy != "" || got.PauseAfterBy != "" {
		t.Errorf("PauseRequestedBy, PauseBeforeBy, PauseAfterBy = %q, %q, %q; want all cleared", got.PauseRequestedBy, got.PauseBeforeBy, got.PauseAfterBy)
	}

	t.Run("EmptyByWritesNoKey", func(t *testing.T) {
		shed, _, _ := gotoShed(t)
		seedStatus(t, shed.StatusPath, shed.StatusLockPath, *seedWith(StateBlocked, "B"))
		written, err := Goto(gotoRequest(shed, "A"))
		if err != nil {
			t.Fatalf("Goto(...) = _, %v; want nil error", err)
		}
		if written.PauseReason != "goto to A" {
			t.Errorf("PauseReason = %q; want %q", written.PauseReason, "goto to A")
		}
		data, err := json.Marshal(written.History[0])
		if err != nil {
			t.Fatalf("json.Marshal(entry) = %v", err)
		}
		if strings.Contains(string(data), `"by"`) {
			t.Errorf("goto entry = %s; want no by key", data)
		}
	})
}

func TestGoto_RunLockHeldRefusesAndLeavesFile(t *testing.T) {
	tiergate.Require(t, 0)
	shed, _, _ := gotoShed(t)
	seed := commonSeed("B")
	seed.State = StateBlocked
	seedStatus(t, shed.StatusPath, shed.StatusLockPath, seed)
	before := readStatus(t, shed.StatusPath, shed.StatusLockPath)

	// The lock parent is normally made by Goto itself, so make it here before holding the lock.
	if _, err := Goto(gotoRequest(shed, "nope")); err == nil {
		t.Fatal("Goto with an unknown target succeeded; want error")
	}
	held, locked, err := lock.TryAcquireWriteLock(shed.LockPath)
	if err != nil || !locked {
		t.Fatalf("TryAcquireWriteLock = _, %v, %v; want acquired", locked, err)
	}
	defer held.Release()

	_, err = Goto(gotoRequest(shed, "A"))
	if !errors.Is(err, ErrShedBusy) {
		t.Fatalf("Goto(...) error = %v; want ErrShedBusy", err)
	}
	for _, want := range []string{`"lym shed pause --after <current_producer>"`, "lym shed status"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q", err, want)
		}
	}
	req := gotoRequest(shed, "A")
	req.RunID = "some-slug"
	if _, err := Goto(req); err == nil || !strings.Contains(err.Error(), `"lym shed pause some-slug --after <current_producer>"`) || !strings.Contains(err.Error(), `"lym shed status some-slug"`) {
		t.Errorf("Goto(...) told RunID error = %v; want the pause and status verbs addressing some-slug", err)
	}
	req.PauseWayForward = "lym batten pause some-slug"
	if _, err := Goto(req); err == nil || !strings.Contains(err.Error(), `"lym batten pause some-slug"`) || strings.Contains(err.Error(), "lym shed pause") {
		t.Errorf("Goto(...) told PauseWayForward error = %v; want the told command in place of the shed default", err)
	}
	if after := readStatus(t, shed.StatusPath, shed.StatusLockPath); !reflect.DeepEqual(before, after) {
		t.Errorf("status file changed on a busy refusal: %+v -> %+v", before, after)
	}
}

// TestGoto_RefusalNamesWayForward pins that a refused goto names its way forward and leaves the status file untouched, and that taking the way forward (where one exists) moves the run.
func TestGoto_RefusalNamesWayForward(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		state   State
		target  string
		wantMsg string
		// recoverTo is the target a goto takes after the refusal; empty when the refusal is terminal.
		recoverTo string
	}{
		{"unknown target lists valid names in list order", StateBlocked, "Z", "way forward: re-run goto with --to naming one of: A, B", "A"},
		{"done run names seeding a new run", StateDone, "A", "seed a new run", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shed, _, _ := gotoShed(t)
			seed := commonSeed("B")
			seed.State = tt.state
			seedStatus(t, shed.StatusPath, shed.StatusLockPath, seed)
			before := readStatus(t, shed.StatusPath, shed.StatusLockPath)

			_, err := Goto(gotoRequest(shed, tt.target))
			if err == nil {
				t.Fatal("Goto(...) = nil error; want a refusal")
			}
			if !strings.Contains(err.Error(), tt.wantMsg) {
				t.Errorf("error %q does not contain %q", err, tt.wantMsg)
			}
			if after := readStatus(t, shed.StatusPath, shed.StatusLockPath); !reflect.DeepEqual(before, after) {
				t.Errorf("status file changed on a refusal")
			}
			if tt.recoverTo != "" {
				if _, err := Goto(gotoRequest(shed, tt.recoverTo)); err != nil {
					t.Errorf("Goto to a listed name = %v; want nil", err)
				}
			}
		})
	}
}

// TestGoto_MissingStatusFileWayForward pins that goto over a missing status file names seeding the run (a told clause replaces the generic seed advice), after which goto moves the seeded run.
func TestGoto_MissingStatusFileWayForward(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name       string
		told       string
		wantMsg    string
		wantAbsent string
	}{
		{"generic seed advice", "", missingStatusWayForward, ""},
		{"told clause replaces the seed advice", "way forward: told clause", "way forward: told clause", "lym shed seed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shed, _, _ := gotoShed(t)
			req := gotoRequest(shed, "A")
			req.MissingStatusWayForward = tt.told

			_, err := Goto(req)
			if err == nil {
				t.Fatal("Goto(...) over a missing status file = nil error; want a refusal")
			}
			if !strings.Contains(err.Error(), tt.wantMsg) {
				t.Errorf("error %q does not name %q", err, tt.wantMsg)
			}
			if tt.wantAbsent != "" && strings.Contains(err.Error(), tt.wantAbsent) {
				t.Errorf("error %q names %q; want the told clause instead", err, tt.wantAbsent)
			}

			seed := commonSeed("B")
			seed.State = StateBlocked
			seedStatus(t, shed.StatusPath, shed.StatusLockPath, seed)
			if _, err := Goto(gotoRequest(shed, "A")); err != nil {
				t.Errorf("Goto(...) once the run is seeded = %v; want nil", err)
			}
		})
	}
}

func TestStep_UnknownCurrentProducerNamesGoto(t *testing.T) {
	tiergate.Require(t, 0)
	shed, a, b := gotoShed(t)
	seed := commonSeed("Renamed")
	seed.State = StateBlocked
	seedStatus(t, shed.StatusPath, shed.StatusLockPath, seed)
	before := readStatus(t, shed.StatusPath, shed.StatusLockPath)

	_, err := shed.Step(context.Background())
	if err == nil {
		t.Fatal("Step(...) = nil error; want a refusal")
	}
	for _, want := range []string{"lym shed goto", "A, B"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not contain %q", err, want)
		}
	}
	if after := readStatus(t, shed.StatusPath, shed.StatusLockPath); !reflect.DeepEqual(before, after) {
		t.Errorf("status file changed on a lookup refusal")
	}

	got, err := Goto(gotoRequest(shed, "A"))
	if err != nil {
		t.Fatalf("Goto(...) = _, %v; want nil error", err)
	}
	if got.CurrentProducer != "A" || got.State != StatePaused {
		t.Errorf("CurrentProducer, State = %q, %q; want A, paused", got.CurrentProducer, got.State)
	}
	if _, err := shed.Step(context.Background()); err != nil {
		t.Fatalf("Step after goto = _, %v; want nil error", err)
	}
	if a.calls != 1 || b.calls != 0 {
		t.Errorf("calls A, B = %d, %d; want 1, 0", a.calls, b.calls)
	}
}

// TestStep_BudgetHaltResumeGrantsOneBudget pins the budget halt's reason and way forward, that a resume bounces once more before halting again,
// and that a goto onto the halted run grants no budget.
func TestStep_BudgetHaltResumeGrantsOneBudget(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	reasonTests := []struct {
		name         string
		configure    func(*Shed)
		wantContains string
	}{
		{"fallback names the run verb", func(*Shed) {}, `"lym shed run" resumes the row`},
		{"told run-id is addressed", func(s *Shed) { s.RunID = "some-slug" }, `"lym shed run some-slug" resumes the row`},
		{"told clause replaces the fallback", func(s *Shed) { s.BudgetWayForward = "told resume clause" }, "way forward: told resume clause"},
	}
	for _, tt := range reasonTests {
		t.Run("Reason_"+tt.name, func(t *testing.T) {
			t.Parallel()
			_, statusPath, statusLockPath := haltOnBudget(t, tt.configure)
			got := readStatus(t, statusPath, statusLockPath)
			if !strings.HasPrefix(got.Error, ReasonBounceBudgetExhausted) || !strings.Contains(got.Error, tt.wantContains) {
				t.Errorf("persisted Error = %q; want the budget prefix and %q", got.Error, tt.wantContains)
			}
			if strings.Contains(got.Error, "goto") {
				t.Errorf("persisted Error = %q; want no goto named", got.Error)
			}
			if len(got.History) == 0 || !got.History[len(got.History)-1].BudgetCapped {
				t.Errorf("History = %+v; want the halting entry marked budget_capped", got.History)
			}
		})
	}

	t.Run("ResumeBouncesOnceThenHaltsAgain", func(t *testing.T) {
		t.Parallel()
		shed, _, _ := haltOnBudget(t, func(*Shed) {})
		res, err := shed.Step(context.Background())
		if err != nil {
			t.Fatalf("Step after halt = _, %v; want nil", err)
		}
		if res.State != StateRunning || res.Next != "Wait" {
			t.Fatalf("Step after halt State/Next = %q/%q; want a bounce, running/Wait", res.State, res.Next)
		}
		if res, err = shed.Step(context.Background()); err != nil || res.State != StateBlocked {
			t.Errorf("next Step = %q, %v; want blocked again", res.State, err)
		}
	})

	t.Run("GotoGrantsNoBudget", func(t *testing.T) {
		t.Parallel()
		shed, _, _ := haltOnBudget(t, func(*Shed) {})
		if _, err := Goto(gotoRequest(shed, "Wait")); err != nil {
			t.Fatalf("Goto(...) = _, %v; want nil error", err)
		}
		res, err := shed.Step(context.Background())
		if err != nil {
			t.Fatalf("Step after goto = _, %v; want nil", err)
		}
		if res.State != StateBlocked {
			t.Errorf("Step after goto State = %q; want blocked at once", res.State)
		}
	})
}

func assertGotoRefused(t *testing.T, shed *Shed, target string) error {
	t.Helper()
	before := readStatus(t, shed.StatusPath, shed.StatusLockPath)
	_, err := Goto(gotoRequest(shed, target))
	if err == nil {
		t.Fatalf("Goto --to %s succeeded; want a refusal", target)
	}
	if after := readStatus(t, shed.StatusPath, shed.StatusLockPath); !reflect.DeepEqual(before, after) {
		t.Errorf("status file changed on a refusal of --to %s", target)
	}
	return err
}

// TestGoto_Guard pins that a told guard refuses or, when it cannot decide, refuses too, each leaving the file unchanged.
// An admitting guard lets the goto move the run, and the guard is never asked about a target Shed's own checks refused.
func TestGoto_Guard(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name      string
		current   string
		target    string
		refusal   string
		guardErr  error
		admitErr  error
		wantErr   string
		wantCalls int
		// wantAdmitted is how many times the Admitted hook runs.
		// A refusal after a run of the hook leaves the move written.
		wantAdmitted int
	}{
		{name: "refusal", current: "B", target: "A", refusal: "the review is settled", wantErr: `goto target "A" refused: the review is settled`, wantCalls: 1},
		{name: "guard error", current: "B", target: "A", guardErr: errors.New("seam unreadable"), wantErr: "could not be checked: seam unreadable; way forward: re-run goto", wantCalls: 1},
		{name: "admitting guard moves the run", current: "B", target: "A", wantCalls: 1, wantAdmitted: 1},
		{name: "admit error comes back with the move already written", current: "B", target: "A", admitErr: errors.New("admit refused"), wantErr: "admit refused", wantCalls: 1, wantAdmitted: 1},
		{name: "target past the current row never reaches the guard", current: "A", target: "B", refusal: "never asked", wantErr: "lies past the run's current row"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shed, _, _ := gotoShed(t)
			seed := commonSeed(tt.current)
			seed.State = StateBlocked
			seedStatus(t, shed.StatusPath, shed.StatusLockPath, seed)
			before := readStatus(t, shed.StatusPath, shed.StatusLockPath)

			calls := 0
			req := gotoRequest(shed, tt.target)
			req.Guard = func(target string) (string, error) {
				calls++
				if target != tt.target {
					t.Errorf("guard target = %q; want %q", target, tt.target)
				}
				return tt.refusal, tt.guardErr
			}
			admitted := 0
			req.Admitted = func(target string) error {
				admitted++
				if target != tt.target {
					t.Errorf("Admitted target = %q; want %q", target, tt.target)
				}
				if held := readStatus(t, shed.StatusPath, shed.StatusLockPath); held.CurrentProducer != tt.target {
					t.Errorf("status CurrentProducer when Admitted ran = %q; want the written move to %q", held.CurrentProducer, tt.target)
				}
				return tt.admitErr
			}
			got, err := Goto(req)
			if calls != tt.wantCalls {
				t.Errorf("guard called %d times; want %d", calls, tt.wantCalls)
			}
			if admitted != tt.wantAdmitted {
				t.Errorf("Admitted called %d times; want %d", admitted, tt.wantAdmitted)
			}
			after := readStatus(t, shed.StatusPath, shed.StatusLockPath)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Goto error = %v; want it to contain %q", err, tt.wantErr)
				}
				if tt.wantAdmitted > 0 {
					if after.CurrentProducer != tt.target {
						t.Errorf("status CurrentProducer after the Admitted error = %q; want the written move to %q", after.CurrentProducer, tt.target)
					}
					return
				}
				if !reflect.DeepEqual(before, after) {
					t.Errorf("status file changed on a refusal: %+v -> %+v", before, after)
				}
				return
			}
			if err != nil {
				t.Fatalf("Goto = _, %v; want nil error", err)
			}
			if got.CurrentProducer != tt.target || after.CurrentProducer != tt.target || after.State != StatePaused {
				t.Errorf("CurrentProducer, persisted State = %q, %q; want %q, paused", got.CurrentProducer, after.State, tt.target)
			}
		})
	}
}

func TestGoto_AwaitingRefusesFinalizeAndAdmitsEarlierRow(t *testing.T) {
	tiergate.Require(t, 0)
	shed := tailShed(t, "PR-Gate", StateAwaiting, nil)

	err := assertGotoRefused(t, shed, "Finalize")
	msg := err.Error()
	if !strings.Contains(msg, "way forward: re-run goto with --to naming one of: Webster, Webster-Bouncer, Webster-Burler, Describe, Publish") {
		t.Errorf("error %q does not list Webster through Publish in list order", msg)
	}
	list := msg[strings.LastIndex(msg, "one of: "):]
	for _, bad := range []string{"PR-Gate", "Finalize"} {
		if strings.Contains(list, bad) {
			t.Errorf("admitted list %q names %s", list, bad)
		}
	}
	if !strings.Contains(msg, "lym shed status") {
		t.Errorf("error %q does not name lym shed status", msg)
	}
	told := gotoRequest(shed, "Finalize")
	told.RunID = "some-slug"
	if _, err := Goto(told); err == nil || !strings.Contains(err.Error(), `"lym shed status some-slug"`) {
		t.Errorf("Goto(...) told RunID error = %v; want lym shed status addressing some-slug", err)
	}

	got, err := Goto(gotoRequest(shed, "Publish"))
	if err != nil {
		t.Fatalf("Goto --to Publish = _, %v; want nil", err)
	}
	if got.CurrentProducer != "Publish" || got.State != StatePaused {
		t.Errorf("CurrentProducer, State = %q, %q; want Publish, paused", got.CurrentProducer, got.State)
	}
}

func TestGoto_RunningRunRefusedUntilPaused(t *testing.T) {
	tiergate.Require(t, 0)
	shed := tailShed(t, "Describe", StateRunning, nil)
	err := assertGotoRefused(t, shed, "Webster")
	for _, want := range []string{"lym shed pause --after Describe", "lym shed step"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q", err, want)
		}
	}

	cur := readStatus(t, shed.StatusPath, shed.StatusLockPath)
	cur.PauseRequested = true
	seedStatus(t, shed.StatusPath, shed.StatusLockPath, cur)
	for i := range shed.Producers {
		shed.Producers[i].Producer = fixedOutcomeProducer(Done, "")
	}
	if _, err := shed.Step(context.Background()); err != nil {
		t.Fatalf("Step = _, %v; want nil", err)
	}
	if got := readStatus(t, shed.StatusPath, shed.StatusLockPath); got.State != StatePaused {
		t.Fatalf("State after the step = %q; want paused", got.State)
	}
	if _, err := Goto(gotoRequest(shed, "Webster")); err != nil {
		t.Errorf("Goto --to Webster once paused = %v; want nil", err)
	}

	admitTests := []struct {
		name         string
		admit        bool
		admitErr     error
		wantErr      []string
		wantAdmitted int
	}{
		{name: "an admitted running run is moved and left paused", admit: true, wantAdmitted: 1},
		{name: "a running run the admission declines keeps the running refusal", wantErr: []string{"goto moves only a halted run, and this run is running", "lym shed pause --after Describe"}},
		{name: "an admission that cannot decide refuses", admitErr: errors.New("lock probe failed"), wantErr: []string{"whether goto may move this running run could not be checked", "lock probe failed", "way forward: re-run goto as"}},
	}
	for _, tt := range admitTests {
		t.Run("AdmitRunning_"+tt.name, func(t *testing.T) {
			shed := tailShed(t, "Describe", StateRunning, nil)
			before := readStatus(t, shed.StatusPath, shed.StatusLockPath)
			admitted, released := 0, 0
			req := gotoRequest(shed, "Webster")
			req.AdmitRunning = func() (bool, func(), error) {
				return tt.admit, func() { released++ }, tt.admitErr
			}
			req.Admitted = func(target string) error {
				admitted++
				if released != 0 {
					t.Error("release ran before Admitted; want what the admission holds kept until the move is done")
				}
				if target != "Webster" {
					t.Errorf("Admitted target = %q; want Webster", target)
				}
				return nil
			}
			got, err := Goto(req)
			if admitted != tt.wantAdmitted {
				t.Errorf("Admitted called %d times; want %d", admitted, tt.wantAdmitted)
			}
			if released != 1 {
				t.Errorf("release ran %d times; want 1, whether the goto moved the run or refused", released)
			}
			after := readStatus(t, shed.StatusPath, shed.StatusLockPath)
			if tt.wantErr != nil {
				if err == nil {
					t.Fatal("Goto(...) = nil error; want a refusal")
				}
				for _, want := range tt.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error %q does not contain %q", err, want)
					}
				}
				if !reflect.DeepEqual(before, after) {
					t.Errorf("status file changed on a refusal: %+v -> %+v", before, after)
				}
				return
			}
			if err != nil {
				t.Fatalf("Goto(...) = _, %v; want nil error", err)
			}
			if got.CurrentProducer != "Webster" || after.CurrentProducer != "Webster" || after.State != StatePaused {
				t.Errorf("CurrentProducer, persisted State = %q, %q; want Webster, paused", got.CurrentProducer, after.State)
			}
		})
	}
}

// TestRelaunch pins each refusal Relaunch makes before it writes, that Admit runs only after every check passed, and that a valid goto keeps a human's pause conditions where Goto clears them.
func TestRelaunch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	errAdmit := errors.New("admit refused")
	tests := []struct {
		name string
		// seed is the status written before the call; nil leaves the status file absent.
		seed          *Status
		holdLock      bool
		target        string
		admitErr      error
		admitInEffect bool
		guard         GotoGuard
		wantErr       string
		wantBusy      bool
		wantAdmits    int
		// wantAdmitted is how many times the Admitted hook runs.
		wantAdmitted int
		check        func(t *testing.T, got Status)
	}{
		{name: "run lock held", seed: seedWith(StateBlocked, "B"), holdLock: true, target: "A", wantBusy: true, wantErr: `"lym shed pause --after <current_producer>"`},
		{name: "status file absent", target: "A", wantErr: "way forward: told clause"},
		{name: "done run", seed: seedWith(StateDone, "B"), target: "A", wantErr: "relaunch never re-opens a finished run; way forward: seed a new run"},
		{name: "running run", seed: seedWith(StateRunning, "B"), target: "A", wantErr: "another loop owns this run; way forward:"},
		{name: "target past the current row", seed: seedWith(StateBlocked, "A"), target: "B", wantErr: "lies past the run's current row"},
		{name: "admit error returned verbatim", seed: seedWith(StateBlocked, "B"), target: "A", admitErr: errAdmit, wantErr: errAdmit.Error(), wantAdmits: 1},
		{
			name: "guard refusal returned before Admit", seed: seedWith(StateBlocked, "B"), target: "A",
			guard:   func(string) (string, error) { return "the review is settled", nil },
			wantErr: `goto target "A" refused: the review is settled`,
		},
		{
			name: "guard error refuses before Admit", seed: seedWith(StateBlocked, "B"), target: "A",
			guard:   func(string) (string, error) { return "", errors.New("seam unreadable") },
			wantErr: "could not be checked: seam unreadable; way forward: re-run goto",
		},
		{
			name: "backward target keeps the pause conditions and clears the entered row", seed: enteredSeed(StateBlocked, "B", "B"), target: "A", wantAdmits: 1, wantAdmitted: 1,
			check: func(t *testing.T, got Status) {
				if got.CurrentProducer != "A" || got.State != StatePaused || got.Error != "" || got.Transient != "" || got.EnteredRow != "" {
					t.Errorf("CurrentProducer, State, Error, Transient, EnteredRow = %q, %q, %q, %q, %q; want A, paused, cleared", got.CurrentProducer, got.State, got.Error, got.Transient, got.EnteredRow)
				}
				if len(got.History) != 1 || got.History[0].Producer != "A" || got.History[0].Outcome != OutcomeGoto {
					t.Fatalf("History = %+v; want one goto entry for A", got.History)
				}
				if !got.PauseRequested || got.PauseBefore != "B" || got.PauseAfter != "A" {
					t.Errorf("PauseRequested, PauseBefore, PauseAfter = %v, %q, %q; want true, B, A kept", got.PauseRequested, got.PauseBefore, got.PauseAfter)
				}
				if got.PauseReason != "re-launched onto A" {
					t.Errorf("PauseReason = %q; want %q", got.PauseReason, "re-launched onto A")
				}
				if got.PauseBeforeBy != "orch" || got.PauseAfterBy != "shed" {
					t.Errorf("PauseBeforeBy, PauseAfterBy = %q, %q; want orch, shed kept", got.PauseBeforeBy, got.PauseAfterBy)
				}
			},
		},
		{
			name: "target clears a pending label and writes no by", seed: pendingSeed(StateBlocked, "B", "orch"), target: "A", wantAdmits: 1, wantAdmitted: 1,
			check: func(t *testing.T, got Status) {
				if got.PendingBy != "" {
					t.Errorf("PendingBy = %q; want cleared", got.PendingBy)
				}
				if len(got.History) != 1 || got.History[0].By != "" {
					t.Errorf("History = %+v; want one goto entry with no By", got.History)
				}
			},
		},
		{
			name: "target entry carries the target row's block", seed: seedWith(StateBlocked, "B"), target: "A", wantAdmits: 1, wantAdmitted: 1,
			check: func(t *testing.T, got Status) {
				if len(got.History) != 1 || got.History[0].Block != "Outer" {
					t.Errorf("History = %+v; want one goto entry carrying block Outer", got.History)
				}
			},
		},
		{name: "no target writes the status unchanged, the entered row included", seed: enteredSeed(StateBlocked, "B", "B"), wantAdmits: 1},
		{name: "target in effect writes the status unchanged, the entered row included", seed: enteredSeed(StateBlocked, "B", "B"), target: "A", admitInEffect: true, wantAdmits: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shed, _, _ := gotoShed(t)
			shed.Producers[0].Block = "Outer"
			var before Status
			if tt.seed != nil {
				seedStatus(t, shed.StatusPath, shed.StatusLockPath, *tt.seed)
				before = readStatus(t, shed.StatusPath, shed.StatusLockPath)
			}
			if tt.holdLock {
				// The lock parent is normally made by Relaunch itself, so make it here before holding the lock.
				if err := os.MkdirAll(filepath.Dir(shed.LockPath), 0o755); err != nil {
					t.Fatalf("create lock parent: %v", err)
				}
				held, locked, err := lock.TryAcquireWriteLock(shed.LockPath)
				if err != nil || !locked {
					t.Fatalf("TryAcquireWriteLock = _, %v, %v; want acquired", locked, err)
				}
				defer held.Release()
			}
			admits := 0
			admitted := 0
			got, err := Relaunch(RelaunchRequest{
				StatusPath:              shed.StatusPath,
				LockPath:                shed.LockPath,
				StatusLockPath:          shed.StatusLockPath,
				Producers:               shed.Producers,
				MissingStatusWayForward: "way forward: told clause",
				Target:                  tt.target,
				Guard:                   tt.guard,
				Admit:                   func(Status) (bool, error) { admits++; return tt.admitInEffect, tt.admitErr },
				Admitted: func(target string) error {
					admitted++
					if target != tt.target {
						t.Errorf("Admitted target = %q; want %q", target, tt.target)
					}
					return nil
				},
			})
			if admits != tt.wantAdmits {
				t.Errorf("Admit called %d times; want %d", admits, tt.wantAdmits)
			}
			if admitted != tt.wantAdmitted {
				t.Errorf("Admitted called %d times; want %d", admitted, tt.wantAdmitted)
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Relaunch error = %v; want it to contain %q", err, tt.wantErr)
				}
				if tt.wantBusy != errors.Is(err, ErrShedBusy) {
					t.Errorf("errors.Is(err, ErrShedBusy) = %v; want %v", !tt.wantBusy, tt.wantBusy)
				}
				if tt.admitErr != nil && err != tt.admitErr {
					t.Errorf("Relaunch error = %v; want Admit's error unchanged", err)
				}
				if tt.seed != nil {
					if after := readStatus(t, shed.StatusPath, shed.StatusLockPath); !reflect.DeepEqual(before, after) {
						t.Errorf("status file changed on a refusal: %+v -> %+v", before, after)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("Relaunch = _, %v; want nil error", err)
			}
			after := readStatus(t, shed.StatusPath, shed.StatusLockPath)
			if !reflect.DeepEqual(got, after) {
				t.Errorf("returned Status = %+v; want the written file %+v", got, after)
			}
			if tt.check != nil {
				tt.check(t, after)
			} else if !reflect.DeepEqual(before, after) {
				t.Errorf("status file changed without a target: %+v -> %+v", before, after)
			}
		})
	}
}

// TestGotoAdmitted covers which run states and target rows admit a goto.
func TestGotoAdmitted(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	producers := []ProducerDef{
		{Name: "A"},
		{Name: "B", OnDone: "D", SkipTo: "C", OnStuck: "E", OnReroute: "F"},
		{Name: "C"},
		{Name: "D"},
		{Name: "E"},
		{Name: "F"},
	}
	// afterB is a status naming no row, whose latest history entry naming one is B's.
	afterB := func(outcome Outcome) Status {
		return Status{CurrentProducer: "gone", State: StateBlocked, History: []HistoryEntry{
			{Producer: "A", Outcome: Done},
			{Producer: "B", Outcome: outcome},
			{Producer: "gone", Outcome: Done},
		}}
	}
	tests := []struct {
		name         string
		producers    []ProducerDef
		status       Status
		wantRef      string
		wantAdmitted []string
	}{
		{"Paused", producers, Status{CurrentProducer: "C", State: StatePaused}, "C", []string{"A", "B", "C"}},
		{"Blocked", producers, Status{CurrentProducer: "C", State: StateBlocked}, "C", []string{"A", "B", "C"}},
		{"Failed", producers, Status{CurrentProducer: "C", State: StateFailed}, "C", []string{"A", "B", "C"}},
		{"Awaiting", producers, Status{CurrentProducer: "C", State: StateAwaiting}, "C", []string{"A", "B"}},
		{"RoutedRowAfterDone", producers, afterB(Done), "B", []string{"A", "B", "D"}},
		{"RoutedRowAfterSkip", producers, afterB(OutcomeSkipped), "B", []string{"A", "B", "C"}},
		{"RoutedRowAfterStuck", producers, afterB(Stuck), "B", []string{"A", "B", "E"}},
		{"RoutedRowAfterReroute", producers, afterB(OutcomeReroute), "B", []string{"A", "B", "F"}},
		{"HistoryNamingNoRow", producers, Status{CurrentProducer: "gone", History: []HistoryEntry{{Producer: "gone", Outcome: Done}}}, "A", []string{"A"}},
		{"EmptyList", nil, Status{CurrentProducer: "gone"}, "gone", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ref, admitted := gotoAdmitted(tt.producers, tt.status)
			if ref != tt.wantRef || !reflect.DeepEqual(admitted, tt.wantAdmitted) {
				t.Errorf("gotoAdmitted() = %q, %v; want %q, %v", ref, admitted, tt.wantRef, tt.wantAdmitted)
			}
		})
	}
}
