// roundfiles_test.go holds the writers of a run directory's round files and the assertions over archived files.
// The round files are the ledgers, reviews, verdicts, reports, escalation records and recorded decisions.
// A test needing a new writer or archive assertion adds it here.

package shedadapters

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/burlerengine"
)

// bouncerLedgerContent renders round's ledger with no entries.
func bouncerLedgerContent(round int) string {
	return fmt.Sprintf("---\nround: %d\nledger: []\n---\nno open findings\n", round)
}

// taggedEntry is one ledger entry with the judge's fix tag; an empty fix writes no fix key.
type taggedEntry struct {
	key, status, class, severity, fix string
}

// taggedLedgerContent renders round's ledger from entries, writing a `fix:` key only for an entry with a fix tag.
func taggedLedgerContent(round int, entries ...taggedEntry) string {
	var b strings.Builder
	for _, e := range entries {
		fmt.Fprintf(&b, "  - key: %s\n    status: %s\n    rounds: [%d]\n", e.key, e.status, round)
		if e.class != "" {
			fmt.Fprintf(&b, "    class: %s\n", e.class)
		}
		if e.severity != "" {
			fmt.Fprintf(&b, "    severity: %s\n", e.severity)
		}
		if e.fix != "" {
			fmt.Fprintf(&b, "    fix: %s\n", e.fix)
		}
	}
	list := "ledger: []\n"
	if len(entries) > 0 {
		list = "ledger:\n" + b.String()
	}
	return fmt.Sprintf("---\nround: %d\n%s---\nprose\n", round, list)
}

// evidenceLedgerContent renders round's ledger from entries.
func evidenceLedgerContent(round int, entries ...evidenceEntry) string {
	tagged := make([]taggedEntry, len(entries))
	for i, e := range entries {
		tagged[i] = taggedEntry{key: e.key, status: e.status, class: e.class, severity: e.severity}
	}
	return taggedLedgerContent(round, tagged...)
}

// evidenceEntry is one labelled ledger entry of a circling-evidence fixture.
type evidenceEntry struct {
	key, status, class, severity string
}

// ledgerNaming returns ledger with the entry of key naming the review findings ids, a comma-separated list.
func ledgerNaming(ledger, key, ids string) string {
	line := "  - key: " + key + "\n"
	return strings.Replace(ledger, line, line+"    findings: ["+ids+"]\n", 1)
}

// verdictWithRationale renders a verdict file holding verdict and rationale.
func verdictWithRationale(verdict, rationale string) string {
	return fmt.Sprintf("---\nverdict: %s\nrationale: %q\n---\n", verdict, rationale)
}

// writeEvidenceLedger writes round's ledger with the given labelled entries.
func writeEvidenceLedger(t *testing.T, dir string, round int, entries ...evidenceEntry) {
	t.Helper()
	writeRoundFileWith(t, ledgerPath(dir, round), evidenceLedgerContent(round, entries...))
}

// writeFactsLedger writes round's ledger with the given entries as key:status:rounds triples.
func writeFactsLedger(t *testing.T, dir string, round int, entries ...string) {
	t.Helper()
	var b strings.Builder
	for _, e := range entries {
		parts := strings.SplitN(e, ":", 3)
		fmt.Fprintf(&b, "  - key: %s\n    status: %s\n    rounds: %s\n", parts[0], parts[1], parts[2])
	}
	list := "ledger: []\n"
	if len(entries) > 0 {
		list = "ledger:\n" + b.String()
	}
	writeRoundFileWith(t, ledgerPath(dir, round), fmt.Sprintf("---\nround: %d\n%s---\nprose\n", round, list))
}

// writeFactsReview writes round's review file with the given findings.
// The review's verdict is BLOCKING when any finding is BLOCKING and APPROVED otherwise.
func writeFactsReview(t *testing.T, dir string, round int, findings ...factsFinding) {
	t.Helper()
	review := make([]reviewFixtureFinding, len(findings))
	for i, f := range findings {
		review[i] = reviewFixtureFinding{fmt.Sprintf("F%d", i+1), string(f.severity), f.class}
	}
	writeRoundFileWith(t, roundReviewPath(dir, round), decisionReviewContent(review...))
}

// factsFinding is one finding line of a review fixture.
type factsFinding struct {
	severity burlerengine.Severity
	class    string
}

// factsLedger returns the entries of a facts fixture's ledger.
// They are two open BLOCKING entries, one of them of class decision, a resolved BLOCKING entry and an open LOW one.
func factsLedger() []evidenceEntry {
	return []evidenceEntry{
		{"alpha", "open", "design", "BLOCKING"},
		{"beta", "open", "decision", "BLOCKING"},
		{"gamma", "resolved", "design", "BLOCKING"},
		{"low", "open", "design", "LOW"},
	}
}

// factsFindings returns the findings of a facts fixture's review: two BLOCKING and one LOW.
func factsFindings() []reviewFixtureFinding {
	return []reviewFixtureFinding{{"F1", "BLOCKING", "design"}, {"F2", "LOW", "design"}, {"F3", "BLOCKING", "design"}}
}

// writeFactsRound writes round's review and ledger and its escalation record.
func writeFactsRound(t *testing.T, dir string, round int, cause EscalationCause, state escalationState) {
	t.Helper()
	writeRoundFileWith(t, roundReviewPath(dir, round), decisionReviewContent(factsFindings()...))
	writeEvidenceLedger(t, dir, round, factsLedger()...)
	if err := writeEscalation(dir, round, cause, "brief\n", "notice", state); err != nil {
		t.Fatalf("writeEscalation(round %d) = %v; want nil", round, err)
	}
}

// decisionReviewContent renders a review holding findings, BLOCKING when any finding is BLOCKING.
func decisionReviewContent(findings ...reviewFixtureFinding) string {
	verdict := "APPROVED"
	var list strings.Builder
	for _, finding := range findings {
		if finding.severity == "BLOCKING" {
			verdict = "BLOCKING"
		}
		fmt.Fprintf(&list, "  - id: %s\n    severity: %s\n    class: %s\n    location: plan.md:4\n    summary: question %s is open\n    fix: settle %s\n", finding.id, finding.severity, finding.class, finding.id, finding.id)
	}
	body := "findings: []\n"
	if list.Len() > 0 {
		body = "findings:\n" + list.String()
	}
	return fmt.Sprintf("---\nverdict: %s\n%s---\nreview prose\n", verdict, body)
}

// reviewFixtureFinding is one finding of a decision-test review: its id, severity and class.
type reviewFixtureFinding struct{ id, severity, class string }

// carriedReviewContent renders a review holding one finding F1 at severity.
// The review's verdict is BLOCKING when that severity is BLOCKING and APPROVED otherwise.
// The finding carries carries when it is not empty.
func carriedReviewContent(severity, carries string) string {
	verdict := "APPROVED"
	if severity == "BLOCKING" {
		verdict = "BLOCKING"
	}
	carriesLine := ""
	if carries != "" {
		carriesLine = "    carries: " + carries + "\n"
	}
	return fmt.Sprintf("---\nverdict: %s\nfindings:\n  - id: F1\n    severity: %s\n    class: design\n    location: plan.md:4\n    summary: question F1 is open\n    fix: settle F1\n%s---\nreview prose\n", verdict, severity, carriesLine)
}

// openFindingLedger returns a function that renders round's ledger with one open MEDIUM entry, alpha.
func openFindingLedger() func(round int) string {
	return func(round int) string {
		return evidenceLedgerContent(round, evidenceEntry{"alpha", "open", "design", "MEDIUM"})
	}
}

// writeVerdictAndLedger writes a well-formed verdict file and a ledger file at round's paths in runDir.
// The ledger file's own frontmatter round is ledgerRound, which may differ from the round its filename encodes.
func writeVerdictAndLedger(t *testing.T, runDir string, round, ledgerRound int) {
	t.Helper()
	writeRoundFileWith(t, verdictPath(runDir, round), "---\nverdict: CONVERGED\nrationale: \"looks good\"\n---\n")
	writeRoundFileWith(t, ledgerPath(runDir, round), "---\nround: "+strconv.Itoa(ledgerRound)+"\nledger: []\n---\n")
}

// layoutCirclingRun writes a review, verdict and ledger for round with the given verdict word.
func layoutCirclingRun(t *testing.T, dir string, round int, verdict string) {
	t.Helper()
	writeRoundFileWith(t, roundReviewPath(dir, round), "review\n")
	if verdict == "" {
		return
	}
	writeRoundFileWith(t, verdictPath(dir, round), bouncerVerdictContent(verdict))
	writeRoundFileWith(t, ledgerPath(dir, round), bouncerLedgerContent(round))
}

// writeRoundFile writes a placeholder file at path, creating its parent directory.
func writeRoundFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatalf("WriteFile(%s): %v", path, err)
	}
}

// writeRoundPair writes round n's review, fixer-report and acceptance record under runDir.
// That makes the round complete but not judged.
func writeRoundPair(t *testing.T, runDir string, n int) {
	t.Helper()
	writeRoundFile(t, roundReviewPath(runDir, n))
	writeRoundFile(t, roundFixerReportPath(runDir, n))
	if err := writeAcceptance(runDir, n, "digest"); err != nil {
		t.Fatalf("writeAcceptance(round %d): %v", n, err)
	}
}

// writeJudgedRound writes round n's own files plus the CONTINUE verdict and ledger of a rejected round.
// This is the complete on-disk state of a rejected round, one that may be advanced past.
// The verdict is CONTINUE rather than CONVERGED, since a CONVERGED round ends its segment and no round follows it.
func writeJudgedRound(t *testing.T, runDir string, n int) {
	t.Helper()
	writeRoundPair(t, runDir, n)
	writeRoundFileWith(t, verdictPath(runDir, n), bouncerVerdictContent("CONTINUE"))
	writeRoundFileWith(t, ledgerPath(runDir, n), bouncerLedgerContent(n))
}

// writeRoundFileWith writes content at path, creating its parent directory.
func writeRoundFileWith(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%s): %v", path, err)
	}
}

// writeAgentOutput writes content at path as a fake agent does, creating its parent directory first.
// A write that fails leaves no file, which the test's own assertions report.
func writeAgentOutput(path, content string) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	_ = os.WriteFile(path, []byte(content), 0o644)
}

// agentRoundFileName matches the name of a round file that an agent writes, capturing its round and kind.
var agentRoundFileName = regexp.MustCompile(`^round-(\d+)-(review|fixer-report|bouncer-verdict|bouncer-ledger|focus|verification)\.md$`)

// agentRoleOfKind names the role folder that holds each kind of agent round file.
var agentRoleOfKind = map[string]string{
	"review":          "reviewer",
	"fixer-report":    "fixer",
	"bouncer-verdict": "judge",
	"bouncer-ledger":  "judge",
	"focus":           "focus",
	"verification":    "verifier",
}

// roundFile returns where the file named name lies in the run directory dir:
// an agent's round file in the folder of its round and role, and any other file in dir itself.
func roundFile(dir, name string) string {
	match := agentRoundFileName.FindStringSubmatch(name)
	if match == nil {
		return filepath.Join(dir, name)
	}
	return filepath.Join(dir, "round-"+match[1], agentRoleOfKind[match[2]], name)
}

// writeAcceptedRound writes round n's review and its acceptance record, the state a finished review row leaves.
func writeAcceptedRound(t *testing.T, runDir string, n int, digest string) {
	t.Helper()
	writeRoundFile(t, roundReviewPath(runDir, n))
	if err := writeAcceptance(runDir, n, digest); err != nil {
		t.Fatalf("writeAcceptance(round %d): %v", n, err)
	}
}

// writeCompleteRound writes round n's review, the engine's fixer-report and a snapshot record with decisions_routed.
// It overwrites whatever files the round holds, and leaves the state a round whose fix half ended leaves.
func writeCompleteRound(t *testing.T, runDir string, n int, routed bool) {
	t.Helper()
	writeRoundFileWith(t, roundReviewPath(runDir, n), contextReview)
	writeRoundFileWith(t, roundFixerReportPath(runDir, n), contextEngineReport)
	err := updateRoundSnapshot(runDir, n, func(rec *roundSnapshot, _ bool) { rec.DecisionsRouted = &routed })
	if err != nil {
		t.Fatalf("updateRoundSnapshot(round %d) = %v; want nil", n, err)
	}
}

// writeEscalationRecord writes round 1's escalation record with the given cause.
func writeEscalationRecord(t *testing.T, dir string, cause EscalationCause) {
	t.Helper()
	if err := writeEscalation(dir, 1, cause, "brief\n", "notice", escalationState{}); err != nil {
		t.Fatalf("writeEscalation error = %v; want nil", err)
	}
}

// recordCirclingDecisionOverEscalation escalates round with cause circling, then records d as the decision on it.
func recordCirclingDecisionOverEscalation(t *testing.T, runDir string, round int, d CirclingDecision) {
	t.Helper()
	if err := writeEscalation(runDir, round, EscalationCircling, "brief\n", "notice", escalationState{}); err != nil {
		t.Fatalf("writeEscalation(round %d) = %v; want nil", round, err)
	}
	if _, _, err := RecordCirclingDecision(runDir, d); err != nil {
		t.Fatalf("RecordCirclingDecision(%s) = %v; want nil", d, err)
	}
}

// recordDecision records d for round 2 and fails the test unless it records the cause decision.
func recordDecision(t *testing.T, cfg *BouncerConfig, d CirclingDecision) {
	t.Helper()
	if round, cause, err := RecordCirclingDecision(cfg.RunDir, d); err != nil || round != 2 || cause != EscalationDecision {
		t.Fatalf("RecordCirclingDecision(%s) = (%d, %q, %v); want (2, decision, nil)", d, round, cause, err)
	}
}

// requireArchived fails the test unless the file base of the run directory dir has exactly want stamped siblings.
// The siblings lie in the file's own folder, and an absent folder has none.
func requireArchived(t *testing.T, dir, base string, want int) {
	t.Helper()
	folder := filepath.Dir(roundFile(dir, base))
	got := 0
	if _, err := os.Stat(folder); !errors.Is(err, os.ErrNotExist) {
		got = stampedSiblingCount(t, folder, base)
	}
	if got != want {
		t.Errorf("stamped siblings of %s = %d; want %d", base, got, want)
	}
}

// archivedSiblings counts the archived siblings of runDir.
func archivedSiblings(t *testing.T, runDir string) int {
	t.Helper()
	return stampedSiblingCount(t, filepath.Dir(runDir), filepath.Base(runDir))
}

// archivedSiblingPath returns the path original is archived to when the archive time is instant,
// and no same-second collision exists.
func archivedSiblingPath(original string, instant time.Time) string {
	dir := filepath.Dir(original)
	ext := filepath.Ext(original)
	base := strings.TrimSuffix(filepath.Base(original), ext)
	stamp := instant.UTC().Format(archiveTimestampFormat)
	return filepath.Join(dir, fmt.Sprintf("%s-%s%s", base, stamp, ext))
}

// archivedRunDirPath returns the sibling path an archived run directory takes for instant.
// suffix names the same-second collision slot: "" for the first, "-1" for the second, and so on.
func archivedRunDirPath(runDir string, instant time.Time, suffix string) string {
	return archivedSiblingPath(runDir, instant) + suffix
}

// assertNoArchivedRunDirSibling fails t if runDir's parent holds an entry named runDir's base name plus a "-" suffix.
// Such an entry is the shape of an archived run directory, so its absence shows the clear did not fire.
func assertNoArchivedRunDirSibling(t *testing.T, runDir string) {
	t.Helper()
	if got := archivedSiblings(t, runDir); got != 0 {
		t.Errorf("archived run-dir siblings = %d; want 0, the clear must not have fired", got)
	}
}

// stampedSiblingCount reports how many entries in dir share base's stem but not its exact name.
// A count of zero shows that nothing was archived.
func stampedSiblingCount(t *testing.T, dir, base string) int {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%s) = %v; want nil", dir, err)
	}
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	count := 0
	for _, e := range entries {
		if e.Name() != base && strings.HasPrefix(e.Name(), stem+"-") {
			count++
		}
	}
	return count
}
