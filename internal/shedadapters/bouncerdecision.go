// bouncerdecision.go routes a judged round to the run's parent when its review holds a finding the parent rules on:
// a finding of class decision, or a design finding the round's fixer handed to the parent.
// It escalates with cause decision, settles the parent's recorded answer and keeps the carry-over's decision snapshot.

package shedadapters

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/agentdirs"
	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// DecisionHaltPrefix opens the Reason of a halt that only the run's parent may settle.
// A caller that must tell such a halt from any other Stuck reads the Reason for it.
const DecisionHaltPrefix = "decision halt: "

// decisionSnapshot mirrors a decision snapshot file's YAML.
type decisionSnapshot struct {
	Titles []string `yaml:"titles"`
}

// decisionEscalationOpen reports whether round carries an escalation with cause decision that no settled accept has closed.
// It is false while EscalateDecisions is off.
// An unreadable or malformed decision file leaves the escalation open, since it is not a settled accept.
func (b *Bouncer) decisionEscalationOpen(round int) bool {
	if !b.cfg.EscalateDecisions {
		return false
	}
	cause, _, escalated, err := readEscalation(b.cfg.RunDir, round)
	if err != nil || !escalated || cause != EscalationDecision {
		return false
	}
	decision, _, settled, exists, err := readCirclingDecision(b.cfg.RunDir, round)
	if err != nil {
		return true
	}
	return !(exists && settled && decision == CirclingAccept)
}

// reviewFindings returns the findings of round's review.
func (b *Bouncer) reviewFindings(round int) ([]burlerengine.Finding, error) {
	raw, err := os.ReadFile(roundReviewPath(b.cfg.RunDir, round))
	if err != nil {
		return nil, err
	}
	_, findings, err := burlerengine.ParseReview(raw)
	return findings, err
}

// parentFindings returns the findings of round's review that the run's parent rules on, in review order.
// They are the findings of class decision and the design findings the round's fixer handed to the parent.
// It also returns the fixer's reason for each handed finding, keyed by id.
func (b *Bouncer) parentFindings(round int) ([]burlerengine.Finding, map[string]string, error) {
	findings, err := b.reviewFindings(round)
	if err != nil {
		return nil, nil, err
	}
	handed := handedFindings(b.cfg.RunDir, round, findings)
	var ruled []burlerengine.Finding
	for _, finding := range findings {
		if _, isHanded := handed[finding.ID]; isHanded || finding.Class == burlerengine.ClassDecision {
			ruled = append(ruled, finding)
		}
	}
	return ruled, handed, nil
}

// handedFindings returns the reasons for the handed findings of round's review, keyed by id.
// A finding is handed when round's fixer handed it to the run's parent.
// It is also handed when it carries a finding that an earlier round's fixer handed over.
// It then takes the reason at the head of its chain, so a fixer that defers it does not end the hand-over.
// Only an entry of findings counts.
// A round whose fixer-report is absent or does not parse hands none over itself,
// and an earlier review that is absent or does not parse ends a chain.
func handedFindings(runDir string, round int, findings []burlerengine.Finding) map[string]string {
	return withCarriedHanded(runDir, round, findings, handedByRoundsFixer(runDir, round, findings))
}

// handedByRoundsFixer returns the reasons round's fixer gave for the findings it handed to the run's parent, keyed by id.
// Only an entry of findings counts.
// A round whose fixer-report is absent or does not parse has none.
func handedByRoundsFixer(runDir string, round int, findings []burlerengine.Finding) map[string]string {
	content, err := os.ReadFile(agentdirs.Find(roundFixerReportPath(runDir, round)))
	if err != nil {
		return nil
	}
	report, err := burlerengine.ParseFixerReport(content)
	if err != nil {
		return nil
	}
	return burlerengine.HandedToParent(report, findings)
}

// withCarriedHanded returns handed with each finding of round's review added whose carry chain leads to a handed one.
// handed holds the findings round's own fixer handed over, and the map it returns is handed itself once one is added.
func withCarriedHanded(runDir string, round int, findings []burlerengine.Finding, handed map[string]string) map[string]string {
	for _, finding := range findings {
		if _, already := handed[finding.ID]; already {
			continue
		}
		if reason, carried := carriedHandedReason(runDir, round, finding.Carries); carried {
			if handed == nil {
				handed = map[string]string{}
			}
			handed[finding.ID] = reason
		}
	}
	return handed
}

// carriedHandedReason returns the reason an earlier round's fixer gave
// when it handed a finding of a carry chain to the run's parent.
// The chain runs back from round, starting at the earlier finding carried names.
// It reports false when the chain ends at a finding no fixer handed over or at a review that cannot be read.
// It also reports false at a link the parent ruled in scope, since the fixer then took that finding as work.
func carriedHandedReason(runDir string, round int, carried string) (string, bool) {
	for earlier := round - 1; carried != "" && earlier >= 1; earlier-- {
		raw, err := os.ReadFile(agentdirs.Find(roundReviewPath(runDir, earlier)))
		if err != nil {
			return "", false
		}
		_, findings, err := burlerengine.ParseReview(raw)
		if err != nil {
			return "", false
		}
		index := slices.IndexFunc(findings, func(finding burlerengine.Finding) bool { return finding.ID == carried })
		if index < 0 {
			return "", false
		}
		ruledInScope, err := InScopeFindings(runDir, earlier)
		if err != nil || slices.Contains(ruledInScope, carried) {
			return "", false
		}
		if reason, handed := handedByRoundsFixer(runDir, earlier, findings)[carried]; handed {
			return reason, true
		}
		carried = findings[index].Carries
	}
	return "", false
}

// routeDecisions settles a judged round whose review holds a finding the parent rules on, whatever the judge ruled:
// a finding of class decision, or a design finding the round's fixer handed to the parent.
// It reports handled true when it took the round.
// It reports handled false and takes nothing when EscalateDecisions is off;
// the review does not parse or holds no such finding.
// It does the same when the round's escalation or decision file has another cause;
// it does the same for a settled accept.
// A round with no decision yet escalates with cause decision after writing the snapshot of the decision record.
// A soft-cap round over an open BLOCKING entry of another class goes to the parent with cause budget instead.
// With OperatorSettles set, such a round may first be re-judged or followed by another round, with nothing escalated.
// A pending continue or accept is settled.
func (b *Bouncer) routeDecisions(ctx context.Context, round int, verdict bouncerVerdict, ledger ledgerFile, spawned bool) (shedengine.Outcome, shedengine.OutputPointer, error, bool) {
	facts := decisionRouteFacts{escalateDecisions: b.cfg.EscalateDecisions}
	var findings []burlerengine.Finding
	var handed map[string]string
	ptr := shedengine.OutputPointer{Path: ledgerPath(b.cfg.RunDir, round)}
	for {
		switch decideDecisionRoute(facts) {
		case decisionRoutePass:
			return "", shedengine.OutputPointer{}, nil, false
		case decisionRouteReadFindings:
			findings, handed, facts.findingsErr = b.parentFindings(round)
			facts.findingsRead, facts.findingCount = true, len(findings)
		case decisionRouteReadEscalation:
			facts.escalationRead = true
			facts.cause, _, facts.escalated, facts.escalationErr = readEscalation(b.cfg.RunDir, round)
		case decisionRouteReadDecision:
			facts.decisionRead = true
			facts.decision, facts.decisionCause, facts.settled, facts.decided, facts.decisionErr = readCirclingDecision(b.cfg.RunDir, round)
		case decisionRouteDegradeUnreadable:
			outcome, degraded, err := b.degrade(ctx, fmt.Sprintf("shedadapters: bouncer circling decision for round %d is unreadable: %v; way forward: fix or delete %s, then run `lym loom start` to resume the round", round, facts.decisionErr, circlingDecisionPath(b.cfg.RunDir, round)), "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "cause", facts.decisionErr)
			return outcome, degraded, err, true
		case decisionRouteEscalate:
			if !facts.escalated {
				if b.cfg.OperatorSettles {
					if outcome, held, err, handled := b.holdBeforeOperator(ctx, round, verdict, ledger, ptr); handled {
						return outcome, held, err, true
					}
				}
				logger.Info("shedadapters: bouncer escalating a decision-class finding to the parent", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "verdict", verdict, "spawned", spawned)
			}
			outcome, escalatedPtr, err := b.escalateUndecided(round, verdict, ledger, findings, handed, ptr)
			return outcome, escalatedPtr, err, true
		case decisionRouteContinue:
			outcome, continued, err := b.settleDecisionContinue(ctx, round, verdict, ledger, ptr)
			return outcome, continued, err, true
		case decisionRouteAccept:
			// An operator-settled round records its accept only once nothing holds it, so a resume settles it as it is.
			if b.cfg.OperatorSettles {
				outcome, accepted, err := b.acceptRound(round, ptr)
				return outcome, accepted, err, true
			}
			outcome, accepted, err := b.settleDecisionAccept(ctx, round, verdict, ledger, ptr)
			return outcome, accepted, err, true
		}
	}
}

// holdBeforeOperator keeps a round from passing to the operator while another judgment or round can improve it.
// It re-judges a round whose judgment is refused, at a spent budget too.
// It starts the next round over an open BLOCKING entry of a class other than decision outside the soft-cap window.
// It reports handled false for a round that may pass.
func (b *Bouncer) holdBeforeOperator(ctx context.Context, round int, verdict bouncerVerdict, ledger ledgerFile, ptr shedengine.OutputPointer) (shedengine.Outcome, shedengine.OutputPointer, error, bool) {
	refusal := b.decisionRefusal(round, verdict, ledger, CirclingAccept)
	if refusal != "" {
		outcome, rejudged, err := b.rejudge(ctx, round, verdict, refusal)
		return outcome, rejudged, err, true
	}
	if verdict != verdictConverged && len(openBlockingKeysOf(ledger, burlerengine.ClassDecision)) > 0 && !b.softCapWindowOpen(round) {
		b.ensureFocus(round + 1)
		return shedengine.Stuck, ptr, nil, true
	}
	return "", shedengine.OutputPointer{}, nil, false
}

// escalateUndecided escalates round with cause decision after writing its snapshot.
// A CONTINUE or CIRCLING round in the soft-cap window escalates with cause budget instead.
// That applies when its ledger holds an open BLOCKING entry of a class other than decision, or cannot be read.
// No automatic accept passes such a round, and the detail names the findings the parent rules on.
// A judgment that does not stand keeps cause decision, whose detail shows the refusal and whose accept meets it.
// So does a CONVERGED verdict, and a round whose fixer handed a design finding over, in handed,
// so that the fixer's reason and the in-scope route reach the parent.
// A round that already carries the escalation record returns the same Awaiting.
func (b *Bouncer) escalateUndecided(round int, verdict bouncerVerdict, ledger ledgerFile, findings []burlerengine.Finding, handed map[string]string, ptr shedengine.OutputPointer) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := writeDecisionSnapshot(b.cfg.RunDir, round, b.cfg.DecisionRecordPath); err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): %w; way forward: make the named path writable, then run `lym loom start`, which re-escalates the round", b.cfg.Name, bouncerEngineLabel, err)
	}
	refusal := b.decisionRefusal(round, verdict, ledger, CirclingAccept)
	if refusal == "" && verdict != verdictConverged && len(handed) == 0 && b.softCapWindowOpen(round) {
		if detail, unreadable := b.blockingEscalationDetail(round, burlerengine.ClassDecision); detail != "" {
			ids := make([]string, len(findings))
			for i, finding := range findings {
				ids[i] = finding.ID
			}
			detail += fmt.Sprintf("; the review also holds findings the parent rules on (%s)", strings.Join(ids, ", "))
			return b.escalateWith(round, EscalationBudget, detail, unreadable, ptr)
		}
	}
	return b.escalateDecision(round, refusal, false, ptr)
}

// settleDecisionContinue acts on a pending continue recorded for a decision escalation.
// A continue passes nothing, so only the dropped-key check applies: a refusal re-judges the round.
// Otherwise a continue at or past the hard cap is retired and the round escalates again;
// below it the next round starts.
func (b *Bouncer) settleDecisionContinue(ctx context.Context, round int, verdict bouncerVerdict, ledger ledgerFile, ptr shedengine.OutputPointer) (shedengine.Outcome, shedengine.OutputPointer, error) {
	facts := decisionContinueFacts{refusal: b.decisionRefusal(round, verdict, ledger, CirclingContinue)}
	for {
		switch decideDecisionContinue(facts) {
		case decisionContinueRejudge:
			return b.rejudge(ctx, round, verdict, facts.refusal)
		case decisionContinueReadHardCap:
			facts.capRead, facts.atHardCap = true, b.atHardCap(round)
		case decisionContinueRetire:
			if err := b.retireContinue(round); err != nil {
				return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): retire the continue decision of round %d at the hard cap: %w; way forward: make the named path writable, then run `lym loom start`, which re-escalates the round", b.cfg.Name, bouncerEngineLabel, round, err)
			}
			return b.escalateDecision(round, b.decisionRefusal(round, verdict, ledger, CirclingAccept), false, ptr)
		case decisionContinueNextRound:
			b.ensureFocus(round + 1)
			ptr.BudgetExempt = b.budgetReached(round)
			return shedengine.Stuck, ptr, nil
		}
	}
}

// settleDecisionAccept acts on a pending accept recorded for a decision escalation.
// An admitted accept passes the round.
// The exception is a CONTINUE or CIRCLING verdict whose ledger holds an open BLOCKING entry of another class.
// Such an accept rules only on the decision findings and passes nothing else.
// Outside the soft-cap window that round runs another round.
// Inside it the accept is retired and the round escalates with cause budget, which no automatic accept passes.
// A refused accept is re-judged while budget is left;
// at the budget below the hard cap it is retired and the round escalates again.
// At the budget at or past the hard cap the judge outputs and the round's fix verification are archived,
// and the run halts, so a resume re-judges the round under the recorded accept.
func (b *Bouncer) settleDecisionAccept(ctx context.Context, round int, verdict bouncerVerdict, ledger ledgerFile, ptr shedengine.OutputPointer) (shedengine.Outcome, shedengine.OutputPointer, error) {
	facts := decisionAcceptFacts{
		refusal:  b.decisionRefusal(round, verdict, ledger, CirclingAccept),
		verdict:  verdict,
		openKeys: openBlockingKeysOf(ledger, burlerengine.ClassDecision),
	}
	for {
		switch decideDecisionAccept(facts) {
		case decisionAcceptHold:
			return b.holdAcceptOverOpenEntries(round, facts.openKeys, ptr)
		case decisionAcceptPass:
			return b.acceptRound(round, ptr)
		case decisionAcceptReadBudget:
			facts.budgetRead, facts.budgetReached = true, b.budgetReached(round)
		case decisionAcceptRejudge:
			return b.rejudge(ctx, round, verdict, facts.refusal)
		case decisionAcceptReadHardCap:
			facts.capRead, facts.atHardCap = true, b.atHardCap(round)
		case decisionAcceptRetire:
			if err := b.retireContinue(round); err != nil {
				return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): retire the accept decision of round %d held by a refusal: %w; way forward: make the named path writable, then run `lym loom start`, which re-escalates the round", b.cfg.Name, bouncerEngineLabel, round, err)
			}
			return b.escalateDecision(round, facts.refusal, true, ptr)
		case decisionAcceptHalt:
			return b.haltHeldAccept(ctx, round, facts.refusal)
		}
	}
}

// haltHeldAccept halts the run over a recorded accept that refusal holds at the budget and the hard cap.
// It archives the round's judge outputs and fix verification first, so the next call judges the round again.
func (b *Bouncer) haltHeldAccept(ctx context.Context, round int, refusal string) (shedengine.Outcome, shedengine.OutputPointer, error) {
	retired := append(judgeOutputs(b.cfg.RunDir, round), verificationPath(b.cfg.RunDir, round))
	if err := archiveStaleOutputs(retired, b.cfg.Now); err != nil {
		return b.degrade(ctx, "shedadapters: bouncer failed to archive a held accept's judge outputs", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "cause", err)
	}
	reason := fmt.Sprintf("%sbouncer %s: round %d's recorded accept is held by a refusal at the budget and the perch's hard cap (%s); way forward: run `lym loom resume`, whose next Call re-judges the round under the recorded accept", DecisionHaltPrefix, b.cfg.Name, round, refusal)
	return shedengine.Stuck, shedengine.OutputPointer{Reason: reason, Halt: true}, nil
}

// holdAcceptOverOpenEntries holds a recorded accept that the ledger's open BLOCKING entries of another class outrule.
// keys names those entries.
// Outside the soft-cap window the next round starts so the fixer fixes them.
// Inside it the accept is retired and the round escalates with cause budget, so no automatic accept passes it.
func (b *Bouncer) holdAcceptOverOpenEntries(round int, keys []string, ptr shedengine.OutputPointer) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if !b.softCapWindowOpen(round) {
		b.ensureFocus(round + 1)
		return shedengine.Stuck, ptr, nil
	}
	detail := fmt.Sprintf("the recorded accept rules only on decision findings and leaves BLOCKING findings open (%s), which no automatic accept passes%s", strings.Join(keys, ", "), acceptOrContinueOffer)
	if err := b.retireContinue(round); err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): retire the accept decision of round %d held by open BLOCKING entries: %w; way forward: make the named path writable, then run `lym loom start`, which re-escalates the round", b.cfg.Name, bouncerEngineLabel, round, err)
	}
	return b.escalateWith(round, EscalationBudget, detail, false, ptr)
}

// escalateDecision renders the decision detail of round and escalates it with cause decision.
// A detail that cannot be rendered warns and escalates without it.
func (b *Bouncer) escalateDecision(round int, refusal string, held bool, ptr shedengine.OutputPointer) (shedengine.Outcome, shedengine.OutputPointer, error) {
	detail, err := b.renderDecisionDetail(round, refusal, held)
	if err != nil {
		logger.Warn("shedadapters: bouncer decision detail render failed; escalating without it", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "cause", err)
		detail = ""
	}
	return b.escalateWith(round, EscalationDecision, detail, false, ptr)
}

// decisionRefusal returns why the parent's recorded decision does not pass round yet, or "" when it does.
// A continue passes nothing, so only the dropped-key check applies to it.
// An accept faces the full judgment check.
// The round's decision-class findings and ledger entries are left out of both BLOCKING checks.
func (b *Bouncer) decisionRefusal(round int, verdict bouncerVerdict, ledger ledgerFile, decision CirclingDecision) string {
	if decision == CirclingContinue {
		return b.droppedKeyRefusal(round, ledger)
	}
	return b.refusalLeavingOut(round, verdict, ledger, burlerengine.ClassDecision)
}

// renderDecisionDetail renders the decision fragment for round.
// It holds the findings the parent rules on and every BLOCKING finding of the round's review.
// A finding the round's fixer handed to the parent carries the fixer's reason.
// It also holds the refusal, the route the answer takes and the verbs that record the outcome.
// On a closed-scope segment the route rules findings in scope or files them as board notes, never a decision entry.
// held reports whether the refusal already retired an accept at the budget;
// if so, the fragment says that an accept escalates the round again while the refusal holds.
// A refusal over a dropped ledger key also makes the fragment say that a continue meets the same check.
func (b *Bouncer) renderDecisionDetail(round int, refusal string, held bool) (string, error) {
	template, err := stencilstore.ReadForEngine(b.cfg.StencilsDir, parentTextEngine, "bouncer-fragment-decision")
	if err != nil {
		return "", fmt.Errorf("read decision fragment: %w", err)
	}
	findings, err := b.reviewFindings(round)
	if err != nil {
		return "", fmt.Errorf("read the round's review: %w", err)
	}
	ruled, handed, err := b.parentFindings(round)
	if err != nil {
		return "", fmt.Errorf("read the round's review: %w", err)
	}
	var decisionLines, blockingLines []string
	for _, finding := range ruled {
		line := findingLine(finding)
		if reason, isHanded := handed[finding.ID]; isHanded {
			line += " Handed to you by the round's fixer, which found that no fix round can build it: " + oneLine(reason)
		}
		decisionLines = append(decisionLines, line)
	}
	for _, finding := range findings {
		if finding.Severity == burlerengine.SeverityBlocking {
			blockingLines = append(blockingLines, findingLine(finding))
		}
	}
	blocking := "none"
	if len(blockingLines) > 0 {
		blocking = strings.Join(blockingLines, "\n")
	}
	refusalText := "none"
	if refusal != "" {
		refusalText = refusal
		if held {
			refusalText += "\n\nAn `accept` escalates the round again while the refusal holds, since no budget is left to re-judge it; `continue` is the way forward."
		}
		if strings.HasPrefix(refusal, droppedKeyRefusalPrefix) {
			refusalText += "\n\nA `continue` meets the same check, halts the segment at its budget, and `lym loom resume` then re-judges the round."
		}
	}
	filled, err := stencil.Fill(template, map[string]string{
		"slug":              b.cfg.Slug,
		"decision_findings": strings.Join(decisionLines, "\n"),
		"blocking_findings": blocking,
		"refusal":           refusalText,
		"answer_route":      b.answerRoute(round),
		"decide_verbs":      b.decideVerbs(round),
	})
	if err != nil {
		return "", fmt.Errorf("fill decision fragment: %w", err)
	}
	return strings.TrimSpace(string(filled)), nil
}

// findingLine renders finding as one bullet line: its id, severity, summary and fix.
func findingLine(finding burlerengine.Finding) string {
	line := fmt.Sprintf("- `%s` (%s): %s", finding.ID, finding.Severity, oneLine(finding.Summary))
	if fix := oneLine(finding.Fix); fix != "" {
		line += " Fix: " + fix
	}
	return line
}

// oneLine collapses every run of whitespace in text to a single space.
func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// answerRoute renders how the parent's answer to the decision findings is recorded before the outcome.
// An open scope records each answer as a decision entry.
// A closed scope still records a finding that asks only for a bug entry's no-test-seam or no-bug-fixed entry.
// It rules a finding the record already asks for in scope, and records every other call as a ruling on the run.
// Only work the run does not do is filed as a board note in the task's project.
// At or past the hard cap no further round exists to take an in-scope ruling, so a closed scope offers none.
func (b *Bouncer) answerRoute(round int) string {
	if !b.cfg.ScopeClosed {
		return fmt.Sprintf("Record the answer with `lym loom decision add %s`.\nThe verbs that record the segment's outcome:", b.cfg.Slug)
	}
	calls := "Rule each finding the decision record already asks for in scope by passing its id to `--in-scope` on the continue verb below; the next round's fixer then takes it.\n"
	if b.atHardCap(round) {
		calls = ""
	}
	return "The task's scope closed before this segment, so `lym loom decision add` refuses every entry but a bug entry's.\n" +
		fmt.Sprintf("Record a finding that asks only for a bug entry's `%s` or `%s` entry with `lym loom decision add %s --by parent`.\n", gateslot.NoTestSeamTitle, gateslot.NoBugFixedTitle, b.cfg.Slug) +
		calls + fmt.Sprintf("Record every other call on the run with `lym loom decision rule %s --by parent`, and file only work the run does not do as a board note in the task's project.\n", b.cfg.Slug) +
		"The verbs that record the segment's outcome:"
}

// decideVerbs renders the verb lines that record the segment's outcome for round.
// Below the hard cap it offers continue and accept; at or past it, only accept.
// On a segment whose scope is closed the continue line names its --in-scope flag.
func (b *Bouncer) decideVerbs(round int) string {
	verbSuffix := ""
	if b.cfg.Slug != "" {
		verbSuffix = " " + b.cfg.Slug
	}
	accept := fmt.Sprintf("- `lym loom circling accept%s` to proceed", verbSuffix)
	if b.atHardCap(round) {
		return accept
	}
	if b.cfg.ScopeClosed {
		return fmt.Sprintf("- `lym loom circling continue%s --in-scope <finding-id>`, the flag repeated per finding, for a round whose fixer takes the findings ruled in scope\n%s", verbSuffix, accept)
	}
	return fmt.Sprintf("- `lym loom circling continue%s` for a round over the amended record\n%s", verbSuffix, accept)
}

// writeDecisionSnapshot writes round's decision snapshot when none exists yet,
// so a round escalated again keeps its first one.
// The snapshot holds the titles of the decision record's `Added after Discussion` entries.
// An empty path or an absent record writes an empty list.
func writeDecisionSnapshot(runDir string, round int, decisionRecordPath string) error {
	path := decisionSnapshotPath(runDir, round)
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("stat decision snapshot %s: %w", path, err)
	}
	titles, err := addedDecisionTitles(decisionRecordPath)
	if err != nil {
		return err
	}
	content, err := yaml.Marshal(decisionSnapshot{Titles: titles})
	if err != nil {
		return fmt.Errorf("render decision snapshot: %w", err)
	}
	if err := fsx.AtomicWriteInExistingDir(path, content, 0o644); err != nil {
		return fmt.Errorf("write decision snapshot %s: %w", path, err)
	}
	return nil
}

// addedSinceSnapshot returns the titles of the decision record's `Added after Discussion` entries.
// It keeps only the titles that round's snapshot lacks, in record order.
// A round with no snapshot has none.
func addedSinceSnapshot(runDir string, round int, decisionRecordPath string) ([]string, error) {
	path := decisionSnapshotPath(runDir, round)
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read decision snapshot %s: %w", path, err)
	}
	var snapshot decisionSnapshot
	if err := yaml.Unmarshal(raw, &snapshot); err != nil {
		return nil, fmt.Errorf("decision snapshot %s is not valid YAML: %w", path, err)
	}
	titles, err := addedDecisionTitles(decisionRecordPath)
	if err != nil {
		return nil, err
	}
	recorded := map[string]int{}
	for _, title := range snapshot.Titles {
		recorded[title]++
	}
	var since []string
	for _, title := range titles {
		if recorded[title] > 0 {
			recorded[title]--
			continue
		}
		since = append(since, title)
	}
	return since, nil
}

// addedDecisionTitles returns the titles of the `Added after Discussion` entries in the decision record at path.
// The titles keep record order.
// An empty path and an absent record have none.
func addedDecisionTitles(path string) ([]string, error) {
	if path == "" {
		return []string{}, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return []string{}, nil
		}
		return nil, fmt.Errorf("read decision record %s: %w", path, err)
	}
	added, err := discussionparser.ParseAddedDecisions(raw)
	if err != nil {
		return nil, fmt.Errorf("parse decision record %s: %w", path, err)
	}
	titles := make([]string, len(added))
	for i, entry := range added {
		titles[i] = entry.Title
	}
	return titles, nil
}
