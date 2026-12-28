// circling.go implements the `circling` loom subtree: the `accept` and `continue` verbs that settle an escalation.
// At a Bouncer row each verb only records a decision file, so the operator runs `lym loom resume` afterwards.
// `accept` also settles a run halted at Finalize after its fix reviews ran out of rounds.

package loomcli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/arbiterstop"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reviewbudget"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/spf13/cobra"
)

const (
	circlingGroup        = "circling"
	circlingWayNoRun     = `way forward: "lym loom start" in the task worktree begins the run; an escalation exists only once a review segment's Bouncer has escalated a round`
	circlingWayNotAtHalt = `way forward: "lym loom status <slug>" shows where the run is; the verbs apply only while the run is awaiting at a review segment's Bouncer row after an escalation, and accept also while the run is halted at Finalize after its fix reviews ran out of rounds`
	circlingWayNot       = `way forward: "lym loom status <slug>" shows the run's state; the verbs apply only to a round the Bouncer escalated (a circling, hard-cap, budget, decision or stalemate escalation), and a plain CONTINUE round below the budget needs no decision`
	circlingWayHardCap   = `way forward: fix the file or key the message names, then re-run "lym loom circling continue %s" in place of any "lym loom resume" it names`
	circlingWayMalformed = `way forward: fix or delete the named escalation file, then run "lym loom start", which re-escalates the round, and re-run the verb`
	circlingWayDecided   = `way forward: the decision for this round is recorded and stays; run "lym loom resume" in the task worktree to resume the run`
	circlingWayRetry     = `way forward: re-run the verb; if the failure persists, fix the file or directory the message names`
	circlingWayRecipe    = `way forward: the embedded tapestry recipe failed to parse, so this lym build is broken; rebuild or reinstall lym, then re-run the verb`
	circlingWayFinalize  = `way forward: fix the findings on the task branch, then run "lym loom resume", which runs the fix reviews afresh; or run "lym loom circling accept %s" to land the change as it stands`
	circlingWayInScope   = `way forward: "--in-scope" answers a decision escalation, or one whose segment holds its extra round past the hard cap; run "lym loom circling continue %s" without it, or read the brief's findings the parent rules on and name only their ids`
	// circlingWayExtraRound takes the slug (%[1]s).
	circlingWayExtraRound = `way forward: without an open extra round, run "lym loom circling accept %[1]s" to settle the round, or hand the stop on; below the hard cap run "lym loom circling continue %[1]s" without "--extra-round"`
	// circlingWayArbiterDone answers the arbiter when another caller holds the stop.
	circlingWayArbiterDone = `way forward: hand the stop on in your verdict, quoting this refusal`
	// circlingWayArbiterUnended answers the parent whose decision is recorded but whose end of the arbiter's attempt failed.
	// It takes the attempt's deadline.
	circlingWayArbiterUnended = `way forward: the decision stays recorded; the arbiter's attempt ends at its deadline %s or at its own hand-on, and "lym loom resume" in the task worktree then applies the decision`
	// circlingWayOverrideWithdrawn answers the parent whose decision the arbiter's conclusion withdrew first.
	// It takes the verb (%[1]s) and the slug (%[2]s).
	circlingWayOverrideWithdrawn = `way forward: record the decision again with "lym loom circling %[1]s %[2]s", then run "lym loom resume" in the task worktree`
	// circlingWayOverrideGone answers the parent whose decision the arbiter withdrew or applied, unknown which.
	// It takes the verb (%[1]s) and the slug (%[2]s).
	circlingWayOverrideGone = `way forward: "lym loom status %[2]s" shows whether the run moved on; while it still awaits at the Bouncer row, record the decision again with "lym loom circling %[1]s %[2]s", then run "lym loom resume" in the task worktree`
	// circlingWayOverrideUnread answers the parent who cannot tell whether its decision outlived the arbiter's conclusion.
	circlingWayOverrideUnread = `way forward: re-run the verb, which is refused while the decision stands and records it again once it is gone; then run "lym loom resume" in the task worktree`
)

// circlingDeps holds every side effect of a circling verb.
type circlingDeps struct {
	// readStatus reads the target worktree's default run status;
	// found is false when the run has no status file.
	readStatus reviewStatusReader
	// bouncerSubdir reports the run subdirectory of the named recipe row when that row is a Bouncer.
	bouncerSubdir func(row string) (subdir string, isBouncer bool, err error)
	// record writes decision for the latest round at subdir, and returns that round and its escalation cause.
	// inScope names the findings the parent rules on that a continue rules in scope, none for a plain decision.
	record func(subdir string, decision shedadapters.CirclingDecision, inScope []string) (round int, cause shedadapters.EscalationCause, err error)
	// latestRound returns the latest round of the Bouncer run directory named by subdir.
	latestRound func(subdir string) (int, error)
	// escalationPending reports whether the latest round at subdir carries an escalation no decision has answered.
	escalationPending func(subdir string) (bool, error)
	// hardCap returns the row's resolved hard cap, 0 meaning none, and the way forward that raises it.
	hardCap func(row string) (hardCap int, raise string, err error)
	// grantedHardCap returns hardCap as the segment's hard-cap grant at subdir raises it, hardCap without a grant.
	grantedHardCap func(subdir string, hardCap int) (int, error)
	// grantExtraRound records the segment's hard-cap grant at subdir's latest round and returns that round.
	grantExtraRound func(subdir string) (int, error)
	// extraRound, set only on `continue`, grants the segment's extra round past the hard cap before the continue.
	extraRound bool
	// acceptFinalize records the fixer change as accepted from history index entry on, and commits the change description.
	acceptFinalize func(entry int) error
	// escalationFacts reads the facts of the latest escalated round of the Bouncer run directory named by subdir.
	escalationFacts func(subdir string) (facts shedadapters.EscalationFacts, found bool, err error)
	// strandName is the calling session's full strand name, empty for the operator's own shell.
	strandName string
	// parent resolves the orch the refusal of a task session names, for a named caller only.
	parent func() (hubgeom.Parent, error)
	// orchChain resolves every orch that may settle the run's stops, live or not, for a named caller only.
	orchChain func() ([]hubgeom.Parent, error)
	// arbiterCaller reports whether the calling session is the run's own arbiter strand.
	arbiterCaller bool
	// arbiterCallerErr is the failure to tell whether the calling session is the run's arbiter, nil when it could tell.
	arbiterCallerErr error
	// arbiterHold reads the run's arbiter in-flight marker;
	// found is false when no marker stands.
	arbiterHold func() (marker sheddriver.AttemptMarker, found bool, err error)
	// endArbiterAttempt ends the arbiter attempt marker names, once the parent has recorded its decision over it.
	// It marks the attempt overridden and stops its strand.
	// concluded is the verdict of a conclusion the attempt had saved before the mark landed, empty when it had none.
	endArbiterAttempt func(marker sheddriver.AttemptMarker) (concluded string, err error)
	// decisionPending reports whether the latest round at subdir carries a recorded circling decision not yet settled.
	decisionPending func(subdir string) (bool, error)
	// now reads the clock the marker's deadline is judged against.
	now func() time.Time
	// recordEvent appends to the hub's event record;
	// nil records nothing.
	recordEvent eventWriter
	// why is the call's --why text, recorded with its event.
	why string
}

// circlingVerb records decision for the escalated round of the run, or refuses with a way forward.
// `accept` ends the review loop on the current round and lets the run proceed; `continue` runs another round.
// It refuses unless the run awaits at a Bouncer row and the latest round carries an escalation the Bouncer wrote.
// The escalation is one of the circling, hard-cap, budget, decision or stalemate kinds, and a round takes one decision.
// `accept` passes over the perch's hard cap, an open BLOCKING finding, a red live gate and an unread input.
// The run's parent is the operator's unnamed shell or an orch on the run's beam chain.
// At a stop, every other session but the run's arbiter is refused.
// It admits the arbiter only at a Bouncer row while its attempt holds the stop, and the parent always.
// The parent's call over a live hold ends the arbiter's attempt once its decision is recorded.
// The decision file in the committed run directory records the decision and the escalation's cause for that round.
// inScope, set only on `continue`, names the findings the parent rules on that the task's record already asks for.
// Those are the round's decision-class findings and the design findings the round's fixer handed over.
// The next round carries them as fixer work.
// deps.extraRound first grants the segment its extra round past the hard cap,
// where the round's facts leave that round open.
// A grant the round already holds stands, so a retry with it goes on to the continue.
func circlingVerb(out io.Writer, slug string, deps circlingDeps, decision shedadapters.CirclingDecision, inScope []string) int {
	verb := string(decision)
	grantStands := ""
	refuse := func(format string, args ...any) int {
		message := fmt.Sprintf("loom: %s %s: ", circlingGroup, verb) + fmt.Sprintf(format, args...)
		if grantStands != "" {
			message += "; " + grantStands
		}
		return output.Err(out, message)
	}

	st, found, err := deps.readStatus()
	if err != nil {
		return refuse("read the run status: %s; %s", err, circlingWayRetry)
	}
	if !found {
		return refuse("the run has no status file; %s", circlingWayNoRun)
	}
	if st.State == shedengine.StateBlocked && st.CurrentProducer == loomshed.NameFinalize {
		return finalizeCirclingVerb(out, slug, deps, decision, st, refuse)
	}
	if st.State != shedengine.StateAwaiting {
		if answerSettledAccept(out, slug, deps, decision, st) {
			return 0
		}
		return refuse("the run is %s at %s, not awaiting; %s", st.State, st.CurrentProducer, circlingWayNotAtHalt)
	}
	subdir, isBouncer, err := deps.bouncerSubdir(st.CurrentProducer)
	if err != nil {
		return refuse("%s; %s", err, circlingWayRecipe)
	}
	if !isBouncer {
		if answerSettledAccept(out, slug, deps, decision, st) {
			return 0
		}
		return refuse("the run is awaiting at %s, which is not a review segment's Bouncer row; %s", st.CurrentProducer, circlingWayNotAtHalt)
	}
	refusal, hold, overrides := settlerRefusal(deps, st.CurrentProducer)
	if refusal != "" {
		return refuse("%s", refusal)
	}
	grantedNow := false
	if deps.extraRound {
		grantRound, recorded, refusal := grantExtraRound(deps, subdir, st.CurrentProducer, slug)
		if refusal != "" {
			return refuse("%s", refusal)
		}
		if recorded {
			grantedNow = true
			grantStands = fmt.Sprintf(`the segment's extra round past the hard cap was granted at round %d and stands; re-run "lym loom circling continue %s" without "--extra-round"`, grantRound, slug)
		}
	}

	if decision == shedadapters.CirclingContinue {
		latest, err := deps.latestRound(subdir)
		if err != nil {
			return refuse("%s; %s", err, circlingWayRetry)
		}
		hardCap, raise, err := deps.hardCap(st.CurrentProducer)
		if err != nil {
			return refuse("%s; %s", err, fmt.Sprintf(circlingWayHardCap, slug))
		}
		grantedCap, err := deps.grantedHardCap(subdir, hardCap)
		if err != nil {
			return refuse("%s; %s", err, circlingWayRetry)
		}
		if hardCap > 0 && latest >= grantedCap {
			pending, err := deps.escalationPending(subdir)
			if err != nil && !errors.Is(err, shedadapters.ErrEscalationMalformed) {
				return refuse("%s; %s", err, circlingWayRetry)
			}
			// A round with no open escalation, or a malformed one, falls through to record, whose refusal names the way forward.
			if pending {
				return refuse("round %d at %s is at or past its perch's hard cap %d, so no review round runs past it; way forward: run `lym loom circling accept %s`, or raise the hard cap: %s, then run `lym loom circling continue %s`", latest, st.CurrentProducer, grantedCap, slug, raise, slug)
			}
		}
	}

	round, cause, err := deps.record(subdir, decision, inScope)
	switch {
	case errors.Is(err, shedadapters.ErrInScopeCause), errors.Is(err, shedadapters.ErrInScopeFinding):
		return refuse("%s; %s", err, fmt.Sprintf(circlingWayInScope, slug))
	case errors.Is(err, shedadapters.ErrNotEscalated):
		return refuse("the latest judged round at %s is not escalated; %s", st.CurrentProducer, circlingWayNot)
	case errors.Is(err, shedadapters.ErrCirclingDecided):
		return refuse("a decision is already recorded for the escalated round at %s; %s", st.CurrentProducer, circlingWayDecided)
	case errors.Is(err, shedadapters.ErrEscalationMalformed):
		return refuse("%s; %s", err, circlingWayMalformed)
	case err != nil:
		return refuse("%s; %s", err, circlingWayRetry)
	}
	what := fmt.Sprintf("circling %s: %s round %d", verb, st.CurrentProducer, round)
	if grantedNow {
		what += ", its segment's extra round past the hard cap granted"
	}
	concluded := ""
	if overrides {
		var endErr error
		concluded, endErr = deps.endArbiterAttempt(hold)
		ended := fmt.Sprintf("the arbiter's attempt %d was ended", hold.Attempt)
		switch {
		case endErr != nil:
			ended = fmt.Sprintf("ending the arbiter's attempt %d failed: %s", hold.Attempt, endErr)
		case concluded != "":
			ended = fmt.Sprintf("the arbiter's attempt %d concluded before the override", hold.Attempt)
		}
		// The arbiter's own conclusion may have run between the record and the mark, saved or still under way.
		// One at a budget escalation the budget rules close withdraws the decision;
		// a resume applies it.
		stands, readErr := deps.decisionPending(subdir)
		switch {
		case readErr != nil:
			deps.recordEvent.settle(slug, what, deps.why)
			return refuse("the decision for round %d at %s was recorded, but %s, and whether the decision still stands could not be read: %s; %s",
				round, st.CurrentProducer, ended, readErr, circlingWayOverrideUnread)
		case !stands && concluded == loomengine.ArbiterVerdictResume:
			// The arbiter's resume applied the decision, so it took effect.
		case !stands && endErr != nil:
			return refuse("the decision for round %d at %s was recorded, but %s, and it is no longer pending: the arbiter's conclusion withdrew it or its resume applied it; %s",
				round, st.CurrentProducer, ended, fmt.Sprintf(circlingWayOverrideGone, verb, slug))
		case !stands:
			return refuse("the decision for round %d at %s was recorded, but %s, and the arbiter's conclusion withdrew it; %s",
				round, st.CurrentProducer, ended, fmt.Sprintf(circlingWayOverrideWithdrawn, verb, slug))
		case endErr != nil:
			deps.recordEvent.settle(slug, what, deps.why)
			return refuse("the decision for round %d at %s is recorded, but %s; %s",
				round, st.CurrentProducer, ended, fmt.Sprintf(circlingWayArbiterUnended, hold.Deadline.UTC().Format(time.RFC3339)))
		}
		if concluded != "" {
			what += fmt.Sprintf(", the arbiter's attempt %d having concluded first", hold.Attempt)
		} else {
			what += fmt.Sprintf(", the arbiter's attempt %d ended", hold.Attempt)
		}
	}
	deps.recordEvent.settle(slug, what, deps.why)
	result := map[string]any{
		"slug":     slug,
		"decision": verb,
		"round":    round,
		"cause":    string(cause),
		"resume":   "lym loom resume",
	}
	if len(inScope) > 0 {
		result["in_scope"] = inScope
	}
	if grantedNow {
		result["extra_round"] = true
	}
	switch {
	case concluded != "":
		result["arbiter_concluded_first"] = hold.Attempt
	case overrides:
		result["arbiter_attempt_ended"] = hold.Attempt
	}
	return output.Ok(out, result)
}

// answerSettledAccept answers an accept on a run that is not awaiting at a Bouncer row, and reports whether it did.
// The round it judges is the latest round of the newest Bouncer row in the run's history.
// Where that round is escalated and accepted, the call is a late one on a round already settled:
// it writes an ok naming the row and round as settled, and records nothing.
// A round with no escalation, or any other decision, a continue included, answers nothing.
func answerSettledAccept(out io.Writer, slug string, deps circlingDeps, decision shedadapters.CirclingDecision, st shedengine.Status) bool {
	if decision != shedadapters.CirclingAccept {
		return false
	}
	judged := map[string]bool{}
	for _, entry := range slices.Backward(st.History) {
		if judged[entry.Producer] {
			continue
		}
		judged[entry.Producer] = true
		subdir, isBouncer, err := deps.bouncerSubdir(entry.Producer)
		if err != nil {
			return false
		}
		if !isBouncer {
			continue
		}
		facts, found, err := deps.escalationFacts(subdir)
		if err != nil {
			return false
		}
		if !found || facts.Decision != shedadapters.CirclingAccept {
			return false
		}
		output.Ok(out, map[string]any{
			"slug":     slug,
			"decision": string(decision),
			"row":      entry.Producer,
			"round":    facts.Round,
			"settled":  true,
			"note": fmt.Sprintf("round %d at %s is already accepted and the run is %s at %s, so the round is settled and needs nothing",
				facts.Round, entry.Producer, st.State, st.CurrentProducer),
		})
		return true
	}
	return false
}

// grantExtraRound records the segment's extra round past the hard cap for the escalated round at subdir of row.
// It returns the round the grant was recorded at and recorded true once it records it,
// and the refusal where the round's facts leave the extra round closed.
// A grant the escalated round already holds stands where no decision is recorded for it:
// nothing is recorded and no refusal returns.
func grantExtraRound(deps circlingDeps, subdir, row, slug string) (round int, recorded bool, refusal string) {
	facts, found, err := deps.escalationFacts(subdir)
	switch {
	case errors.Is(err, shedadapters.ErrEscalationMalformed):
		return 0, false, fmt.Sprintf("%s; %s", err, circlingWayMalformed)
	case err != nil:
		return 0, false, fmt.Sprintf("%s; %s", err, circlingWayRetry)
	case !found:
		return 0, false, fmt.Sprintf("the latest judged round at %s is not escalated; %s", row, circlingWayNot)
	}
	if facts.GrantedHere() && facts.Decision == "" {
		return 0, false, ""
	}
	if open, closed := arbiterstop.ExtraRoundOpen(facts); !open {
		return 0, false, fmt.Sprintf("no extra round past the hard cap is open at %s: %s; %s", row, closed, fmt.Sprintf(circlingWayExtraRound, slug))
	}
	round, err = deps.grantExtraRound(subdir)
	if err != nil {
		return 0, false, fmt.Sprintf("%s; %s", err, circlingWayRetry)
	}
	return round, true, ""
}

// finalizeCirclingVerb settles a run halted at Finalize after its fix reviews ran out of rounds.
// accept marks the fixer's change accepted in Finalize's attempt record;
// it commits the change description with the open findings appended, for the change to land as it stands.
// Only the run's parent may settle this halt, so the run's arbiter is refused like any other session of the run.
func finalizeCirclingVerb(out io.Writer, slug string, deps circlingDeps, decision shedadapters.CirclingDecision, st shedengine.Status, refuse func(format string, args ...any) int) int {
	if deps.arbiterCaller {
		return refuse("the caller is the run's arbiter, and only the run's parent settles the halt at %s; %s", st.CurrentProducer, circlingWayArbiterDone)
	}
	if refusal := circlingCallerRefusal(deps); refusal != "" {
		return refuse("%s", refusal)
	}
	if decision != shedadapters.CirclingAccept {
		return refuse("the run is halted at %s, where only accept settles fix reviews that ran out of rounds; %s", st.CurrentProducer, fmt.Sprintf(circlingWayFinalize, slug))
	}
	err := deps.acceptFinalize(rowEntry(st.History, st.CurrentProducer))
	switch {
	case errors.Is(err, landingshed.ErrNoFixReviewHalt):
		return refuse("the run is halted at %s, but not after its fix reviews ran out of rounds; %s", st.CurrentProducer, circlingWayNotAtHalt)
	case err != nil:
		return refuse("%s; %s", err, circlingWayRetry)
	}
	deps.recordEvent.settle(slug, "circling accept: "+st.CurrentProducer+" fix reviews accepted as they stand", deps.why)
	return output.Ok(out, map[string]any{
		"slug":     slug,
		"decision": string(decision),
		"row":      st.CurrentProducer,
		"resume":   "lym loom resume",
	})
}

// circlingCallerRefusal returns the refusal of a caller that is not the run's parent, and "" for one that is.
// The parent is the operator's own unnamed shell or an orch on the run's beam chain.
// The check guards against a mistaken call, not a forged strand name.
func circlingCallerRefusal(deps circlingDeps) string {
	if deps.strandName == "" {
		return ""
	}
	chain, err := admissibleOrchs(deps.strandName, deps.orchChain, deps.parent)
	if err != nil {
		return decisionParentUnresolved(deps.strandName, err)
	}
	if onChain(chain, deps.strandName) {
		return ""
	}
	parent, err := deps.parent()
	if err != nil {
		return decisionParentUnresolved(deps.strandName, err)
	}
	ask := ""
	if parent.Name != "" {
		ask = fmt.Sprintf("ask %s to run the verb; ", parent.Name)
	}
	return fmt.Sprintf("the caller %q is a task session, and only the run's parent settles this stop; way forward: %sthe operator's own unnamed shell may always run it", deps.strandName, ask)
}

// settlerRefusal returns the refusal of a caller that may not settle the stop at row, and "" when it may.
// The run's arbiter may settle the stop only while its in-flight marker stands before its deadline.
// The run's parent outranks the arbiter and may always settle it; any other caller is refused.
// overrides reports that the parent settles over a standing hold, whose marker hold is:
// its call then ends that attempt, so the arbiter's verdict never races the parent's decision.
func settlerRefusal(deps circlingDeps, row string) (refusal string, hold sheddriver.AttemptMarker, overrides bool) {
	if deps.arbiterCallerErr != nil {
		return fmt.Sprintf("read the run's reed geometry to tell whether the caller is the run's arbiter: %s; %s", deps.arbiterCallerErr, circlingWayRetry), hold, false
	}
	if !deps.arbiterCaller {
		if refusal := circlingCallerRefusal(deps); refusal != "" {
			return refusal, hold, false
		}
	}
	marker, found, err := deps.arbiterHold()
	if err != nil {
		return fmt.Sprintf("read the run's arbiter marker: %s; %s", err, circlingWayRetry), hold, false
	}
	held := found && deps.now().Before(marker.Deadline)
	switch {
	case deps.arbiterCaller && !held:
		return fmt.Sprintf("the caller is the run's arbiter, but no arbiter attempt holds the stop at %s, so the run's parent holds it; %s", row, circlingWayArbiterDone), hold, false
	case !deps.arbiterCaller && held:
		return "", marker, true
	}
	return "", hold, false
}

// endArbiterAttemptAt ends the arbiter attempt marker names in the run at target.
// markerPath is the run's in-flight marker.
// It marks the attempt overridden, then stops its strand:
// the one marker names, or the one the arbiter's call has recorded in the in-flight marker since.
// concluded is the verdict of a conclusion the attempt had saved before the mark landed, empty when it had none.
func endArbiterAttemptAt(target *lymcwd.Location, markerPath string, marker sheddriver.AttemptMarker) (concluded string, err error) {
	dir := shedrun.ArbiterAttemptDir(target, shedrun.SelfRunID, marker.Attempt)
	if err := loomengine.MarkArbiterOverridden(dir); err != nil {
		return "", err
	}
	guid := marker.StrandGUID
	current, found, err := sheddriver.ReadAttemptMarker(markerPath)
	if err != nil {
		return "", err
	}
	if found && current.Attempt == marker.Attempt && current.StrandGUID != "" {
		guid = current.StrandGUID
	}
	if guid != "" {
		runner, err := pairShuttleRunner(target)
		if err != nil {
			return "", err
		}
		if err := runner.StopStrand(guid); err != nil {
			return "", err
		}
	}
	envelope, settled, err := sheddriver.ReadAttemptEnvelope[loomengine.ArbiterEnvelope](dir)
	if err != nil || !settled || envelope.Cause == sheddriver.CauseOverridden {
		return "", err
	}
	return envelope.Verdict, nil
}

// circlingState holds the task slug and the dependencies the circling verbs use to settle an escalation.
type circlingState struct {
	deps circlingDeps
	slug string
}

// recordCircling returns the recorder of a circling decision into a segment's run directory under reviewsDir.
// A decision that names findings to rule in scope is recorded as a continue carrying that ruling.
func recordCircling(reviewsDir string) func(subdir string, decision shedadapters.CirclingDecision, inScope []string) (int, shedadapters.EscalationCause, error) {
	return func(subdir string, decision shedadapters.CirclingDecision, inScope []string) (int, shedadapters.EscalationCause, error) {
		if len(inScope) == 0 {
			return shedadapters.RecordCirclingDecision(filepath.Join(reviewsDir, subdir), decision)
		}
		return shedadapters.RecordInScopeContinue(filepath.Join(reviewsDir, subdir), inScope)
	}
}

// preRun resolves the review target of the invoked verb and wires the dependencies that the verb runs against.
func (s *circlingState) preRun(cmd *cobra.Command, args []string) error {
	if cmd.Name() == circlingGroup {
		return nil
	}
	ctx := cmd.Context()
	out := cmd.OutOrStdout()

	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		output.Err(out, err.Error())
		clihelp.Abort(ctx, 1)
		return nil
	}
	location, err := lymcwd.Resolve(cwd)
	if err != nil {
		output.Err(out, err.Error())
		clihelp.Abort(ctx, 1)
		return nil
	}
	slug := ""
	if len(args) >= 1 {
		slug = args[0]
	}
	target, err := resolveReviewTarget(circlingGroup, cmd.Name(), location, slug, defaultReviewTargetDeps())
	if err != nil {
		output.Err(out, err.Error())
		clihelp.Abort(ctx, 1)
		return nil
	}
	s.slug = target.WorktreeName
	strand := os.Getenv(agentname.StrandNameEnv)
	arbiterCaller := false
	var arbiterCallerErr error
	if strand != "" {
		if geometry, err := hubgeom.ReedGeometry(target); err != nil {
			arbiterCallerErr = err
		} else {
			arbiterCaller = isArbiterStrandOfRun(geometry, strand)
		}
	}
	markerPath := shedrun.ArbiterMarker(target, shedrun.SelfRunID)
	statusPath := shedrun.StatusFile(target, shedrun.SelfRunID)
	statusLock := shedrun.StatusLock(target, shedrun.SelfRunID)
	reviewsDir := loomengine.LoomReviewsDir(target)
	s.deps = circlingDeps{
		readStatus:    circlingStatusReader(statusPath, statusLock),
		bouncerSubdir: loomrecipe.BouncerRunSubdir,
		record:        recordCircling(reviewsDir),
		latestRound: func(subdir string) (int, error) {
			return shedadapters.LatestRound(filepath.Join(reviewsDir, subdir))
		},
		escalationPending: func(subdir string) (bool, error) {
			_, _, pending, err := shedadapters.PendingEscalation(filepath.Join(reviewsDir, subdir))
			return pending, err
		},
		hardCap: func(row string) (int, string, error) {
			seed, found, err := shedrun.ReadSeed(target, shedrun.SelfRunID)
			if err != nil {
				return 0, "", err
			}
			return perchHardCap(target, resolveSeedRecipe(seed, found), row)
		},
		grantedHardCap: func(subdir string, hardCap int) (int, error) {
			return shedadapters.GrantedHardCap(filepath.Join(reviewsDir, subdir), hardCap)
		},
		grantExtraRound: func(subdir string) (int, error) {
			return shedadapters.RecordHardCapGrant(filepath.Join(reviewsDir, subdir), time.Now())
		},
		acceptFinalize: func(entry int) error {
			taskHead := func() (string, error) {
				f, err := fabricengine.Open(target)
				if err != nil {
					return "", err
				}
				return f.HeadSHA()
			}
			if err := landingshed.AcceptFixReview(loomengine.LoomDurableDir(target), entry, summaryparser.Path(loomengine.LandingDir(target)), taskHead); err != nil {
				return err
			}
			description := filepath.Join(loomengine.LandingDirRel(), summaryparser.FileName)
			_, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), target, []string{description}, fmt.Sprintf("loom: accept the fixer change Finalize's fix reviews did not approve, for %s", seedSlug(target.WorktreeName)), fabricengine.EnvSyncOptions())
			return err
		},
		escalationFacts: func(subdir string) (shedadapters.EscalationFacts, bool, error) {
			return shedadapters.ReadEscalationFacts(filepath.Join(reviewsDir, subdir))
		},
		strandName: strand,
		parent: func() (hubgeom.Parent, error) {
			recipe, err := seedRecipe(target)
			if err != nil {
				return hubgeom.Parent{}, err
			}
			return decisionParent(target, runRecordOf(target, recipe), orchcli.OrchLive)
		},
		orchChain: func() ([]hubgeom.Parent, error) {
			recipe, err := seedRecipe(target)
			if err != nil {
				return nil, err
			}
			return decisionOrchChain(target, runRecordOf(target, recipe))
		},
		arbiterCaller:    arbiterCaller,
		arbiterCallerErr: arbiterCallerErr,
		arbiterHold: func() (sheddriver.AttemptMarker, bool, error) {
			return sheddriver.ReadAttemptMarker(markerPath)
		},
		endArbiterAttempt: func(marker sheddriver.AttemptMarker) (string, error) {
			return endArbiterAttemptAt(target, markerPath, marker)
		},
		decisionPending: func(subdir string) (bool, error) {
			return shedadapters.PendingCirclingDecision(filepath.Join(reviewsDir, subdir))
		},
		now:         time.Now,
		recordEvent: hubEventWriter(location.HubPath),
	}
	return nil
}

// perchHardCap returns the hard cap of the Bouncer row's perch and the way forward that raises it.
// Every perch's cap is in loom.yaml, a darn run's Code-Review perch's included, except the plan and discussion perches'.
// The plan perch's cap is arras.plan.hard_max_bounces, or loom.review.hard_max_bounces while that is 0.
// The discussion perch's cap is motif.discussion.hard_max_bounces, or loom.review.hard_max_bounces while that is 0.
// The Code-Review cap of a run of recipe is that of the run profile the task's risk level picks, where it sets one,
// and the way forward then raises it in that profile.
// The Harden-Bouncer row's cap is hardener.hard_max_bounces.
func perchHardCap(location *lymcwd.Location, recipe, row string) (int, string, error) {
	if row == loomshed.NameHardenBouncer {
		return hardenHardCap(location)
	}
	dirs := fabricengine.ConfigDirs(location)
	perch, ok := loomPerches[row]
	if !ok {
		return 0, "", fmt.Errorf("loom: %s is a Bouncer row with no hard-cap source, so this lym build is broken", row)
	}
	cfg, err := loomengine.LoadConfig(dirs, "loom")
	if err != nil {
		return 0, "", err
	}
	if perch == loomengine.PerchPlan {
		tapestry, err := loomengine.LoadTapestryConfig(dirs, loomengine.ArrasModule)
		if err != nil {
			return 0, "", err
		}
		cfg = cfg.WithTapestry(tapestry)
	}
	if perch == loomengine.PerchCode {
		layered, riskRaise, err := withHubRiskBudget(location, recipe, cfg)
		if err != nil {
			return 0, "", err
		}
		if riskRaise != "" {
			return layered.Caps(perch).Hard, riskRaise, nil
		}
		cfg = layered
	}
	caps := cfg.Caps(perch)
	owner := loomengine.ConfigSpec()
	switch caps.HardKey {
	case reviewbudget.HardKey(string(loomengine.PerchPlan)):
		owner = loomengine.TapestryConfigSpec()
	case reviewbudget.HardKey(string(loomengine.PerchDiscussion)):
		owner = loomengine.MotifConfigSpec()
	}
	raise, err := reviewbudget.Route(dirs, owner, caps.HardKey)
	if err != nil {
		return 0, "", err
	}
	return caps.Hard, raise, nil
}

// circlingStatusReader returns a reader of the status file at statusPath under the lock at statusLock.
// Absence is decided by the committed status file alone.
// The lock sits in the untracked scratch tree,
// so a fresh checkout of a task branch lacks it even while its run is awaiting,
// and a missing lock directory is created rather than read as a missing run.
func circlingStatusReader(statusPath, statusLock string) reviewStatusReader {
	return func() (shedengine.Status, bool, error) {
		if _, err := os.Stat(statusPath); errors.Is(err, fs.ErrNotExist) {
			return shedengine.Status{}, false, nil
		}
		if err := os.MkdirAll(filepath.Dir(statusLock), 0o755); err != nil {
			return shedengine.Status{}, false, fmt.Errorf("create the status lock directory: %w", err)
		}
		return state.ReadJSON[shedengine.Status](statusPath, statusLock)
	}
}

// circlingCmd builds the `circling` subtree.
func (c *loomCLI) circlingCmd() *cobra.Command {
	st := &circlingState{}

	group := &cobra.Command{
		Use:   circlingGroup,
		Short: "settle a review segment's escalation: accept or continue",
		Long: `circling holds the verbs through which the run's parent settles a review segment
that escalated a round, because its judge found the rounds circling (a circling
escalation), because a design-wrong finding is still open at the perch's hard
cap (a hard-cap escalation), or because the review budget was spent and the
soft-cap rule could not settle the round (a budget escalation), or because a
review finding the review cannot settle itself is open (a decision escalation),
or because the review target stayed unchanged for the configured number of
rounds in a row (a stalemate escalation).

Each verb takes an optional slug naming the task worktree. A task worktree
addresses itself; from the prime the slug is required. A verb records the
decision for the escalated round, with the escalation's cause, and nothing
else: run "lym loom resume" in the task worktree afterwards to resume the run.
The run's parent is the operator's own unnamed shell or an orch on the run's
beam chain; at a stop any other session is refused, but for the run's arbiter,
whose call passes only while its attempt holds a review's stop. The parent outranks
the arbiter: a call while the arbiter judges the stop records the decision and
then ends the arbiter's attempt, so the run's driver hands the stop on at
once. A second decision for the same round is refused.

Example:
  lym loom circling accept <slug>
  lym loom circling continue <slug>`,
		RunE:              clihelp.GroupRunE,
		PersistentPreRunE: st.preRun,
	}

	var inScope []string
	var why string
	var extraRound bool
	verb := func(decision shedadapters.CirclingDecision, short, long string) *cobra.Command {
		cmd := &cobra.Command{
			Use:         string(decision) + " [<slug>]",
			Short:       short,
			Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
			Long:        long,
			Args:        cobra.MaximumNArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				deps := st.deps
				deps.why = why
				deps.extraRound = extraRound
				clihelp.SetExit(cmd.Context(), circlingVerb(cmd.OutOrStdout(), st.slug, deps, decision, inScope))
				return nil
			},
		}
		cmd.Flags().StringVar(&why, whyFlag, "", whyFlagHelp)
		return cmd
	}

	accept := verb(shedadapters.CirclingAccept, "accept the escalated review loop as it stands and let the run proceed", `Can be used to let a run move past a review that will not settle, taking the work as it stands.

It accepts the round the Bouncer escalated, whatever the cause. On resume the
segment is settled as approved and the run goes on. The
perch's hard cap never refuses it, and neither does an open BLOCKING finding,
a red live gate or an input that could not be read.
It resumes nothing itself: run "lym loom resume" in the task worktree.
An accept on a round already accepted, once the run has left it, answers ok
with "settled": the round needs nothing more.

accept also settles a run halted at Finalize after its fix reviews ran out
of rounds: it appends the open findings to the change description, commits
it, and on resume Finalize lands the fixer's change as it stands.

Example:
  lym loom circling accept <slug>`)

	cont := verb(shedadapters.CirclingContinue, "run another review round after an escalation", `Can be used to give an escalated review more rounds when its work is not yet good enough to accept.

It records the parent's decision on an escalated round of any cause. On resume the Bouncer sends the segment back for another round. It runs one more
round only below the perch's hard cap, which a granted extra round raises to one past the granted round in the generation that granted it, and is refused at or past it, where
"accept" or raising the hard cap is the way forward. It resumes nothing
itself: run "lym loom resume" in the task worktree.

--in-scope <finding-id> (repeatable) answers a decision escalation by ruling
a finding of the round's review in scope: a decision-class finding, or a design
finding the round's fixer handed to the parent, that the task's record
already asks for, so the next round carries it as fixer work. It is
refused on any other cause, unless the segment holds its extra round past
the hard cap, and for an id the review holds no such finding under.

--extra-round is open only on an undecided round at or past the hard cap with an open BLOCKING
finding and every input read, in a segment that holds no grant yet.
A grant the round already holds stands, and the flag then goes on to the continue.

Example:
  lym loom circling continue <slug>
  lym loom circling continue <slug> --in-scope f2
  lym loom circling continue <slug> --extra-round`)
	cont.Flags().StringArrayVar(&inScope, "in-scope", nil, "a finding of the escalated round that the parent rules on, decision-class or handed over by the fixer, which the task's record already asks for and the next round's fixer takes")
	cont.Flags().BoolVar(&extraRound, "extra-round", false, "grant the segment its one extra round past the perch's hard cap, then continue below the raised cap")

	group.AddCommand(accept, cont)
	return group
}
