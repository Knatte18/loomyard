// driverules.go holds the shed driver's closed rule table as pure functions.
// It parses the stop the loop's envelope names, or builds one from a status.
// It also holds the disk facts the loop reads before deciding, and the one decision the table returns.
// No branch reads a row or recipe name.
// Each branch reads the envelope's fields, its kind, its transient class, its refusal kind and the facts,
// and the budget-exhausted and precondition-unmet rows alone read the prefix of the reason or error text.

package sheddriver

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// driveRepairCap is how many re-steps of one interrupted stop the driver makes before the tackler is asked.
const driveRepairCap = 2

// wakeRestartGap is how much later than a stop key's last re-step a completed-wake stamp must be to restart the key's repair count.
// A loop that died sooner after its re-step than this counts against the cap, so a loop that keeps dying still reaches the tackler.
const wakeRestartGap = 10 * time.Minute

// networkWaitBase is the wait before the first re-step of a stop a network failure left.
const networkWaitBase = 15 * time.Second

// networkWait returns the wait before the re-step that follows repairCount earlier re-steps of a network stop:
// networkWaitBase doubled once per earlier re-step, capped at ceiling.
// A ceiling of zero or less caps it at networkWaitBase.
func networkWait(repairCount int, ceiling time.Duration) time.Duration {
	if ceiling <= 0 {
		ceiling = networkWaitBase
	}
	wait := networkWaitBase
	for i := 0; i < repairCount && wait < ceiling; i++ {
		wait *= 2
	}
	return min(wait, ceiling)
}

// Stop is what the loop's envelope says about one stop, or what a status says when the driver acts on a stop it did not step to.
// The loop-object fields are empty for a stop built from a status, and Raw holds the envelope bytes verbatim.
type Stop struct {
	OK           bool
	State        string
	Reason       string
	Kind         string
	Transient    string
	ParentNotice string
	Friction     string
	EnvelopePath string
	Error        string
	// Refusal is the kind of the marked refusal that failed the step, empty for any other stop.
	Refusal string

	// Outcome is the stepped producer's outcome as the step envelope reports it.
	// A stop built from a status or a resumed attempt carries none.
	Outcome string

	Stop            string
	CurrentProducer string
	HistoryLength   int
	LoopState       string
	InterruptPolicy string
	StatusMoved     bool
	TraceCopy       string
	StderrPath      string
	// Detail is the loop's own account of why it stopped, such as how a gone loop ended.
	Detail string

	Raw        []byte
	FromStatus bool
	// Restep is set by the loop on a stop whose run an orch goto moved, so the loop re-steps instead of deciding.
	Restep bool
	// HandBack is true on a blocked stop that is a landing halt only the orch's resume lifts, as the loop's envelope marks it or the driver's told check answers for a status.
	HandBack bool
	// DeliberateStop is true when the loop's envelope marks the stop as one lym made on purpose.
	DeliberateStop bool
	// ResumeStop is true when the loop's envelope marks the stop as a lym end the run's next driver resumes.
	ResumeStop bool
	// HaltStamp and HaltKey are the stamps and the halt key a hand-back recorded for the stop, for a recipe's notify seam.
	// Both are empty before the hand-back and for a stop outside the settlement table.
	HaltStamp string
	HaltKey   string
}

// parseDriveStop decodes the envelope shedverbs.RunUntilStop prints.
// A stop that leaves the run paused with no reason of its own takes the loop's pause_reason, the one the status file records.
// An unknown key is tolerated, and bytes that do not decode are refused.
func parseDriveStop(envelope []byte) (Stop, error) {
	var decoded struct {
		OK           bool   `json:"ok"`
		Outcome      string `json:"outcome"`
		State        string `json:"state"`
		Reason       string `json:"reason"`
		Kind         string `json:"kind"`
		Transient    string `json:"transient"`
		Refusal      string `json:"refusal"`
		ParentNotice string `json:"parent_notice"`
		Friction     string `json:"friction"`
		EnvelopePath string `json:"envelope_path"`
		Error        string `json:"error"`
		Loop         struct {
			Stop            string `json:"stop"`
			Detail          string `json:"detail"`
			CurrentProducer string `json:"current_producer"`
			HistoryLength   int    `json:"history_length"`
			State           string `json:"state"`
			InterruptPolicy string `json:"interrupt_policy"`
			StatusMoved     bool   `json:"status_moved"`
			TraceCopy       string `json:"trace_copy"`
			StderrPath      string `json:"stderr_path"`
			PauseReason     string `json:"pause_reason"`
			HandBack        bool   `json:"hand_back"`
			DeliberateStop  bool   `json:"deliberate_stop"`
			ResumeStop      bool   `json:"resume_stop"`
		} `json:"loop"`
	}
	if err := json.Unmarshal(envelope, &decoded); err != nil {
		return Stop{}, fmt.Errorf("sheddriver: drive: the loop's stop envelope does not decode: %w", err)
	}
	reason := decoded.Reason
	if reason == "" && decoded.Loop.State == string(shedengine.StatePaused) {
		reason = decoded.Loop.PauseReason
	}
	return Stop{
		OK:              decoded.OK,
		Outcome:         decoded.Outcome,
		State:           decoded.State,
		Reason:          reason,
		Kind:            decoded.Kind,
		Transient:       decoded.Transient,
		Refusal:         decoded.Refusal,
		ParentNotice:    decoded.ParentNotice,
		Friction:        decoded.Friction,
		EnvelopePath:    decoded.EnvelopePath,
		Error:           decoded.Error,
		Stop:            decoded.Loop.Stop,
		Detail:          decoded.Loop.Detail,
		CurrentProducer: decoded.Loop.CurrentProducer,
		HistoryLength:   decoded.Loop.HistoryLength,
		LoopState:       decoded.Loop.State,
		InterruptPolicy: decoded.Loop.InterruptPolicy,
		StatusMoved:     decoded.Loop.StatusMoved,
		TraceCopy:       decoded.Loop.TraceCopy,
		StderrPath:      decoded.Loop.StderrPath,
		HandBack:        decoded.Loop.HandBack,
		DeliberateStop:  decoded.Loop.DeliberateStop,
		ResumeStop:      decoded.Loop.ResumeStop,
		Raw:             envelope,
	}, nil
}

// stopFromStatus builds the stop the driver acts on from a status alone.
// It has FromStatus set and no kind.
// A paused status carries its pause_reason as the stop's reason, and a failed status reads as an error stop.
// handsBack is the told check of a landing halt, answered for a blocked status's current producer and error.
// A nil handsBack marks nothing.
func stopFromStatus(st shedengine.Status, handsBack func(producer, reason string) bool) Stop {
	reason := ""
	if st.State == shedengine.StatePaused {
		reason = st.PauseReason
	}
	return Stop{
		HandBack:        handsBack != nil && st.State == shedengine.StateBlocked && handsBack(st.CurrentProducer, st.Error),
		Reason:          reason,
		OK:              st.State != shedengine.StateFailed,
		State:           string(st.State),
		Transient:       st.Transient,
		Refusal:         st.Refusal,
		ParentNotice:    st.ParentNotice,
		Error:           st.Error,
		CurrentProducer: st.CurrentProducer,
		HistoryLength:   len(st.History),
		LoopState:       string(st.State),
		FromStatus:      true,
	}
}

// Key is the stop key the stop left: the loop's current producer, history length and state, falling back to the top-level state.
func (s Stop) Key() StopKey {
	state := s.LoopState
	if state == "" {
		state = s.State
	}
	return StopKey{CurrentProducer: s.CurrentProducer, HistoryLength: s.HistoryLength, State: state}
}

// driveFacts carries the disk reads the loop makes before deciding.
type driveFacts struct {
	// EscalationPending is true when the arbiter would admit the awaiting stop:
	// its eligibility, not whether an escalation is pending.
	EscalationPending bool
	// BudgetEscalation is true when the awaiting stop is a review escalation of cause budget.
	BudgetEscalation bool
	// Watched is true when a live batten watches the run.
	Watched bool
	// BuildChanged is true when the on-disk build differs from the last step's.
	BuildChanged bool
	// HandedOver is true when a hand-over settle record exists for this stop key and build.
	HandedOver bool
	// RepairCount is the number of re-steps already made at this stop key.
	RepairCount int
	// ResumeReturned is true when an applied tackler resume exists for this stop key.
	ResumeReturned bool
	// ArbiterFirst is true when the stop is blocked at a row the arbiter judges before the tackler.
	ArbiterFirst bool
	// NetworkCeiling is the longest wait before a re-step of a network failure.
	NetworkCeiling time.Duration
	// StuckCause is the cause the halt entry of a blocked stop names, empty for any other stop.
	StuckCause shedengine.StuckCause
	// LymSettles is true when the settlement table gives lym the stop's class at its row, the stop itself counted.
	LymSettles bool
	// BoardSync is true when the recipe wires the board sync the board-claim rows need.
	BoardSync bool
	// LandingRerun is true when lym re-runs the landing halt at the stop once.
	LandingRerun bool
}

// driveAction is what the loop does for a decision.
type driveAction string

const (
	driveActionDone          driveAction = "done"
	driveActionBusyExit      driveAction = "busy-exit"
	driveActionHandBack      driveAction = "hand-back"
	driveActionRelayHandBack driveAction = "relay-hand-back"
	driveActionArbiter       driveAction = "arbiter"
	driveActionHandOver      driveAction = "hand-over"
	driveActionTackler       driveAction = "tackler"
	driveActionRestep        driveAction = "restep"
	driveActionLandingRerun  driveAction = "landing-rerun"
)

// driveDecision is the table's answer for one stop.
// Rule is the rule text the stop report quotes.
// FrictionNote asks for a friction note on a paused stop that carries no reason, from the envelope or the status.
// Wait is how long a re-step waits before it steps; zero steps at once.
// SyncBoard asks for a board sync before the re-step.
type driveDecision struct {
	Action       driveAction
	Rule         string
	FrictionNote bool
	Wait         time.Duration
	SyncBoard    bool
}

// binaryEligible reports whether a newer on-disk build could change what happens at the stop:
// a blocked stop, a producer, bootstrap, unseeded or interrupted error, or a transient error.
func binaryEligible(stop Stop) bool {
	if stop.Key().State == string(shedengine.StateBlocked) {
		return true
	}
	if stop.OK {
		return false
	}
	switch stop.Kind {
	case shedverbs.KindProducer, shedverbs.KindBootstrap, shedverbs.KindUnseeded, shedverbs.KindInterrupted:
		return true
	}
	return stop.Transient != ""
}

// repairCount counts the restep settle records of the stop key that count toward the re-step cap.
// A re-step of a stop made for the run's next driver does not.
func repairCount(records []SettleRecord, key StopKey) int {
	count := 0
	for _, record := range records {
		if record.Action == shedrun.SettleRestep && record.StopKey == key && !record.ResumeStop {
			count++
		}
	}
	return count
}

// lastRestepAt returns the time of the stop key's latest restep settle record that counts toward the re-step cap.
// It also reports whether the key has one.
func lastRestepAt(records []SettleRecord, key StopKey) (time.Time, bool) {
	var last time.Time
	found := false
	for _, record := range records {
		if record.Action == shedrun.SettleRestep && record.StopKey == key && !record.ResumeStop && (!found || record.At.After(last)) {
			last, found = record.At, true
		}
	}
	return last, found
}

// decideDrive returns the first row of the rule table that matches the stop, and a hand-back when none does.
func decideDrive(stop Stop, facts driveFacts) driveDecision {
	state := stop.Key().State
	lymClass := lymClassOf(stop, facts.StuckCause)
	switch {
	case stop.OK && state == string(shedengine.StateDone):
		return driveDecision{Action: driveActionDone, Rule: "the run is done"}
	case stop.Kind == shedverbs.KindBusy:
		return driveDecision{Action: driveActionBusyExit, Rule: "another holder has the run: exit and leave it to them"}
	case stop.Kind == shedverbs.KindOwnership || (!stop.OK && stop.Kind == ""):
		return driveDecision{Action: driveActionHandBack, Rule: "an ownership error, or an error with no kind: hand back"}
	case state == string(shedengine.StatePaused):
		return driveDecision{Action: driveActionHandBack, Rule: "the run is paused: hold and hand back", FrictionNote: stop.Reason == ""}
	case stop.ResumeStop:
		return driveDecision{Action: driveActionRestep, Rule: "lym ended the loop for the run's next driver: re-step"}
	case stop.DeliberateStop:
		return driveDecision{Action: driveActionHandBack, Rule: "lym ended the loop on purpose: hand back"}
	case stop.HandBack && state == string(shedengine.StateBlocked) && facts.LandingRerun:
		return driveDecision{Action: driveActionLandingRerun, Rule: "a landing halt of a transient kind, the first of its row's visit and short of the row's knock-off: re-run the landing once"}
	case stop.HandBack && state == string(shedengine.StateBlocked):
		return driveDecision{Action: driveActionHandBack, Rule: "a landing halt: only the orch's resume lifts it"}
	case budgetExhausted(stop) && facts.LymSettles:
		return driveDecision{Action: driveActionRestep, Rule: "a bounce-budget-exhausted halt within the settlement table's bound: resume it, which grants one more budget"}
	case budgetExhausted(stop):
		return driveDecision{Action: driveActionHandBack, Rule: "a bounce-budget-exhausted halt past the settlement table's bound: hand back"}
	case preconditionUnmet(stop):
		return driveDecision{Action: driveActionHandBack, Rule: "a precondition-unmet halt: hand back, no tackler settles it"}
	case state == string(shedengine.StateAwaiting) && facts.EscalationPending:
		return driveDecision{Action: driveActionArbiter, Rule: "an awaiting review escalation: the arbiter decides"}
	case state == string(shedengine.StateAwaiting) && stop.ParentNotice != "":
		return driveDecision{Action: driveActionRelayHandBack, Rule: "an awaiting stop with a parent notice: relay it and hand back"}
	case state == string(shedengine.StateAwaiting):
		return driveDecision{Action: driveActionHandBack, Rule: "an awaiting stop: planned hand-back"}
	case awaitsApproval(stop):
		return driveDecision{Action: driveActionHandBack, Rule: "a start refused for want of the operator's approval: hand back, since no re-step, newer build or tackler gives it"}
	case binaryEligible(stop) && facts.BuildChanged && !facts.HandedOver:
		return driveDecision{Action: driveActionHandOver, Rule: "the on-disk build changed since the last step: hand over to a fresh driver"}
	case lymClass == stopclass.ClassBoardClaim && facts.BoardSync && facts.LymSettles:
		return driveDecision{Action: driveActionRestep, SyncBoard: true, Rule: "a refused board claim within the settlement table's bound: sync the board, then re-step"}
	case lymClass == stopclass.ClassBoardClaim && facts.BoardSync:
		return driveDecision{Action: driveActionHandBack, Rule: "a refused board claim past the settlement table's bound: hand back"}
	case lymClass == stopclass.ClassAgentFailure && facts.LymSettles:
		return driveDecision{Action: driveActionRestep, Rule: "a failed agent launch, session, fixer spawn or strand within the settlement table's bound: start the row's producer afresh"}
	case lymClass == stopclass.ClassAgentFailure:
		return driveDecision{Action: driveActionHandBack, Rule: "a failed agent launch, session, fixer spawn or strand past the settlement table's bound: hand back"}
	case state == string(shedengine.StateBlocked) && facts.StuckCause == shedengine.StuckGateParent:
		return driveDecision{Action: driveActionHandBack, Rule: "a Stuck after the row's gate attempts ran out on an entry only the run's parent settles: hand back and hold the halt"}
	case lymClass == stopclass.ClassGateAttempts && facts.LymSettles:
		return driveDecision{Action: driveActionRestep, Rule: "a Stuck after the row's gate attempts ran out, within the settlement table's bound: re-step the row in a fresh producer session"}
	case lymClass == stopclass.ClassGateAttempts:
		return driveDecision{Action: driveActionHandBack, Rule: "a Stuck after the row's gate attempts ran out, past the settlement table's bound: hand back"}
	case facts.ResumeReturned:
		return driveDecision{Action: driveActionArbiter, Rule: "a tackler resume returned to the same stop: the arbiter decides"}
	case state == string(shedengine.StateBlocked) && facts.ArbiterFirst:
		return driveDecision{Action: driveActionArbiter, Rule: "a blocked stop at a row the arbiter judges first: the arbiter decides"}
	case networkFailure(stop):
		return driveDecision{Action: driveActionRestep, Rule: "a network failure: wait for the remote, then re-step", Wait: networkWait(facts.RepairCount, facts.NetworkCeiling)}
	case !stop.OK && stop.Transient != "":
		return driveDecision{Action: driveActionTackler, Rule: "a transient error no earlier rule settles: the tackler decides"}
	case stop.Kind == shedverbs.KindInterrupted && stop.InterruptPolicy == shedverbs.InterruptPolicyReinvoke && facts.RepairCount < driveRepairCap:
		return driveDecision{Action: driveActionRestep, Rule: "an interrupted step under the reinvoke policy: re-step"}
	case stop.Kind == shedverbs.KindInterrupted && (stop.InterruptPolicy == shedverbs.InterruptPolicyHandback || stop.InterruptPolicy == ""):
		return driveDecision{Action: driveActionHandBack, Rule: "an interrupted step under the handback policy: hand back"}
	case isTacklerKind(stop.Kind) && !stop.OK, stop.Kind == shedverbs.KindInterrupted && stop.InterruptPolicy == shedverbs.InterruptPolicyReinvoke, state == string(shedengine.StateBlocked):
		return driveDecision{Action: driveActionTackler, Rule: "no rule settles the stop: the tackler decides"}
	}
	return driveDecision{Action: driveActionHandBack, Rule: "no rule names the stop: hand back"}
}

// awaitsApproval reports whether stop is a start refused for want of an approval only the operator gives.
func awaitsApproval(stop Stop) bool {
	return stop.Refusal == string(shedengine.RefusalOperatorApproval)
}

// networkFailure reports whether stop is an error a git transport or GitHub API failure left:
// the remote did not answer, and the same step can succeed once it does.
func networkFailure(stop Stop) bool {
	if stop.OK {
		return false
	}
	switch shedengine.TransientClass(stop.Transient) {
	case shedengine.TransientGitTransport, shedengine.TransientGitHubAPI:
		return true
	}
	return false
}

// lymClassOf returns the settlement-table class of a stop the rule table settles itself, and "" for any other stop.
// The rule table does so only within the settlement table's bound.
// A blocked stop reads its class from cause, the Stuck cause its halt entry names, or from the bounce-budget prefix;
// a failed stop reads it from its transient class.
// An error at a run still blocked reads its transient class like a failed stop, since the halt entry is not what failed.
// No class is read from a reason's or an error's own text.
func lymClassOf(stop Stop, cause shedengine.StuckCause) stopclass.Class {
	if budgetExhausted(stop) {
		return stopclass.ClassBounceBudget
	}
	if stop.OK && stop.Key().State == string(shedengine.StateBlocked) {
		if stop.HandBack || preconditionUnmet(stop) {
			return ""
		}
		switch cause {
		case shedengine.StuckGateAttempts:
			return stopclass.ClassGateAttempts
		case shedengine.StuckSessionTimeout:
			return stopclass.ClassAgentFailure
		}
		return ""
	}
	if stop.OK {
		return ""
	}
	switch shedengine.TransientClass(stop.Transient) {
	case shedengine.TransientBoardClaim:
		return stopclass.ClassBoardClaim
	case shedengine.TransientAgentStart, shedengine.TransientStrandLost, shedengine.TransientFixerFork:
		return stopclass.ClassAgentFailure
	}
	return ""
}

// haltCause returns the Stuck cause the halt entry of a blocked stop names, read from history at the stop's own entry.
// It returns none for any other stop, and for a stop whose newest entry is no Stuck at its row.
func haltCause(stop Stop, history []shedengine.HistoryEntry) shedengine.StuckCause {
	index := stop.HistoryLength - 1
	if stop.Key().State != string(shedengine.StateBlocked) || index < 0 || index >= len(history) {
		return ""
	}
	entry := history[index]
	if entry.Producer != stop.CurrentProducer || entry.Outcome != shedengine.Stuck {
		return ""
	}
	return entry.StuckCause
}

// budgetExhausted reports whether stop is a blocked stop halted by an exhausted bounce budget.
// The halt shows as a reason starting with shedengine.ReasonBounceBudgetExhausted.
// For a stop built from a status, the error carries that prefix instead.
// A re-step of such a halt grants one more budget, as the parent's resume does.
func budgetExhausted(stop Stop) bool {
	if stop.Key().State != string(shedengine.StateBlocked) {
		return false
	}
	return strings.HasPrefix(stop.Reason, shedengine.ReasonBounceBudgetExhausted) || strings.HasPrefix(stop.Error, shedengine.ReasonBounceBudgetExhausted)
}

// preconditionUnmet reports whether stop is a blocked stop halted by an unmet precondition.
// The halt shows as a reason starting with shedengine.ReasonPreconditionUnmet.
// For a stop built from a status, the error carries that prefix instead.
// No tackler can settle such a halt, so the table hands it back and never resumes it.
func preconditionUnmet(stop Stop) bool {
	if stop.Key().State != string(shedengine.StateBlocked) {
		return false
	}
	return strings.HasPrefix(stop.Reason, shedengine.ReasonPreconditionUnmet) || strings.HasPrefix(stop.Error, shedengine.ReasonPreconditionUnmet)
}

// isTacklerKind reports whether kind is an error kind the tackler judges when no earlier rule settled it.
func isTacklerKind(kind string) bool {
	switch kind {
	case shedverbs.KindProducer, shedverbs.KindBootstrap, shedverbs.KindUnseeded:
		return true
	}
	return false
}
