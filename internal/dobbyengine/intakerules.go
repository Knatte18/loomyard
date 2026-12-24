// intakerules.go holds the pure conclusions of the intake step and the triage agent.

package dobbyengine

import (
	"slices"
	"time"
)

// intakeConclusion is what concluding an intake agent hands on.
type intakeConclusion struct {
	// waiting holds the issues that still wait for the operator's vetting.
	waiting []int
	// toModule reports that the line goes to the autonomy module;
	// else it is posted to the orch.
	toModule bool
	// level is the autonomy a posted line is stamped with.
	level AutonomyLevel
}

// concludeIntakeAt concludes an intake agent at level.
// The issues still waiting are those of waiting that recorded, the issues the board's entries record, does not hold.
// The line goes to the autonomy module while it runs, at every level.
func concludeIntakeAt(waiting, recorded []int, level AutonomyLevel, moduleRuns bool) intakeConclusion {
	left := slices.DeleteFunc(slices.Clone(waiting), func(number int) bool { return slices.Contains(recorded, number) })
	return intakeConclusion{waiting: left, toModule: moduleRuns, level: level}
}

// triageAgentVerdict is what a tick does with a standing triage agent.
type triageAgentVerdict int

// The verdicts on a standing triage agent.
const (
	// triageVerdictSettle ends the agent, whose report settled its line.
	triageVerdictSettle triageAgentVerdict = iota
	// triageVerdictEscalate ends the agent and hands its line on with the report's question.
	triageVerdictEscalate
	// triageVerdictWait leaves the agent to run.
	triageVerdictWait
	// triageVerdictRestart leaves an agent with no report to run unless its line never reached its session.
	triageVerdictRestart
	// triageVerdictUnreadable ends the agent and hands its line on, since its report does not read by the deadline.
	triageVerdictUnreadable
	// triageVerdictNoReport ends the agent and hands its line on, since it wrote no report by the deadline.
	triageVerdictNoReport
)

// judgeTriageAgent judges a triage agent by its report at now.
// written reports that a report file exists, and unreadable that it does not read.
// deadline is consulted only when no written and readable report decides the verdict.
func judgeTriageAgent(report TriageAgentReport, written, unreadable bool, now, deadline time.Time) triageAgentVerdict {
	switch {
	case written && !unreadable && report.Verdict == triageAgentSettled:
		return triageVerdictSettle
	case written && !unreadable:
		return triageVerdictEscalate
	case now.Before(deadline) && !written:
		return triageVerdictRestart
	case now.Before(deadline):
		return triageVerdictWait
	case written:
		return triageVerdictUnreadable
	}
	return triageVerdictNoReport
}
