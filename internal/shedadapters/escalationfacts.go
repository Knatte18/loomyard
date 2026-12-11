// escalationfacts.go reads the facts of a review segment's escalated round.
// The facts decide how far the round may be settled without the run's parent.

package shedadapters

import (
	"errors"
	"fmt"
	"os"

	"github.com/Knatte18/loomyard/internal/burlerengine"
)

// EscalationFacts is what a review segment's latest escalated round holds.
// The arbiter's rules for a `budget` escalation decide from it, and so does the accept a run at full autonomy refuses.
type EscalationFacts struct {
	// Round is the escalated round.
	Round int
	// Cause is the round's escalation cause.
	Cause EscalationCause
	// Decision is the circling decision recorded for the round, empty while none is.
	Decision CirclingDecision
	// Unreadable names an input that could not be read, as the Bouncer recorded or as this read found;
	// empty when every input read.
	Unreadable string
	// LiveRed reports that the round's live gate was red when the Bouncer escalated it.
	LiveRed bool
	// AtHardCap reports that the round was at or past its perch's hard cap when the Bouncer escalated it.
	// A record an older build wrote carries only the operator-alone mark, which was written only at the hard cap.
	AtHardCap bool
	// AwaitsOperator reports that the Bouncer recorded the round as the operator's alone:
	// at or past its perch's hard cap while the operator holds the accept, holding what no accept passes.
	AwaitsOperator bool
	// OpenBlocking lists the keys of the round's ledger entries open at severity BLOCKING, in ledger order.
	OpenBlocking []string
	// Deferred lists the BLOCKING findings of the round's review that the round's fixer report marks deferred.
	// It is empty when that report is missing, unparseable or older than the round's review.
	// It is also empty when the report was written for a fixer never spawned.
	Deferred []DeferredFinding
	// ContinueSpent reports that the segment's one continue past a spent budget is spent.
	// That is a continue with cause budget, held by an earlier round, that no Bouncer recorded itself.
	ContinueSpent bool
	// GrantRound is the round the segment's extra round past its hard cap was granted at, 0 while it holds no grant.
	GrantRound int
	// GrantCarried reports that the grant was recorded over an escalation record other than this round's.
	// A grant carried into a later generation has that history, and it is no grant of this round.
	GrantCarried bool
	// ReviewPath, LedgerPath and FixerReportPath are the round's files the facts were read from.
	ReviewPath      string
	LedgerPath      string
	FixerReportPath string
}

// GrantedHere reports that the segment's extra round was granted at this escalated round, in this generation.
func (f EscalationFacts) GrantedHere() bool {
	return f.GrantRound != 0 && f.GrantRound == f.Round && !f.GrantCarried
}

// DeferredFinding is one BLOCKING review finding a fixer report marks deferred.
type DeferredFinding struct {
	// ID is the finding's id in the review.
	ID string
	// Summary is the review's summary of the finding.
	Summary string
	// Reason is the fixer's reason for deferring it.
	Reason string
}

// ReadEscalationFacts reads the facts of runDir's latest round, whether or not a decision answers its escalation.
// found is false when the run directory holds no round or the latest carries no escalation record.
// A malformed escalation record, or a circling decision that does not read, is an error.
// A review, ledger or earlier decision that does not read is a fact, named in Unreadable.
func ReadEscalationFacts(runDir string) (facts EscalationFacts, found bool, err error) {
	round, err := LatestRound(runDir)
	if err != nil || round == 0 {
		return EscalationFacts{}, false, err
	}
	header, exists, err := readEscalationHeader(runDir, round)
	if err != nil || !exists {
		return EscalationFacts{}, false, err
	}
	decision, _, _, _, _, err := readCirclingFile(runDir, round)
	if err != nil {
		return EscalationFacts{}, true, fmt.Errorf("shedadapters: circling decision %s: %w", circlingDecisionPath(runDir, round), err)
	}
	facts = EscalationFacts{
		Round:           round,
		Cause:           EscalationCause(header.Cause),
		Decision:        decision,
		LiveRed:         header.LiveRed != nil && *header.LiveRed,
		AtHardCap:       header.AtHardCap || header.AwaitsOperator,
		AwaitsOperator:  header.AwaitsOperator,
		ReviewPath:      roundReviewPath(runDir, round),
		LedgerPath:      ledgerPath(runDir, round),
		FixerReportPath: roundFixerReportPath(runDir, round),
	}
	var unreadable []error
	switch {
	case header.Unreadable == nil || header.LiveRed == nil:
		unreadable = append(unreadable, errors.New("the escalation record predates its input marks"))
	case *header.Unreadable:
		unreadable = append(unreadable, errors.New("the Bouncer escalated the round over an input it could not read, as its escalation brief names"))
	}
	if ledger, err := readLedger(runDir, round); err != nil {
		unreadable = append(unreadable, err)
	} else {
		facts.OpenBlocking = openBlockingKeysOf(ledger, "")
	}
	deferred, err := deferredBlockingFindings(runDir, round)
	if err != nil {
		unreadable = append(unreadable, err)
	}
	facts.Deferred = deferred
	spent, err := budgetContinueSpent(runDir, round)
	if err != nil {
		unreadable = append(unreadable, err)
	}
	facts.ContinueSpent = spent
	if grant, granted, err := ReadHardCapGrant(runDir); err != nil {
		unreadable = append(unreadable, err)
	} else if granted {
		facts.GrantRound = grant.Round
		if digest, err := escalationDigest(escalationPath(runDir, round)); err != nil {
			unreadable = append(unreadable, err)
		} else {
			facts.GrantCarried = grant.Escalation != digest
		}
	}
	if joined := errors.Join(unreadable...); joined != nil {
		facts.Unreadable = joined.Error()
	}
	return facts, true, nil
}

// deferredBlockingFindings returns the BLOCKING findings of round's review that round's fixer report marks deferred.
// A review that does not read or parse is an error.
// A report that deferredReviewFindings reads as deferring nothing defers nothing.
func deferredBlockingFindings(runDir string, round int) ([]DeferredFinding, error) {
	deferred, err := deferredReviewFindings(runDir, round)
	if err != nil {
		return nil, err
	}
	var blocking []DeferredFinding
	for _, entry := range deferred {
		if entry.finding.Severity == burlerengine.SeverityBlocking {
			blocking = append(blocking, DeferredFinding{ID: entry.finding.ID, Summary: entry.finding.Summary, Reason: entry.reason})
		}
	}
	return blocking, nil
}

// deferredReviewFinding is one finding of a round's review that the round's fixer report marks deferred.
// It holds the fixer's reason too.
type deferredReviewFinding struct {
	finding burlerengine.Finding
	reason  string
}

// deferredReviewFindings returns the findings of round's review that round's fixer report marks deferred.
// They come in review order.
// A review that does not read or parse is an error.
// A missing or unparseable report defers nothing.
// The same holds for a report last written before the review.
// It also holds for a report the engine wrote for a fixer it never spawned.
// The age is the files' modification times, since a report records nothing of the review it answers.
// A checkout or restore that rewrites both files can therefore make a stale report read as current.
func deferredReviewFindings(runDir string, round int) ([]deferredReviewFinding, error) {
	reviewPath := roundReviewPath(runDir, round)
	raw, err := os.ReadFile(reviewPath)
	if err != nil {
		return nil, fmt.Errorf("shedadapters: read review of round %d: %w", round, err)
	}
	_, findings, err := burlerengine.ParseReview(raw)
	if err != nil {
		return nil, fmt.Errorf("shedadapters: parse review of round %d: %w", round, err)
	}
	reportPath := roundFixerReportPath(runDir, round)
	reportInfo, err := os.Stat(reportPath)
	if err != nil {
		return nil, nil
	}
	reviewInfo, err := os.Stat(reviewPath)
	if err != nil {
		return nil, fmt.Errorf("shedadapters: stat review of round %d: %w", round, err)
	}
	if reportInfo.ModTime().Before(reviewInfo.ModTime()) {
		return nil, nil
	}
	content, err := os.ReadFile(reportPath)
	if err != nil {
		return nil, nil
	}
	report, err := burlerengine.ParseFixerReport(content)
	if err != nil || report.Spawned != nil {
		return nil, nil
	}
	reasons := make(map[string]string, len(report.Dispositions))
	for _, entry := range report.Dispositions {
		if entry.Disposition == burlerengine.DispositionDeferred {
			reasons[entry.ID] = entry.Reason
		}
	}
	var deferred []deferredReviewFinding
	for _, finding := range findings {
		if reason, isDeferred := reasons[finding.ID]; isDeferred {
			deferred = append(deferred, deferredReviewFinding{finding: finding, reason: reason})
		}
	}
	return deferred, nil
}

// budgetContinueSpent reports whether the segment's one continue past a spent budget is spent before round.
// It is spent when an earlier round of runDir holds a continue with cause budget that is not automatic.
// An automatic continue is the kind a Bouncer's soft-cap rule records.
// An earlier decision file that does not read is an error.
func budgetContinueSpent(runDir string, round int) (bool, error) {
	for earlier := 1; earlier < round; earlier++ {
		decision, cause, _, automatic, exists, err := readCirclingFile(runDir, earlier)
		if err != nil {
			return false, fmt.Errorf("shedadapters: circling decision %s: %w", circlingDecisionPath(runDir, earlier), err)
		}
		if exists && decision == CirclingContinue && cause == EscalationBudget && !automatic {
			return true, nil
		}
	}
	return false, nil
}
