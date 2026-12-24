// bouncerstalemate.go holds the Bouncer's stalemate checks: it records the review target's id as a round's fix left it,
// counts the rounds in a row that left the target unchanged against the configured stalemate limit,
// and finds a carried finding that the fixer deferred in two rounds in a row.

package shedadapters

import (
	"fmt"
	"os"
	"strings"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/logger"
)

// redeferredCarriedDetail returns the stalemate escalation detail of a round whose fixer deferred a carried finding.
// Such a finding is MEDIUM or BLOCKING in round's review and carries a finding of the round before.
// The fixer reports of both rounds defer it.
// It returns "" when round holds no such finding.
func redeferredCarriedDetail(runDir string, round int) string {
	if round < 2 {
		return ""
	}
	current, err := deferredReviewFindings(runDir, round)
	if err != nil || len(current) == 0 {
		return ""
	}
	previous, err := deferredReviewFindings(runDir, round-1)
	if err != nil {
		return ""
	}
	deferredBefore := make(map[string]bool, len(previous))
	for _, entry := range previous {
		deferredBefore[entry.finding.ID] = true
	}
	var again []string
	for _, entry := range current {
		gating := entry.finding.Severity == burlerengine.SeverityBlocking || entry.finding.Severity == burlerengine.SeverityMedium
		if gating && entry.finding.Carries != "" && deferredBefore[entry.finding.Carries] {
			again = append(again, fmt.Sprintf("%s (%s), deferred because: %s", entry.finding.ID, entry.finding.Summary, entry.reason))
		}
	}
	if len(again) == 0 {
		return ""
	}
	return fmt.Sprintf("The fixer deferred these findings carried from round %d in both rounds, so another round would defer them again: %s. "+
		"Record the decision each deferral reason asks for, or take the out-of-surface work it names, before a continue; "+
		"where the task's scope is closed, rule in scope a finding the record already asks for.",
		round-1, strings.Join(again, "; "))
}

// recordPostFixTargetID records the target's id as round's fix left it, when the round's record holds none.
// The id is taken over the scope and paths the round's record holds.
// A recorded id stays, so a target edited since changes no verdict of the round, a replay included.
// Without a round record or a configured snapshot it records nothing.
// A failure is only logged, and the round then counts as changed.
func (b *Bouncer) recordPostFixTargetID(round int) {
	if b.cfg.Snapshot == nil {
		return
	}
	record, found, err := readRoundSnapshot(b.cfg.RunDir, round)
	if err != nil {
		logger.Warn("shedadapters: bouncer could not read the round's snapshot record; no post-fix target id recorded", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "error", err)
		return
	}
	if !found || record.PostFixTargetID != "" {
		return
	}
	snapshot := *b.cfg.Snapshot
	snapshot.Scope, snapshot.Paths = burlerengine.FixScope(record.FixScope), record.TargetPaths
	id, err := snapshot.ID()
	if err != nil {
		logger.Warn("shedadapters: bouncer could not read the target's id after the round's fix; the round counts as changed", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "error", err)
		return
	}
	err = updateRoundSnapshot(b.cfg.RunDir, round, func(rec *roundSnapshot, exists bool) {
		if exists && rec.PostFixTargetID == "" {
			rec.PostFixTargetID = id
		}
	})
	if err != nil {
		logger.Warn("shedadapters: bouncer could not record the target's id after the round's fix; the round counts as changed", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "error", err)
	}
}

// roundUnchanged reports whether round's fix left the review target as the round found it.
// It holds only when the round's record holds equal target and post-fix ids,
// and a fixer that was spawned answered every finding of the round's review in its fixer-report.
func (b *Bouncer) roundUnchanged(round int) bool {
	record, found, err := readRoundSnapshot(b.cfg.RunDir, round)
	if err != nil || !found || record.TargetID == "" || record.TargetID != record.PostFixTargetID || record.DecisionsRouted == nil {
		return false
	}
	content, err := os.ReadFile(roundFixerReportPath(b.cfg.RunDir, round))
	if err != nil {
		return false
	}
	report, err := burlerengine.ParseFixerReport(content)
	if err != nil || report.Spawned != nil {
		return false
	}
	findings, err := b.reviewFindings(round)
	if err != nil {
		return false
	}
	return burlerengine.CheckFixerReport(report, findings, *record.DecisionsRouted) == nil
}

// stalemated reports whether round escalates with cause stalemate.
// A round whose own escalation record holds that cause always does,
// so a replay escalates again, whatever StalemateRounds now is.
// A round whose record holds another cause never does.
// A round without a record does when StalemateRounds is above 0
// and at least that many rounds in a row, ending at round, are unchanged.
// Only the rounds after the latest earlier escalation with cause stalemate count.
// In an open window the round's ledger must also hold a design-wrong entry.
func (b *Bouncer) stalemated(round int, windowOpen bool) bool {
	if cause, _, exists, err := readEscalation(b.cfg.RunDir, round); err != nil || exists {
		return err == nil && cause == EscalationStalemate
	}
	if b.cfg.StalemateRounds <= 0 {
		return false
	}
	if windowOpen {
		ledger, err := readLedger(b.cfg.RunDir, round)
		if err != nil || len(designWrongKeys(ledger)) == 0 {
			return false
		}
	}
	unchanged := 0
	for n := round; n >= 1; n-- {
		if n < round {
			if cause, _, exists, err := readEscalation(b.cfg.RunDir, n); err == nil && exists && cause == EscalationStalemate {
				break
			}
		}
		if !b.roundUnchanged(n) {
			break
		}
		unchanged++
	}
	return unchanged >= b.cfg.StalemateRounds
}
