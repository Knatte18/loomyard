// bouncercarryover.go builds a judged round's carry-over entry and hands it to the Bouncer's CarryOver seam.
// The entry lists the findings still open when the segment closed.
// For an accepted round it also lists the findings the ledger names nowhere.
// The sessions that read the decision record next so see what no fresh review has confirmed fixed.

package shedadapters

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/discussionparser"
)

// carryOverUnlabelled is the label a carry-over finding carries when its ledger entry has no class or no severity.
const carryOverUnlabelled = "unlabelled"

// writeCarryOver calls the CarryOver seam for round with closing, when one is configured.
func (b *Bouncer) writeCarryOver(round int, closing discussionparser.CarryOverClosing) error {
	if b.cfg.CarryOver == nil {
		return nil
	}
	entry, err := b.buildCarryOver(round, closing)
	if err == nil {
		err = b.cfg.CarryOver(entry)
	}
	if err != nil {
		return fmt.Errorf("shedadapters: %s (%s): carry over round %d's open findings: %w; way forward: fix the file the error names, keeping its `## Open risks` carry-over marker lines well-formed, then run `lym loom start` to re-run the settle", b.cfg.Name, bouncerEngineLabel, round, err)
	}
	return nil
}

// buildCarryOver reads round's ledger and returns the carry-over entry for it.
// The findings are every open entry at MEDIUM or worse and every open entry missing its class or severity, sorted by key.
// An accepted closing also carries every finding of the round's review and of the parent's report that no entry names.
// A ledger entry's rounds are the ledger rounds its key was open in, never the judge-written rounds list.
func (b *Bouncer) buildCarryOver(round int, closing discussionparser.CarryOverClosing) (discussionparser.CarryOver, error) {
	raw, err := os.ReadFile(ledgerPath(b.cfg.RunDir, round))
	if err != nil {
		return discussionparser.CarryOver{}, err
	}
	ledger, err := parseLedger(raw)
	if err != nil {
		return discussionparser.CarryOver{}, err
	}

	reviewPath, err := anchorRelativePath(b.cfg.AnchorPath, roundReviewPath(b.cfg.RunDir, round))
	if err != nil {
		return discussionparser.CarryOver{}, err
	}
	fixerReportPath, err := anchorRelativePath(b.cfg.AnchorPath, roundFixerReportPath(b.cfg.RunDir, round))
	if err != nil {
		return discussionparser.CarryOver{}, err
	}

	histories := ledgerHistories(b.cfg.RunDir, round)
	seen := map[string]bool{}
	var findings []discussionparser.CarryOverFinding
	for _, e := range ledger.Entries {
		if e.Status != "open" || seen[e.Key] || !carriesOver(e) {
			continue
		}
		seen[e.Key] = true
		findings = append(findings, discussionparser.CarryOverFinding{
			Key:      e.Key,
			Class:    labelOrUnlabelled(string(e.Class)),
			Severity: labelOrUnlabelled(string(e.Severity)),
			Rounds:   histories[e.Key].openRounds,
		})
	}
	var carriedIDs []string
	if b.closesDecisionAccept(round) {
		findings, carriedIDs, err = b.addDecisionAcceptFindings(round, ledger, findings)
		if err != nil {
			return discussionparser.CarryOver{}, err
		}
	}
	if closing == discussionparser.CarryOverAccepted {
		findings, err = b.addUnnamedFindings(round, ledger, findings, carriedIDs)
		if err != nil {
			return discussionparser.CarryOver{}, err
		}
	}
	sort.SliceStable(findings, func(i, j int) bool { return findings[i].Key < findings[j].Key })

	return discussionparser.CarryOver{
		Segment:         b.cfg.Segment,
		Round:           round,
		Closing:         closing,
		ReviewPath:      reviewPath,
		FixerReportPath: fixerReportPath,
		Findings:        findings,
	}, nil
}

// closesDecisionAccept reports whether round's escalation has the decision cause and its decision is an accept.
func (b *Bouncer) closesDecisionAccept(round int) bool {
	cause, _, escalated, err := readEscalation(b.cfg.RunDir, round)
	if err != nil || !escalated || cause != EscalationDecision {
		return false
	}
	decision, _, _, exists, err := readCirclingDecision(b.cfg.RunDir, round)
	return err == nil && exists && decision == CirclingAccept
}

// addDecisionAcceptFindings adds to findings what a decision accept passes the round over.
// The findings it starts from are the ledger's carried entries, and the additions hold whatever the ledger says.
// Every decision-class finding of round's review is added at any severity, keyed by its id.
// It carries the `Added after Discussion` titles recorded since the escalation.
// Every other BLOCKING finding of the review is added too.
// With OperatorSettles set, so is every finding the round's fixer handed to the parent, at any severity.
// A finding the judge closed still reaches `## Open risks` this way.
// A carried entry stands for a finding only when its key is the finding's id and its ledger entry lists that id.
// Such a finding is not repeated, and a decision-class one gives that entry its titles.
// It also returns the ids of the review's decision-class findings and of the other review findings it added.
func (b *Bouncer) addDecisionAcceptFindings(round int, ledger ledgerFile, findings []discussionparser.CarryOverFinding) ([]discussionparser.CarryOverFinding, []string, error) {
	reviewFindings, err := b.reviewFindings(round)
	if err != nil {
		return nil, nil, fmt.Errorf("read round %d's review: %w", round, err)
	}
	addedSince, err := addedSinceSnapshot(b.cfg.RunDir, round, b.cfg.DecisionRecordPath)
	if err != nil {
		return nil, nil, err
	}
	listedByKey := map[string][]string{}
	for _, entry := range ledger.Entries {
		listedByKey[entry.Key] = append(listedByKey[entry.Key], entry.Findings...)
	}
	// Review ids start again each round, so a key equal to an id may be about another matter.
	standsFor := map[string]int{}
	for i, finding := range findings {
		if slices.Contains(listedByKey[finding.Key], finding.Key) {
			standsFor[finding.Key] = i
		}
	}
	var carriedIDs []string
	for _, finding := range reviewFindings {
		if finding.Class != burlerengine.ClassDecision {
			continue
		}
		carriedIDs = append(carriedIDs, finding.ID)
		if i, ok := standsFor[finding.ID]; ok {
			findings[i].AddedSince = addedSince
			continue
		}
		findings = append(findings, discussionparser.CarryOverFinding{
			Key:        finding.ID,
			Class:      labelOrUnlabelled(string(finding.Class)),
			Severity:   labelOrUnlabelled(string(finding.Severity)),
			Rounds:     []int{round},
			AddedSince: addedSince,
		})
	}
	// No parent reads an operator-settled round's escalation, so a handed finding is told only here.
	var handed map[string]string
	if b.cfg.OperatorSettles {
		handed = handedFindings(b.cfg.RunDir, round, reviewFindings)
	}
	for _, finding := range reviewFindings {
		if _, isHanded := handed[finding.ID]; !isHanded && finding.Severity != burlerengine.SeverityBlocking {
			continue
		}
		if _, ok := standsFor[finding.ID]; ok || slices.Contains(carriedIDs, finding.ID) {
			continue
		}
		carriedIDs = append(carriedIDs, finding.ID)
		findings = append(findings, discussionparser.CarryOverFinding{
			Key:      finding.ID,
			Class:    labelOrUnlabelled(string(finding.Class)),
			Severity: labelOrUnlabelled(string(finding.Severity)),
			Rounds:   []int{round},
		})
	}
	return findings, carriedIDs, nil
}

// addUnnamedFindings adds to findings, at any severity, what ledger names in no entry's findings list.
// These are the findings of round's review, keyed by id,
// and the findings the parent reported to round's judge, keyed by id and change text.
// carriedIDs names the review findings that findings already carries, which are not repeated.
// The key of any other entry of findings stands for no finding's id.
// A parent report that cannot be read is added as one unlabelled finding saying so.
func (b *Bouncer) addUnnamedFindings(round int, ledger ledgerFile, findings []discussionparser.CarryOverFinding, carriedIDs []string) ([]discussionparser.CarryOverFinding, error) {
	reviewFindings, err := b.reviewFindings(round)
	if err != nil {
		return nil, fmt.Errorf("read round %d's review: %w", round, err)
	}
	accounted := map[string]bool{}
	for _, entry := range ledger.Entries {
		for _, id := range entry.Findings {
			accounted[id] = true
		}
	}
	for _, id := range carriedIDs {
		accounted[id] = true
	}
	add := func(key string, class burlerengine.Class, severity burlerengine.Severity) {
		findings = append(findings, discussionparser.CarryOverFinding{
			Key:      key,
			Class:    labelOrUnlabelled(string(class)),
			Severity: labelOrUnlabelled(string(severity)),
			Rounds:   []int{round},
		})
	}
	reviewIDs := map[string]bool{}
	for _, finding := range reviewFindings {
		reviewIDs[finding.ID] = true
		if !accounted[finding.ID] {
			add(finding.ID, finding.Class, finding.Severity)
		}
	}

	report, err := b.parentAsker().beforeJudgeReport(round)
	if err != nil {
		add(fmt.Sprintf("the parent's report on round %d could not be read, so its findings are unknown: %v", round, err), "", "")
		return findings, nil
	}
	for _, finding := range report.Findings {
		// An id the review uses too names the review's finding in the ledger, never the parent's.
		if accounted[finding.ID] && !reviewIDs[finding.ID] {
			continue
		}
		add(fmt.Sprintf("parent %s: %s", finding.ID, finding.Change), finding.Class, finding.Severity)
	}
	return findings, nil
}

// carriesOver reports whether an open ledger entry belongs in the carry-over.
// An entry belongs when it is MEDIUM or BLOCKING, or when its class or severity is missing.
func carriesOver(e ledgerEntry) bool {
	if e.Class == "" || e.Severity == "" {
		return true
	}
	return e.Severity == burlerengine.SeverityBlocking || e.Severity == burlerengine.SeverityMedium
}

// labelOrUnlabelled returns label, or "unlabelled" when label is empty.
func labelOrUnlabelled(label string) string {
	if label == "" {
		return carryOverUnlabelled
	}
	return label
}

// anchorRelativePath returns path relative to anchor, slash-separated.
func anchorRelativePath(anchor, path string) (string, error) {
	rel, err := filepath.Rel(anchor, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %s does not lie under the anchor %s", path, anchor)
	}
	return filepath.ToSlash(rel), nil
}
