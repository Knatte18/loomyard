// budget.go holds the arbiter call's side of a review escalation of cause budget:
// the facts its prompt names, the check of the decision the arbiter recorded,
// and the board note an accept over deferred findings leaves at a closed scope.

package shedarbiter

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/arbiterstop"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// deferredNoteSlugPrefix caps how much of the task slug opens a deferred-findings note's slug.
// The cap keeps the prefix, the marker and the hash within the board's slug length.
const deferredNoteSlugPrefix = 16

// budgetFacts returns the escalation facts of the call's stop, and whether the stop awaits an escalation of cause budget.
// An error is a malformed escalation record or a circling decision that does not read.
func (c *Call) budgetFacts() (shedadapters.EscalationFacts, bool, error) {
	if c.status.State != shedengine.StateAwaiting || c.deps.Stop.EscalationFacts == nil {
		return shedadapters.EscalationFacts{}, false, nil
	}
	facts, found, err := c.deps.Stop.EscalationFacts(c.status.CurrentProducer)
	if err != nil || !found || facts.Cause != shedadapters.EscalationBudget {
		return shedadapters.EscalationFacts{}, false, err
	}
	return facts, true, nil
}

// budgetPromptFacts renders the budget facts the arbiter's prompt names at level.
// They are the round's inputs, live gate, open BLOCKING entries, deferrals and spent continue.
// They end with which options the rules leave open.
// Facts that do not read are named as an unread input, which the rules hand on.
func (c *Call) budgetPromptFacts(level dobbyengine.AutonomyLevel) string {
	facts, budget, err := c.budgetFacts()
	switch {
	case err != nil:
		return fmt.Sprintf("- Inputs: the escalation's facts could not be read: %v.\n- Accept: closed.\n- Continue: closed.", err)
	case !budget:
		return AbsentPath
	}
	ruling := arbiterstop.RuleBudget(level, facts)
	inputs := "every input read"
	if facts.Unreadable != "" {
		inputs = "could not be read: " + facts.Unreadable
	}
	live := "green"
	if facts.LiveRed {
		live = "red"
	}
	deferred := make([]string, len(facts.Deferred))
	for i, finding := range facts.Deferred {
		deferred[i] = fmt.Sprintf("%s (%s), deferred because: %s", finding.ID, finding.Summary, finding.Reason)
	}
	spent := "not spent"
	if facts.ContinueSpent {
		spent = "spent"
	}
	lines := []string{
		fmt.Sprintf("- Escalated round: %d; review `%s`, ledger `%s`, fixer report `%s`.", facts.Round, facts.ReviewPath, facts.LedgerPath, facts.FixerReportPath),
		"- Inputs: " + inputs + ".",
		"- Live gate: " + live + ".",
		"- Open BLOCKING ledger entries: " + joinOrNone(facts.OpenBlocking, ", ") + ".",
		"- BLOCKING findings the round's fixer report defers: " + joinOrNone(deferred, "; ") + ".",
		"- The segment's one continue past a spent budget: " + spent + ".",
		"- Accept: " + openOrClosed(ruling.MayAccept) + ".",
		"- Continue: " + openOrClosed(ruling.MayContinue) + ".",
	}
	for _, closed := range ruling.Closed {
		lines = append(lines, "- "+closed+".")
	}
	return strings.Join(lines, "\n")
}

// budgetPrecondition returns why the decision recorded at the call's budget escalation is one the budget rules close.
// It returns "" when the rules leave it open, and for a stop that is no budget escalation.
func (c *Call) budgetPrecondition() string {
	facts, budget, err := c.budgetFacts()
	if err != nil {
		return fmt.Sprintf("the escalation's facts could not be read: %v", err)
	}
	if !budget {
		return ""
	}
	ruling := arbiterstop.RuleBudget(c.deps.Stop.AutonomyLevel(), facts)
	refused := (facts.Decision == shedadapters.CirclingAccept && !ruling.MayAccept) || (facts.Decision == shedadapters.CirclingContinue && !ruling.MayContinue)
	if !refused {
		return ""
	}
	return fmt.Sprintf("the %s recorded for round %d is one the budget rules close (%s)", facts.Decision, facts.Round, strings.Join(ruling.Closed, "; "))
}

// withdrawClosedDecision withdraws the decision pending at the call's budget escalation when the budget rules close it,
// so no resume applies it and the run's parent can record its own.
// It returns the sentence a hand-on's question ends with, empty when there was nothing to withdraw.
// A stop whose facts do not read is not known to be a budget escalation, and its decision is left alone.
// An attempt that already saved its envelope is left alone: a decision recorded since then is not the arbiter's.
func (c *Call) withdrawClosedDecision(attempt loomengine.ArbiterAttempt) (string, error) {
	if c.status.State != shedengine.StateAwaiting {
		return "", nil
	}
	_, settled, err := loomengine.ReadArbiterEnvelope(loomengine.ArbiterEnvelopePath(attempt.Dir))
	if err != nil || settled {
		return "", err
	}
	if _, budget, _ := c.budgetFacts(); !budget || c.budgetPrecondition() == "" {
		return "", nil
	}
	producer := c.status.CurrentProducer
	pending, err := c.deps.PendingCirclingDecision(producer)
	if err == nil {
		if !pending {
			return "", nil
		}
		err = c.deps.WithdrawCirclingDecision(producer)
	}
	if err != nil {
		return fmt.Sprintf(" The recorded circling decision is not one the budget rules leave open and could not be withdrawn (%v); do not run `lym loom resume` until its decision file is removed.", err), nil
	}
	return " The recorded circling decision was withdrawn, since the budget rules do not leave it open; record your own with `lym loom circling`.", nil
}

// DeferredNote returns the board note a resume over an accepted budget escalation leaves, or nil when it leaves none.
// It leaves one only where the task's scope is closed and the accepted round holds open BLOCKING findings,
// so the findings its fixer deferred are filed for a new task instead of landing unrecorded.
// An error is a facts or scope read that failed.
func (c *Call) DeferredNote() (*sheddriver.ArbiterNote, error) {
	facts, budget, err := c.budgetFacts()
	if err != nil || !budget || facts.Decision != shedadapters.CirclingAccept || len(facts.OpenBlocking) == 0 {
		return nil, err
	}
	closed, err := c.deps.ScopeClosed(c.status.CurrentProducer)
	if err != nil || !closed {
		return nil, err
	}
	slug := c.deps.Prompt.Slug
	producer := c.status.CurrentProducer
	var body strings.Builder
	fmt.Fprintf(&body, "Run %s accepted round %d at %s past its spent review budget with BLOCKING findings open.\n", c.in.RunID, facts.Round, producer)
	fmt.Fprintf(&body, "The round's fixer deferred them, and the task's scope was closed, so they are filed here for a new task.\n\n")
	fmt.Fprintf(&body, "Open BLOCKING ledger entries: %s.\n\n", strings.Join(facts.OpenBlocking, ", "))
	body.WriteString("Deferred findings:\n\n")
	for _, finding := range facts.Deferred {
		fmt.Fprintf(&body, "- %s: %s Deferred because: %s\n", finding.ID, finding.Summary, finding.Reason)
	}
	return &sheddriver.ArbiterNote{
		Slug:  deferredNoteSlug(slug, producer, facts.Round),
		Title: fmt.Sprintf("%s: BLOCKING findings deferred at %s round %d", slug, producer, facts.Round),
		Body:  body.String(),
	}, nil
}

// deferredNoteSlug returns the board slug of the deferred-findings note of round at producer in task slug.
// It is the same for every filing of one settle, so a second filing rewrites the first.
func deferredNoteSlug(slug, producer string, round int) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%d", slug, producer, round))
	prefix := slug
	if len(prefix) > deferredNoteSlugPrefix {
		prefix = strings.TrimRight(prefix[:deferredNoteSlugPrefix], "-")
	}
	return fmt.Sprintf("%s-deferred-%x", prefix, sum[:3])
}

// joinOrNone joins items with sep, or returns "none" for no items.
func joinOrNone(items []string, sep string) string {
	if len(items) == 0 {
		return AbsentPath
	}
	return strings.Join(items, sep)
}

// openOrClosed names an option's state.
func openOrClosed(open bool) string {
	if open {
		return "open"
	}
	return "closed"
}
