// driverules_test.go — tier 0 tests for the Go driver's rule table and its stop parse.

package sheddriver

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestDecideDrive pins every row of the rule table, in order, with one row per stop class and the neighbours that decide between adjacent rows.
func TestDecideDrive(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	blockedStop := Stop{OK: true, State: "blocked", LoopState: "blocked", CurrentProducer: "Plan-Write", HistoryLength: 3}
	errorStop := func(kind, transient string) Stop {
		return Stop{State: "failed", LoopState: "failed", Kind: kind, Transient: transient, CurrentProducer: "Plan-Write", HistoryLength: 3}
	}
	interruptedStop := func(policy string) Stop {
		stop := errorStop(shedverbs.KindInterrupted, "")
		stop.InterruptPolicy = policy
		return stop
	}
	deliberateStop := interruptedStop(shedverbs.InterruptPolicyReinvoke)
	deliberateStop.DeliberateStop = true
	resumeStop := interruptedStop(shedverbs.InterruptPolicyHandback)
	resumeStop.ResumeStop = true
	awaitingStop := func(notice string) Stop {
		return Stop{OK: true, State: "awaiting", LoopState: "awaiting", ParentNotice: notice}
	}
	budgetHaltReason := shedengine.ReasonBounceBudgetExhausted + " for Plan-Write; way forward: lym shed resume"
	budgetHaltStop := Stop{OK: true, State: "blocked", LoopState: "blocked", Reason: budgetHaltReason, CurrentProducer: "Plan-Write", HistoryLength: 3}
	preconditionHaltReason := shedengine.ReasonPreconditionUnmet + ": the source worktree has uncommitted tracked changes; way forward: commit or revert them"
	preconditionHaltStop := Stop{OK: true, State: "blocked", LoopState: "blocked", Reason: preconditionHaltReason, CurrentProducer: "Worktree-Create", HistoryLength: 3}
	landingHaltStop := Stop{OK: true, State: "blocked", LoopState: "blocked", CurrentProducer: "Finalize", HistoryLength: 3, HandBack: true}
	restepRecord := func(key StopKey) SettleRecord {
		return SettleRecord{StopKey: key, Action: shedrun.SettleRestep}
	}
	bootstrapAtBlockedRun := Stop{State: "blocked", LoopState: "blocked", Kind: shedverbs.KindBootstrap, Transient: string(shedengine.TransientGitTransport), CurrentProducer: "Plan-Write", HistoryLength: 3}
	timeoutTextStop := blockedStop
	timeoutTextStop.Reason = "Build (seats): the chair's session timed out and was stopped"
	bounded := driveFacts{LymSettles: true, BoardSync: true}
	agentStartAtBlockedRun := bootstrapAtBlockedRun
	agentStartAtBlockedRun.Transient = string(shedengine.TransientAgentStart)

	tests := []struct {
		name  string
		stop  Stop
		facts driveFacts
		// records, when set, derive the facts' RepairCount through repairCount.
		records          []SettleRecord
		want             driveAction
		wantFrictionNote bool
		// wantWait is the wait before a re-step.
		wantWait time.Duration
		// wantSyncBoard says the re-step syncs the board first.
		wantSyncBoard bool
	}{
		{name: "done", stop: Stop{OK: true, State: "done", LoopState: "done"}, want: driveActionDone},
		{name: "busy kind", stop: errorStop(shedverbs.KindBusy, ""), want: driveActionBusyExit},
		{name: "ownership kind", stop: errorStop(shedverbs.KindOwnership, ""), want: driveActionHandBack},
		{name: "error with no kind", stop: errorStop("", ""), want: driveActionHandBack},
		{name: "step paused with an empty reason carries a friction note", stop: Stop{OK: true, State: "paused", LoopState: "paused"}, want: driveActionHandBack, wantFrictionNote: true},
		{name: "step paused with a reason carries none", stop: Stop{OK: true, State: "paused", LoopState: "paused", Reason: "pause requested"}, want: driveActionHandBack},
		{name: "status-derived paused stop with a pause reason carries none", stop: stopFromStatus(shedengine.Status{State: shedengine.StatePaused, PauseReason: "pause requested by operator"}, nil), want: driveActionHandBack},
		{name: "status-derived paused stop without a pause reason carries a friction note", stop: stopFromStatus(shedengine.Status{State: shedengine.StatePaused}, nil), want: driveActionHandBack, wantFrictionNote: true},
		{name: "marked landing halt hands back", stop: landingHaltStop, want: driveActionHandBack},
		{name: "marked landing halt on a changed build with an escalation pending still hands back", stop: landingHaltStop, facts: driveFacts{BuildChanged: true, EscalationPending: true}, want: driveActionHandBack},
		{name: "unmarked reroute-cap halt goes to the tackler", stop: Stop{OK: true, State: "blocked", LoopState: "blocked", Reason: shedengine.ReasonRerouteCapReached + " for Webster", CurrentProducer: "Webster", HistoryLength: 3}, want: driveActionTackler},
		{name: "budget halt within the table's bound resumes", stop: budgetHaltStop, facts: driveFacts{LymSettles: true}, want: driveActionRestep},
		{name: "budget halt from the envelope hands back", stop: budgetHaltStop, want: driveActionHandBack},
		{name: "budget halt on a changed build still hands back", stop: budgetHaltStop, facts: driveFacts{BuildChanged: true}, want: driveActionHandBack},
		{name: "budget halt after a tackler resume returned still hands back", stop: budgetHaltStop, facts: driveFacts{ResumeReturned: true}, want: driveActionHandBack},
		{name: "precondition halt from the envelope hands back", stop: preconditionHaltStop, want: driveActionHandBack},
		{name: "precondition halt on a changed build still hands back", stop: preconditionHaltStop, facts: driveFacts{BuildChanged: true}, want: driveActionHandBack},
		{name: "blocked stop containing the precondition prefix past its start goes to the tackler", stop: Stop{OK: true, State: "blocked", LoopState: "blocked", Reason: "halted: " + preconditionHaltReason, CurrentProducer: "Plan-Write", HistoryLength: 3}, want: driveActionTackler},
		{name: "awaiting with a pending escalation", stop: awaitingStop("a notice"), facts: driveFacts{EscalationPending: true}, want: driveActionArbiter},
		{name: "awaiting with a parent notice", stop: awaitingStop("a notice"), want: driveActionRelayHandBack},
		{name: "awaiting with nothing to relay", stop: awaitingStop(""), want: driveActionHandBack},
		{name: "blocked stop goes to the tackler", stop: blockedStop, want: driveActionTackler},
		{
			name: "a start refused for the operator's approval hands back on a changed build, within a class's bound",
			stop: func() Stop {
				stop := errorStop(shedverbs.KindProducer, string(shedengine.TransientFixerFork))
				stop.Refusal = string(shedengine.RefusalOperatorApproval)
				return stop
			}(),
			facts: driveFacts{BuildChanged: true, LymSettles: true}, want: driveActionHandBack,
		},
		{name: "binary-eligible stop on a changed build hands over", stop: blockedStop, facts: driveFacts{BuildChanged: true}, want: driveActionHandOver},
		{name: "producer error on a changed build hands over", stop: errorStop(shedverbs.KindProducer, ""), facts: driveFacts{BuildChanged: true}, want: driveActionHandOver},
		{name: "hand-over already made for this build goes on to the next row", stop: blockedStop, facts: driveFacts{BuildChanged: true, HandedOver: true}, want: driveActionTackler},
		{name: "changed build at a stop no build could change", stop: awaitingStop(""), facts: driveFacts{BuildChanged: true}, want: driveActionHandBack},
		{name: "tackler resume returned to the same stop goes to the arbiter", stop: blockedStop, facts: driveFacts{ResumeReturned: true}, want: driveActionArbiter},
		{name: "blocked stop at a row the arbiter judges first goes to the arbiter", stop: blockedStop, facts: driveFacts{ArbiterFirst: true}, want: driveActionArbiter},
		{name: "blocked stop the arbiter judges first on a changed build hands over", stop: blockedStop, facts: driveFacts{ArbiterFirst: true, BuildChanged: true}, want: driveActionHandOver},
		{name: "transient error of a class no bounded row names goes to the tackler", stop: errorStop(shedverbs.KindProducer, string(shedengine.TransientHostResources)), want: driveActionTackler},
		{name: "a refused board claim within the bound syncs the board and re-steps", stop: errorStop(shedverbs.KindProducer, string(shedengine.TransientBoardClaim)), facts: driveFacts{LymSettles: true, BoardSync: true}, want: driveActionRestep, wantSyncBoard: true},
		{name: "a refused board claim past the bound hands back", stop: errorStop(shedverbs.KindProducer, string(shedengine.TransientBoardClaim)), facts: driveFacts{BoardSync: true}, want: driveActionHandBack},
		{name: "a refused board claim with no board sync wired goes to the tackler", stop: errorStop(shedverbs.KindProducer, string(shedengine.TransientBoardClaim)), facts: driveFacts{LymSettles: true}, want: driveActionTackler},
		{name: "a launch never ready within the bound starts afresh", stop: errorStop(shedverbs.KindProducer, string(shedengine.TransientAgentStart)), facts: driveFacts{LymSettles: true}, want: driveActionRestep},
		{name: "a launch never ready past the bound hands back", stop: errorStop(shedverbs.KindProducer, string(shedengine.TransientAgentStart)), want: driveActionHandBack},
		{name: "a failed fixer spawn past the bound hands back", stop: errorStop(shedverbs.KindProducer, string(shedengine.TransientFixerFork)), want: driveActionHandBack},
		{name: "a session timeout within the bound starts afresh", stop: blockedStop, facts: driveFacts{StuckCause: shedengine.StuckSessionTimeout, LymSettles: true}, want: driveActionRestep},
		{name: "a session timeout past the bound hands back", stop: blockedStop, facts: driveFacts{StuckCause: shedengine.StuckSessionTimeout}, want: driveActionHandBack},
		{name: "a gate-attempts Stuck within the bound re-steps", stop: blockedStop, facts: driveFacts{StuckCause: shedengine.StuckGateAttempts, LymSettles: true}, want: driveActionRestep},
		{name: "a gate-attempts Stuck past the bound hands back", stop: blockedStop, facts: driveFacts{StuckCause: shedengine.StuckGateAttempts}, want: driveActionHandBack},
		{name: "a gate-attempts Stuck on a changed build hands over", stop: blockedStop, facts: driveFacts{StuckCause: shedengine.StuckGateAttempts, LymSettles: true, BuildChanged: true}, want: driveActionHandOver},
		{name: "a gate-parent Stuck within the bound hands back", stop: blockedStop, facts: driveFacts{StuckCause: shedengine.StuckGateParent, LymSettles: true}, want: driveActionHandBack},
		{name: "a gate-parent Stuck at a row the arbiter judges first still hands back", stop: blockedStop, facts: driveFacts{StuckCause: shedengine.StuckGateParent, ArbiterFirst: true}, want: driveActionHandBack},
		{name: "a precondition halt whose newest entry names a cause still hands back", stop: preconditionHaltStop, facts: driveFacts{StuckCause: shedengine.StuckGateAttempts, LymSettles: true}, want: driveActionHandBack},
		{
			name: "a producer error whose text reads as a never-ready launch but carries no class goes to the tackler",
			stop: Stop{State: "failed", LoopState: "failed", Kind: shedverbs.KindProducer, Error: "shuttle: the provider never became ready", CurrentProducer: "Plan-Write", HistoryLength: 3},
			want: driveActionTackler,
		},
		{name: "a blocked stop whose reason reads as a session timeout but names no cause goes to the tackler", stop: timeoutTextStop, facts: bounded, want: driveActionTackler},
		{name: "a network error at a gate-attempts halt waits for the remote", stop: bootstrapAtBlockedRun, facts: driveFacts{StuckCause: shedengine.StuckGateAttempts, LymSettles: true, NetworkCeiling: 300 * time.Second}, want: driveActionRestep, wantWait: 15 * time.Second},
		{name: "a network error at a gate-attempts halt past the bound still waits for the remote", stop: bootstrapAtBlockedRun, facts: driveFacts{StuckCause: shedengine.StuckGateAttempts, NetworkCeiling: 300 * time.Second}, want: driveActionRestep, wantWait: 15 * time.Second},
		{name: "a launch never ready at a blocked run within the bound starts afresh", stop: agentStartAtBlockedRun, facts: driveFacts{LymSettles: true}, want: driveActionRestep},
		{name: "first GitHub API failure waits 15 s and re-steps", stop: errorStop(shedverbs.KindProducer, string(shedengine.TransientGitHubAPI)), facts: driveFacts{NetworkCeiling: 300 * time.Second}, want: driveActionRestep, wantWait: 15 * time.Second},
		{name: "fifth git transport failure doubles the wait to four minutes", stop: errorStop(shedverbs.KindBootstrap, string(shedengine.TransientGitTransport)), facts: driveFacts{RepairCount: 4, NetworkCeiling: 300 * time.Second}, want: driveActionRestep, wantWait: 240 * time.Second},
		{name: "a later git transport failure re-steps at the ceiling", stop: errorStop(shedverbs.KindBootstrap, string(shedengine.TransientGitTransport)), facts: driveFacts{RepairCount: 6, NetworkCeiling: 300 * time.Second}, want: driveActionRestep, wantWait: 300 * time.Second},
		{name: "a network failure with no ceiling waits 15 s", stop: errorStop(shedverbs.KindBootstrap, string(shedengine.TransientGitTransport)), facts: driveFacts{RepairCount: 3}, want: driveActionRestep, wantWait: 15 * time.Second},
		{name: "git transport failure on a changed build hands over", stop: errorStop(shedverbs.KindBootstrap, string(shedengine.TransientGitTransport)), facts: driveFacts{BuildChanged: true}, want: driveActionHandOver},
		{name: "interrupted under reinvoke re-steps", stop: interruptedStop(shedverbs.InterruptPolicyReinvoke), want: driveActionRestep},
		{
			name: "re-steps made for the next driver count toward no cap", stop: interruptedStop(shedverbs.InterruptPolicyReinvoke),
			records: []SettleRecord{
				{StopKey: interruptedStop("").Key(), Action: shedrun.SettleRestep, ResumeStop: true},
				{StopKey: interruptedStop("").Key(), Action: shedrun.SettleRestep, ResumeStop: true},
				{StopKey: interruptedStop("").Key(), Action: shedrun.SettleRestep, ResumeStop: true},
			},
			want: driveActionRestep,
		},
		{name: "third reinvoke failure goes to the tackler", stop: interruptedStop(shedverbs.InterruptPolicyReinvoke), facts: driveFacts{RepairCount: driveRepairCap}, want: driveActionTackler},
		{
			name: "repair count is the restep records of the stop key only", stop: interruptedStop(shedverbs.InterruptPolicyReinvoke),
			records: []SettleRecord{
				restepRecord(interruptedStop("").Key()),
				restepRecord(interruptedStop("").Key()),
				restepRecord(StopKey{CurrentProducer: "Other", HistoryLength: 1, State: "failed"}),
				{StopKey: interruptedStop("").Key(), Action: shedrun.SettleHandBack},
			},
			want: driveActionTackler,
		},
		{name: "a deliberate stop under reinvoke on a changed build hands back", stop: deliberateStop, facts: driveFacts{BuildChanged: true}, want: driveActionHandBack},
		{name: "a stop lym ended for the next driver re-steps under the handback policy on a changed build", stop: resumeStop, facts: driveFacts{BuildChanged: true}, want: driveActionRestep},
		{name: "a stop lym ended for the next driver re-steps past the interrupted re-step cap", stop: resumeStop, facts: driveFacts{RepairCount: driveRepairCap}, want: driveActionRestep},
		{name: "interrupted under handback hands back", stop: interruptedStop(shedverbs.InterruptPolicyHandback), want: driveActionHandBack},
		{name: "interrupted with an empty policy hands back", stop: interruptedStop(""), want: driveActionHandBack},
		{name: "producer error goes to the tackler", stop: errorStop(shedverbs.KindProducer, ""), want: driveActionTackler},
		{name: "bootstrap error goes to the tackler", stop: errorStop(shedverbs.KindBootstrap, ""), want: driveActionTackler},
		{name: "unseeded error goes to the tackler", stop: errorStop(shedverbs.KindUnseeded, ""), want: driveActionTackler},
		{name: "a stop no row names hands back", stop: Stop{OK: true, State: "running", LoopState: "running"}, want: driveActionHandBack},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			facts := tt.facts
			if tt.records != nil {
				facts.RepairCount = repairCount(tt.records, tt.stop.Key())
			}

			got := decideDrive(tt.stop, facts)

			if got.Action != tt.want || got.FrictionNote != tt.wantFrictionNote {
				t.Errorf("decideDrive() = action %q, friction note %v; want %q, %v", got.Action, got.FrictionNote, tt.want, tt.wantFrictionNote)
			}
			if got.Wait != tt.wantWait {
				t.Errorf("decideDrive() = wait %s; want %s", got.Wait, tt.wantWait)
			}
			if got.SyncBoard != tt.wantSyncBoard {
				t.Errorf("decideDrive() = sync board %v; want %v", got.SyncBoard, tt.wantSyncBoard)
			}
			if got.Rule == "" {
				t.Error("decideDrive() carries no rule text for the stop report")
			}
		})
	}
}

// TestWakeRestarts pins when a completed wake restarts a stop key's repair count.
// The count and the last re-step come from the settle records.
func TestWakeRestarts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	key := StopKey{CurrentProducer: "Build", HistoryLength: 2, State: "running"}
	lastRestep := time.Date(2026, 10, 12, 9, 0, 0, 0, time.UTC)
	restep := func(at time.Time) SettleRecord {
		return SettleRecord{StopKey: key, Settler: shedrun.SettlerGoRule, Action: shedrun.SettleRestep, At: at}
	}
	seed := []SettleRecord{restep(lastRestep), restep(lastRestep)}
	resumeRestep := restep(lastRestep.Add(10 * time.Minute))
	resumeRestep.ResumeStop = true
	elevenMinutes := lastRestep.Add(11 * time.Minute)

	tests := []struct {
		name    string
		records []SettleRecord
		// stamp, found and err are what the completed-wake read answers.
		stamp    time.Time
		found    bool
		err      error
		wantLast time.Time
		want     bool
	}{
		{name: "no stamp leaves the count", records: seed, wantLast: lastRestep},
		{name: "a stamp eleven minutes past the last re-step restarts it", records: seed, stamp: elevenMinutes, found: true, wantLast: lastRestep, want: true},
		{name: "a stamp five minutes past the last re-step leaves it", records: seed, stamp: lastRestep.Add(5 * time.Minute), found: true, wantLast: lastRestep},
		{
			name:    "a second crash, whose stamp is older than the new record, leaves it",
			records: []SettleRecord{restep(lastRestep), restep(lastRestep), restep(lastRestep.Add(time.Hour))},
			stamp:   elevenMinutes, found: true, wantLast: lastRestep.Add(time.Hour),
		},
		{name: "a failing stamp read leaves it", records: seed, stamp: elevenMinutes, found: true, err: errors.New("wake record unreadable"), wantLast: lastRestep},
		{name: "a re-step made for the next driver sets no date", records: append(slices.Clone(seed), resumeRestep), stamp: elevenMinutes, found: true, wantLast: lastRestep, want: true},
		{
			name:    "the newest counted record wins over an older one",
			records: []SettleRecord{restep(lastRestep.Add(8 * time.Minute)), restep(lastRestep)},
			stamp:   elevenMinutes, found: true, wantLast: lastRestep.Add(8 * time.Minute),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			last, restepped := lastRestepAt(tt.records, key)
			if !last.Equal(tt.wantLast) || !restepped {
				t.Errorf("lastRestepAt() = %s, %t; want %s, true", last, restepped, tt.wantLast)
			}
			got := wakeRestarts(wakeFacts{repairCount: repairCount(tt.records, key), found: tt.found, stamp: tt.stamp, stampErr: tt.err, restepped: restepped, lastRestep: last})
			if got != tt.want {
				t.Errorf("wakeRestarts() = %t; want %t", got, tt.want)
			}
		})
	}
}

// TestParseDriveStop covers the envelope's decode: an interrupted loop, a loop's pause reason and undecodable bytes.
// Each decoded row also pins the stop key, which falls back to the top-level state when the loop object names none.
func TestParseDriveStop(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		envelope string
		want     Stop
		wantKey  StopKey
		wantErr  bool
	}{
		{
			name:     "interrupted loop object with its trace paths",
			envelope: `{"ok":false,"error":"interrupted","kind":"interrupted","state":"failed","loop":{"stop":"interrupted","current_producer":"Plan-Write","history_length":2,"interrupt_policy":"reinvoke","status_moved":true,"trace_copy":"/t.log","stderr_path":"/s.log","deliberate_stop":true}}`,
			want: Stop{
				State: "failed", Error: "interrupted", Kind: "interrupted", DeliberateStop: true,
				Stop: "interrupted", CurrentProducer: "Plan-Write", HistoryLength: 2, InterruptPolicy: "reinvoke", StatusMoved: true, TraceCopy: "/t.log", StderrPath: "/s.log",
			},
			wantKey: StopKey{CurrentProducer: "Plan-Write", HistoryLength: 2, State: "failed"},
		},
		{
			name:     "interrupted stop over a paused run takes the loop's pause reason",
			envelope: `{"ok":false,"error":"interrupted","kind":"interrupted","loop":{"stop":"interrupted","current_producer":"Darn-Write","history_length":6,"state":"paused","pause_reason":"goto to Darn-Write by orch"}}`,
			want: Stop{
				Reason: "goto to Darn-Write by orch", Error: "interrupted", Kind: "interrupted",
				Stop: "interrupted", CurrentProducer: "Darn-Write", HistoryLength: 6, LoopState: "paused",
			},
			wantKey: StopKey{CurrentProducer: "Darn-Write", HistoryLength: 6, State: "paused"},
		},
		{
			name:     "a stop's own reason wins over the loop's pause reason",
			envelope: `{"ok":true,"state":"paused","reason":"paused by request","loop":{"stop":"halted","current_producer":"A","history_length":1,"state":"paused","pause_reason":"older"}}`,
			want: Stop{
				OK: true, State: "paused", Reason: "paused by request",
				Stop: "halted", CurrentProducer: "A", HistoryLength: 1, LoopState: "paused",
			},
			wantKey: StopKey{CurrentProducer: "A", HistoryLength: 1, State: "paused"},
		},
		{
			name:     "a pause reason on a run that is not paused is not taken",
			envelope: `{"ok":false,"error":"interrupted","kind":"interrupted","loop":{"stop":"interrupted","current_producer":"A","history_length":1,"state":"failed","pause_reason":"older"}}`,
			want: Stop{
				Error: "interrupted", Kind: "interrupted",
				Stop: "interrupted", CurrentProducer: "A", HistoryLength: 1, LoopState: "failed",
			},
			wantKey: StopKey{CurrentProducer: "A", HistoryLength: 1, State: "failed"},
		},
		{name: "undecodable bytes are refused", envelope: `{"ok":`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := parseDriveStop([]byte(tt.envelope))

			if tt.wantErr {
				if err == nil {
					t.Fatalf("parseDriveStop(%q) error = nil; want a refusal", tt.envelope)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseDriveStop() error = %v; want nil", err)
			}
			if string(got.Raw) != tt.envelope || got.FromStatus {
				t.Errorf("parseDriveStop() raw = %q, from status = %v; want the envelope verbatim and false", got.Raw, got.FromStatus)
			}
			got.Raw = nil
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parseDriveStop() = %+v; want %+v", got, tt.want)
			}
			if got.Key() != tt.wantKey {
				t.Errorf("key() = %+v; want %+v", got.Key(), tt.wantKey)
			}
		})
	}
}
