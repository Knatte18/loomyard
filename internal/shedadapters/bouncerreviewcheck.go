// bouncerreviewcheck.go holds the check a judge's verdict and ledger must pass before the Bouncer acts on them:
// they are compared with the round's own review and with the previous round's ledger.

package shedadapters

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/logger"
)

// unaccountedFindingRefusal returns why ledger does not account for every finding of blocking, or "" when it does.
// blocking holds BLOCKING findings of the ledger's round.
// An open BLOCKING entry that names a finding accounts for it, unless its class is a non-empty leftOut.
// An entry that names it otherwise accounts for it in two cases:
// rationale names the finding's id, or the entry is resolved and verified holds its key.
func unaccountedFindingRefusal(blocking []burlerengine.Finding, ledger ledgerFile, leftOut burlerengine.Class, rationale string, verified map[string]string) string {
	for _, finding := range blocking {
		var named, accounted bool
		for _, entry := range ledger.Entries {
			if !slices.Contains(entry.Findings, finding.ID) {
				continue
			}
			named = true
			_, confirmedFixed := verified[entry.Key]
			heldOpen := entry.Status == "open" && entry.Severity == burlerengine.SeverityBlocking && (leftOut == "" || entry.Class != leftOut)
			if heldOpen || entry.Status == "resolved" && confirmedFixed {
				accounted = true
				break
			}
		}
		switch {
		case !named:
			return fmt.Sprintf("review finding %q is BLOCKING and no ledger entry names it in its findings", finding.ID)
		case !accounted && !namesFinding(rationale, finding.ID):
			return fmt.Sprintf("review finding %q is BLOCKING, the ledger closes it, downgrades it or gives it class %s, and the verdict's rationale does not name it", finding.ID, burlerengine.ClassDecision)
		}
	}
	return ""
}

// namesFinding reports whether text holds id as a whole word, so that F10 does not name F1.
func namesFinding(text, id string) bool {
	return regexp.MustCompile(`(^|[^\p{L}\p{N}_])` + regexp.QuoteMeta(id) + `($|[^\p{L}\p{N}_])`).MatchString(text)
}

// recordedRationale returns the rationale of round's verdict file inside runDir, or "" when that file does not read.
func recordedRationale(runDir string, round int) string {
	content, err := os.ReadFile(verdictPath(runDir, round))
	if err != nil {
		return ""
	}
	_, rationale, err := parseVerdict(content)
	if err != nil {
		return ""
	}
	return rationale
}

// recordedVerification returns the keys the verification on disk for round closes, each mapped to its finding id.
// It returns none when there is no verification that reads.
func recordedVerification(runDir string, round int) map[string]string {
	content, err := os.ReadFile(verificationPath(runDir, round))
	if err != nil {
		return nil
	}
	closed, err := parseVerification(content, round)
	if err != nil {
		return nil
	}
	return closed
}

// droppedKeyRefusalPrefix is the text every dropped-key refusal reason starts with.
const droppedKeyRefusalPrefix = "the ledger drops key "

// droppedKeyRefusal returns why round's ledger does not stand when it drops a key of the previous round's ledger.
// It returns "" when the ledger keeps every key.
// Only keys are compared; a previous ledger that cannot be read or parsed is warned about and skips the check.
func (b *Bouncer) droppedKeyRefusal(round int, ledger ledgerFile) string {
	if round < 2 {
		return ""
	}
	previousRaw, err := os.ReadFile(ledgerPath(b.cfg.RunDir, round-1))
	var previous ledgerFile
	if err == nil {
		previous, err = parseLedger(previousRaw)
	}
	if err != nil {
		logger.Warn("shedadapters: bouncer previous ledger unusable, skipping the dropped-key check", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "cause", err)
		return ""
	}
	kept := make(map[string]bool, len(ledger.Entries))
	for _, entry := range ledger.Entries {
		kept[entry.Key] = true
	}
	for _, entry := range previous.Entries {
		if !kept[entry.Key] {
			return fmt.Sprintf("%s%q of round %d's ledger", droppedKeyRefusalPrefix, entry.Key, round-1)
		}
	}
	return ""
}

// judgmentRefusal returns why the judge's verdict and ledger for round do not stand, or "" when they do.
// Any verdict is refused when the round's review does not read or parse.
// It is also refused when the ledger does not account for each of the review's BLOCKING findings.
// A CONVERGED verdict is also refused over an open BLOCKING ledger entry or a BLOCKING review finding.
// Any verdict of round 2 or later is refused when its ledger drops a key of the previous round's ledger.
// Only keys are compared; a previous ledger that cannot be read or parsed is warned about and skips that check.
// A harvest and a later replay of the same round agree.
func (b *Bouncer) judgmentRefusal(round int, verdict bouncerVerdict, ledger ledgerFile) string {
	return b.refusalLeavingOut(round, verdict, ledger, "")
}

// refusalLeavingOut returns why round's judgment does not stand, or "" when it does.
// It leaves out the findings and open ledger entries of class leftOut from the BLOCKING checks.
// An empty leftOut counts every class, and an open BLOCKING entry with no class is always counted.
func (b *Bouncer) refusalLeavingOut(round int, verdict bouncerVerdict, ledger ledgerFile, leftOut burlerengine.Class) string {
	if verdict == verdictConverged {
		if keys := openBlockingKeysOf(ledger, leftOut); len(keys) > 0 {
			return fmt.Sprintf("ledger key %q is open at severity BLOCKING", keys[0])
		}
	}
	reviewRaw, err := os.ReadFile(filepath.Join(b.cfg.RunDir, b.cfg.ReportName(round)))
	if err != nil {
		return fmt.Sprintf("the review is unreadable: %v", err)
	}
	_, findings, err := burlerengine.ParseReview(reviewRaw)
	if err != nil {
		return fmt.Sprintf("the review does not parse: %v", err)
	}
	var blocking []burlerengine.Finding
	for _, finding := range findings {
		if finding.Severity == burlerengine.SeverityBlocking && (leftOut == "" || finding.Class != leftOut) {
			blocking = append(blocking, finding)
		}
	}
	if verdict == verdictConverged && len(blocking) > 0 {
		return fmt.Sprintf("review finding %q is BLOCKING", blocking[0].ID)
	}
	rationale, verified := recordedRationale(b.cfg.RunDir, round), recordedVerification(b.cfg.RunDir, round)
	if refusal := unaccountedFindingRefusal(blocking, ledger, leftOut, rationale, verified); refusal != "" {
		return refusal
	}
	return b.droppedKeyRefusal(round, ledger)
}
