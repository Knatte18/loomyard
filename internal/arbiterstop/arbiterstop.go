// arbiterstop.go decides which stops the arbiter may settle, and builds the readers that feed that decision.

package arbiterstop

import (
	"cmp"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// HandBackWayForward is the way-forward clause that ends a refusal of a loom run's stop.
// It sends the stop to the run's parent, and `lym loom status <run-id>` shows the stop.
const HandBackWayForward = "way forward: report the stop to the run's parent in the stop report, and `lym loom status <run-id>` shows the stop"

// BattenHandBackWayForward is the way-forward clause that ends a batten refusal.
// It hands the stop back to the run's parent, which finds it through `lym batten status <slug>`.
const BattenHandBackWayForward = "way forward: report the stop to the run's parent in the stop report, and `lym batten status <slug>` shows the stop"

// Stop holds the facts read off the status file, the stop envelope and the review run directory.
// The arbiter decides from them whether it may settle the stop.
type Stop struct {
	// State is the state the status file records, which decides how the stop is judged.
	State shedengine.State
	// Producer is the row the status file names as current, where the stop sits.
	Producer string
	// Kind is the stop envelope's refusal kind; empty for a halt that is not an error.
	Kind string
	// Transient is the stop envelope's transient class; empty when the failure is not transient.
	Transient string
	// InterruptPolicy is the interrupt policy of the current row, which decides whether an interrupted stop is reinvoked or handed back.
	InterruptPolicy string
	// EscalationPending reports whether Producer is a Bouncer row whose latest round awaits a decision on its escalation.
	EscalationPending bool
	// EscalationCause is the pending escalation's cause; empty when none is pending.
	EscalationCause shedadapters.EscalationCause
	// EscalationErr is the error the escalation read returned; a non-nil value makes the stop not eligible.
	EscalationErr error
	// AwaitsOperator reports whether the pending escalation goes to the operator alone, as AwaitsOperator reads its facts.
	AwaitsOperator bool
	// LandingHalt reports whether the stop is a blocked landing halt that only the run's parent lifts.
	LandingHalt bool
	// DecisionHalt reports whether the stop is a blocked decision halt that only the run's parent lifts.
	DecisionHalt bool
	// Batten reports whether the stop belongs to a batten run, whose stops are judged by the batten rule.
	Batten bool
	// BudgetExhausted reports whether the stop is a blocked stop whose error says the bounce budget is spent.
	BudgetExhausted bool
	// PreconditionUnmet reports whether the stop is a blocked stop whose error says a precondition is unmet.
	PreconditionUnmet bool
	// PauseHonoured reports whether the stop is a blocked Land stop that honours a pause, which the arbiter never relaunches over.
	PauseHonoured bool
	// Autonomy is the run's beam.autonomy level when the stop was read, which bounds what the arbiter may accept.
	Autonomy dobbyengine.AutonomyLevel
	// TacklerHandBack reports whether the stop reaches the arbiter as a tackler's hand-back, before the run's parent.
	TacklerHandBack bool
}

// HandsBack reports whether a blocked stop at producer goes to the run's parent, not to a recipe row or the arbiter.
// It is true for a landing halt, and for a reason that starts with `shedadapters.DecisionHaltPrefix`.
func HandsBack(producer, reason string) bool {
	return landingshed.HandsBack(producer, reason) || strings.HasPrefix(reason, shedadapters.DecisionHaltPrefix)
}

// Eligibility returns nil when the arbiter may settle stop, and a refusal otherwise.
// A refusal ends with a way-forward clause that sends the stop to the run's parent.
// A loom stop is settled when it is an error stop of kind producer or bootstrap, or it has a transient class.
// It is also settled when it is an interrupted stop under the reinvoke policy.
// It is also settled when it is a blocked halt that is neither a landing halt nor a decision halt.
// It is also settled when it awaits with a pending review escalation of a known cause.
// The known causes are `hard-cap`, `circling`, `decision`, `stalemate` and `budget`.
// Every other loom stop is refused, including a landing halt, a decision halt and an escalation of unknown cause.
// So is an escalation only the operator settles, past its perch's hard cap with no extra round open.
// Only the run's parent lifts those.
// A tackler's hand-back to a loom run's arbiter is refused unless the settlement table gives lym that call at its level.
// An admitted hand-back meets the rules above.
// A batten stop is settled unless its bounce budget is spent or a precondition is unmet.
// A Land stop that honours a pause is refused too.
func Eligibility(stop Stop) error {
	if stop.Batten {
		return battenEligibility(stop)
	}
	refuse := func(reason string) error {
		return fmt.Errorf("arbiter: stop not eligible: %s; %s", reason, HandBackWayForward)
	}
	if stop.TacklerHandBack {
		level := cmp.Or(stop.Autonomy, dobbyengine.AutonomyOff)
		if verdict := stopclass.Decide(stopclass.ActionTacklerHandBack, stopclass.Reading{Level: level, Read: true}); verdict != stopclass.VerdictLym {
			return refuse(fmt.Sprintf("the settlement table's verdict for the arbiter taking a tackler's hand-back at autonomy level `%s` is %s", level, verdict))
		}
	}
	if stop.Kind != "" {
		switch {
		case stop.Kind == shedverbs.KindProducer, stop.Kind == shedverbs.KindBootstrap, stop.Transient != "":
			return nil
		case stop.Kind == shedverbs.KindInterrupted && stop.InterruptPolicy == shedverbs.InterruptPolicyReinvoke:
			return nil
		case stop.Kind == shedverbs.KindInterrupted:
			return refuse(fmt.Sprintf("the run was interrupted at %q, whose policy hands back", stop.Producer))
		default:
			return refuse(fmt.Sprintf("an error of kind %q is not one the arbiter settles", stop.Kind))
		}
	}
	switch stop.State {
	case shedengine.StateBlocked:
		if stop.LandingHalt {
			return refuse(fmt.Sprintf("the halt at %q is a landing halt, which only the run's parent lifts", stop.Producer))
		}
		if stop.DecisionHalt {
			return refuse(fmt.Sprintf("the halt at %q is a decision halt only the run's parent lifts", stop.Producer))
		}
		return nil
	case shedengine.StateAwaiting:
		switch {
		case stop.EscalationErr != nil:
			return refuse(fmt.Sprintf("the review escalation at %q is unreadable: %v", stop.Producer, stop.EscalationErr))
		case !stop.EscalationPending:
			return refuse(fmt.Sprintf("the run awaits at %q with no pending review escalation", stop.Producer))
		case stop.AwaitsOperator:
			return refuse(fmt.Sprintf("the review escalation at %q is past its perch's hard cap with no extra round open, so only the operator settles it", stop.Producer))
		case stop.EscalationCause == shedadapters.EscalationHardCap, stop.EscalationCause == shedadapters.EscalationCircling, stop.EscalationCause == shedadapters.EscalationDecision,
			stop.EscalationCause == shedadapters.EscalationStalemate, stop.EscalationCause == shedadapters.EscalationBudget:
			return nil
		default:
			return refuse(fmt.Sprintf("the review escalation at %q has cause %q, which goes to the run's parent", stop.Producer, stop.EscalationCause))
		}
	case shedengine.StateFailed:
		return refuse("the error envelope carries no kind")
	default:
		return refuse(fmt.Sprintf("a %s run is not a halted stop", stop.State))
	}
}

// battenEligibility judges a batten stop: the tackler escalated it, so the stop is eligible unless it is a hand-back to the run's parent.
func battenEligibility(stop Stop) error {
	refuse := func(reason string) error {
		return fmt.Errorf("arbiter: stop not eligible: %s; %s", reason, BattenHandBackWayForward)
	}
	switch {
	case stop.BudgetExhausted:
		return refuse(fmt.Sprintf("the bounce budget at %q is spent, which goes to the run's parent", stop.Producer))
	case stop.PreconditionUnmet:
		return refuse(fmt.Sprintf("a precondition at %q is unmet, which goes to the run's parent", stop.Producer))
	case stop.PauseHonoured:
		return refuse(fmt.Sprintf("the halt at %q honours a pause, which the arbiter never relaunches over", stop.Producer))
	}
	return nil
}

// Readers holds the disk reads that feed the eligibility decision.
type Readers struct {
	// PendingEscalation reports, at a Bouncer row, whether the latest round awaits a decision on its escalation.
	// It gives the cause and brief path; other rows report nothing pending, and it may be nil for a batten run.
	PendingEscalation func(producer string) (cause shedadapters.EscalationCause, briefPath string, pending bool, err error)
	// InterruptPolicy returns the interrupt policy of a row.
	InterruptPolicy func(producer string) string
	// Batten selects the batten eligibility rule for every stop judged.
	Batten bool
	// Autonomy reads the run's beam.autonomy level at the moment of the call; nil reads dobbyengine.AutonomyOff.
	Autonomy func() dobbyengine.AutonomyLevel
	// EscalationFacts reads, at a Bouncer row, the facts of the latest round's escalation, decided or not.
	// found is false at any other row and where no round is escalated; nil reads nothing found.
	EscalationFacts func(producer string) (facts shedadapters.EscalationFacts, found bool, err error)
}

// AutonomyLevel returns the run's autonomy level through the Autonomy reader, AutonomyOff when none is set.
func (r Readers) AutonomyLevel() dobbyengine.AutonomyLevel {
	if r.Autonomy == nil {
		return dobbyengine.AutonomyOff
	}
	return r.Autonomy()
}

// NewBattenReaders builds the readers of a batten run, where every stop follows the batten rule.
// No `PendingEscalation` read is made, and every row has the hand-back interrupt policy.
func NewBattenReaders() Readers {
	return Readers{
		Batten:          true,
		InterruptPolicy: func(string) string { return shedverbs.InterruptPolicyHandback },
	}
}

// Check judges whether the arbiter may settle the stop that status, kind and transient class describe.
// It judges on the facts the readers supply, and returns an error explaining a refusal.
// The brief path is the review escalation's, and only for an admitted awaiting stop.
// An unreadable escalation record is a not-eligible refusal, never a separate error.
func Check(status shedengine.Status, kind, transient string, readers Readers) (briefPath string, err error) {
	_, briefPath, err = CheckStop(status, kind, transient, false, readers)
	return briefPath, err
}

// CheckStop judges the stop as Check does, and also returns the stop it judged, the run's autonomy level among its facts.
// handBack marks a stop that reaches the arbiter as a tackler's hand-back.
func CheckStop(status shedengine.Status, kind, transient string, handBack bool, readers Readers) (judged Stop, briefPath string, err error) {
	stop := Stop{
		TacklerHandBack: handBack,
		State:           status.State,
		Producer:        status.CurrentProducer,
		Kind:            kind,
		Transient:       transient,
		InterruptPolicy: readers.InterruptPolicy(status.CurrentProducer),
		LandingHalt:     status.State == shedengine.StateBlocked && landingshed.HandsBack(status.CurrentProducer, status.Error),
		DecisionHalt:    status.State == shedengine.StateBlocked && strings.HasPrefix(status.Error, shedadapters.DecisionHaltPrefix),
		Batten:          readers.Batten,
		Autonomy:        readers.AutonomyLevel(),
	}
	if status.State == shedengine.StateBlocked {
		stop.BudgetExhausted = strings.HasPrefix(status.Error, shedengine.ReasonBounceBudgetExhausted)
		stop.PreconditionUnmet = strings.HasPrefix(status.Error, shedengine.ReasonPreconditionUnmet)
		stop.PauseHonoured = status.CurrentProducer == battenrecipe.NameLand && strings.HasPrefix(status.Error, battenshed.PauseHonouredPrefix)
	}
	var escalationBrief string
	if status.State == shedengine.StateAwaiting && readers.PendingEscalation != nil {
		stop.EscalationCause, escalationBrief, stop.EscalationPending, stop.EscalationErr = readers.PendingEscalation(status.CurrentProducer)
	}
	if stop.EscalationPending && readers.EscalationFacts != nil {
		// Facts that do not read leave the stop to the arbiter, whose own reads name the input.
		facts, found, err := readers.EscalationFacts(status.CurrentProducer)
		stop.AwaitsOperator = err == nil && found && AwaitsOperator(stop.Autonomy, facts)
	}
	if err := Eligibility(stop); err != nil {
		return stop, "", err
	}
	if stop.EscalationPending {
		briefPath = escalationBrief
	}
	return stop, briefPath, nil
}

// EscalationEligible reports whether the arbiter may settle an awaiting stop at producer.
// The stop carries no envelope kind or transient class.
func EscalationEligible(producer string, readers Readers) bool {
	status := shedengine.Status{State: shedengine.StateAwaiting, CurrentProducer: producer}
	_, err := Check(status, "", "", readers)
	return err == nil
}

// NewReaders builds the real readers of the task worktree at location.
// The autonomy level is the task worktree's own, read at each call.
func NewReaders(location *lymcwd.Location) Readers {
	reviewsDir := loomengine.LoomReviewsDir(location)
	return Readers{
		PendingEscalation: func(producer string) (shedadapters.EscalationCause, string, bool, error) {
			subdir, isBouncer, err := loomrecipe.BouncerRunSubdir(producer)
			if err != nil || !isBouncer {
				return "", "", false, err
			}
			return shedadapters.PendingEscalationCause(filepath.Join(reviewsDir, subdir))
		},
		InterruptPolicy: loomshed.InterruptPolicyFor,
		Autonomy: func() dobbyengine.AutonomyLevel {
			return hubgeom.Autonomy(location, location.WorktreeName)
		},
		EscalationFacts: func(producer string) (shedadapters.EscalationFacts, bool, error) {
			subdir, isBouncer, err := loomrecipe.BouncerRunSubdir(producer)
			if err != nil || !isBouncer {
				return shedadapters.EscalationFacts{}, false, err
			}
			return shedadapters.ReadEscalationFacts(filepath.Join(reviewsDir, subdir))
		},
	}
}
