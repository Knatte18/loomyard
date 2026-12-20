// runlevel.go holds the run level's rules for the time after Master is spawned.
// They decide how Master's run ended, how a done outcome settles and which batches contradict it.

package webstercore

import "fmt"

// The judgments a run's outcome holds.
const (
	runDone  = "done"
	runStuck = "stuck"
)

// MasterEndFacts is what a run reads of the way Master's session ended.
type MasterEndFacts struct {
	// Outcome is the name of the shuttle outcome.
	Outcome string
	// APIErrorStall reports whether the session ended stalled on an API error.
	APIErrorStall bool
}

// MasterEnd is the way Master's session ended.
type MasterEnd int

// The ways Master's session ends.
const (
	// MasterEndStall is a session that stalled on an API error.
	MasterEndStall MasterEnd = iota + 1
	// MasterEndDone is a session that wrote its outcome.
	MasterEndDone
	// MasterEndDied is a session that died.
	MasterEndDied
	// MasterEndTimeout is a session that ran out of time.
	MasterEndTimeout
	// MasterEndUnrecognized is an outcome name no other way covers.
	MasterEndUnrecognized
)

// ClassifyMasterEnd returns the way Master's session ended.
// A stall outranks the outcome's name.
func ClassifyMasterEnd(f MasterEndFacts) MasterEnd {
	if f.APIErrorStall {
		return MasterEndStall
	}
	switch f.Outcome {
	case "done":
		return MasterEndDone
	case "died":
		return MasterEndDied
	case "timeout":
		return MasterEndTimeout
	}
	return MasterEndUnrecognized
}

// StartFailureWayForward returns the clause that closes the error of a Master that failed to start.
// It is empty when the engine's requirements were unmet, since a re-run meets the same refusal.
func StartFailureWayForward(requirementsUnmet bool) string {
	if requirementsUnmet {
		return ""
	}
	return "; " + WayForwardSteps("transient, re-run `lym webster run`")
}

// DoneFacts is what a run reads to settle the outcome of a Master session that ended done.
// A fact read after an earlier answer is empty until then.
type DoneFacts struct {
	// Outcome is the judgment read so far, "done" or "stuck".
	Outcome string
	// StuckReason is the reason that came with Outcome.
	StuckReason string
	// GateRan reports whether the session was held to the verify gate.
	GateRan bool
	// GatePassed reports whether that gate passed.
	GatePassed bool
	// GateStuckReason is the reason of a failed gate, read once the gate demotes the outcome.
	GateStuckReason string
	// AuditStuckReason is the run-exit audit's reason against a done, empty when it has none.
	AuditStuckReason string
	// RebaselineWarning is the warning of a rebaseline accepted on entry, empty when none ran.
	RebaselineWarning string
	// EntryWarnings are the other observations made on entry.
	EntryWarnings []string
	// RunWarnings are the observations of the run itself.
	RunWarnings []string
	// FlakyWarnings are the verify gate's flaky-pass notices.
	FlakyWarnings []string
	// ShellWarnings are the notices of the background shells the session ended over, worded for the settled outcome.
	ShellWarnings []string
}

// DoneOutcome is the settled outcome of a run.
type DoneOutcome struct {
	// Outcome is "done" or "stuck".
	Outcome string
	// StuckReason is the reason of a stuck outcome, opening with the rebaseline warning when there is one.
	StuckReason string
	// GateDemoted reports whether the failed verify gate turned a done into stuck, so its reason is due.
	GateDemoted bool
	// SummaryDue reports whether the summary sections that only a done gets are due.
	// A demotion by the verify gate leaves them due.
	SummaryDue bool
	// Warnings are the run's warnings in the order they are reported.
	Warnings []string
}

// SettleDone returns how a run ends whose Master session ended done.
// The audit and the verify gate each demote a done to stuck, and a stuck keeps its own reason.
func SettleDone(f DoneFacts) DoneOutcome {
	out := DoneOutcome{Outcome: f.Outcome, StuckReason: f.StuckReason}
	if out.Outcome == runDone && f.AuditStuckReason != "" {
		out.Outcome, out.StuckReason = runStuck, f.AuditStuckReason
	}
	out.SummaryDue = out.Outcome == runDone
	out.GateDemoted = out.SummaryDue && f.GateRan && !f.GatePassed
	if out.GateDemoted {
		out.Outcome, out.StuckReason = runStuck, f.GateStuckReason
	}
	if f.RebaselineWarning != "" {
		if out.Outcome == runStuck {
			out.StuckReason = f.RebaselineWarning + ": " + out.StuckReason
		}
		out.Warnings = append(out.Warnings, f.RebaselineWarning)
	}
	for _, warnings := range [][]string{f.EntryWarnings, f.RunWarnings, f.FlakyWarnings, f.ShellWarnings} {
		out.Warnings = append(out.Warnings, warnings...)
	}
	return out
}

// BatchDoneFacts is what a run reads of one batch before it accepts a done.
type BatchDoneFacts struct {
	// Number is the batch's number.
	Number int
	// Slug is the batch's slug.
	Slug string
	// Recorded reports whether the run holds a record of the batch.
	Recorded bool
	// WaitsOnParent reports whether the batch waits on its parent.
	WaitsOnParent bool
	// Need is what a waiting batch waits for.
	Need string
	// Terminal reports whether the record is final.
	Terminal bool
	// Status is the record's status.
	Status string
}

// BatchDoneOffenders returns, in the order given, one text for each batch that lacks a terminal done record.
func BatchDoneOffenders(batches []BatchDoneFacts) []string {
	var offenders []string
	for _, b := range batches {
		var why string
		switch {
		case !b.Recorded:
			why = "never recorded"
		case b.WaitsOnParent:
			why = "waits on its parent: " + b.Need
		case !b.Terminal:
			why = "begun, not recorded terminal"
		case b.Status != "done":
			why = b.Status
		default:
			continue
		}
		offenders = append(offenders, fmt.Sprintf("%02d-%s (%s)", b.Number, b.Slug, why))
	}
	return offenders
}

// ForkAuditShortfall reports whether the audit saw fewer fork transcripts than the session began fork batches.
func ForkAuditShortfall(audited, begun int) bool {
	return audited < begun
}
