// bouncerfacts.go computes and renders the per-round facts file for the judge.
// The file holds counts per round by severity and class, and the finding keys that recur across the ledgers.
// It is an input for the judge in place of the review and fixer artifacts, and never a declared output of the judge.
// The counts never come from a second review parser,
// and the file records no review's own top-level verdict, so the judge decides from the findings alone.

package shedadapters

import (
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/fsx"
)

// severityOrder is the fixed order severities appear in, most severe first.
var severityOrder = []burlerengine.Severity{
	burlerengine.SeverityBlocking,
	burlerengine.SeverityMedium,
	burlerengine.SeverityLow,
	burlerengine.SeverityNit,
}

// classOrder is the fixed order classes appear in.
var classOrder = []burlerengine.Class{
	burlerengine.ClassDesign,
	burlerengine.ClassScope,
	burlerengine.ClassDecision,
	burlerengine.ClassConsistency,
}

// roundFactsRow is one round's counts, or the error that kept them from being computed.
type roundFactsRow struct {
	Round    int
	Err      string
	Findings int
	Severity map[burlerengine.Severity]int
	Highest  burlerengine.Severity
	Class    map[burlerengine.Class]int
	Gating   int
}

// recurringKey is a ledger key open in two or more distinct ledger rounds.
type recurringKey struct {
	Key      string
	Rounds   []int
	Reopened bool
}

// noOriginLabel is the label under which findings that carry no origin are counted in the lens section.
const noOriginLabel = "(no origin)"

// originCounts is the latest review's finding count for one origin value.
type originCounts struct {
	Origin   string
	Findings int
	Severity map[burlerengine.Severity]int
	Class    map[burlerengine.Class]int
}

// lensFacts is the lens section of a fanned segment's facts file.
// UsageErr is set when the round's usage record is missing or unreadable, leaving Fan, Lenses and Excluded empty;
// ReviewErr is set when the latest review does not parse, leaving Origins empty.
type lensFacts struct {
	Fan       string
	Lenses    []string
	UsageErr  string
	ReviewErr string
	Origins   []originCounts
	Excluded  []string
}

// roundFacts is everything the facts file for Round records.
// EarlierOpen lists every key open in at least one ledger before Round, with the ledger rounds it was open in,
// and EarlierLedgerErrs names each earlier ledger that is missing or fails to parse.
// Lenses is set only for a fanned segment.
// UsageNote is non-empty when the round's recorded fan names could not be read.
// Such a round counts as solo for lens exclusions.
// ReviewWarnings holds what the audit of Round's review forks warned of, set for any segment.
// Section is text rendered under its own heading after everything else; empty renders none.
type roundFacts struct {
	Round             int
	Rows              []roundFactsRow
	Recurring         []recurringKey
	EarlierOpen       []recurringKey
	EarlierLedgerErrs []string
	Lenses            *lensFacts
	UsageNote         string
	ReviewWarnings    []string
	Section           string
}

// computeLensFacts returns the fan and the lenses that round ran, the counts of the round's review by origin,
// and the lenses already excluded for the round's next judgment.
// A missing usage record or an unparseable review is recorded on the result.
// Every lens the round ran has an origin row, even with no findings.
func computeLensFacts(name, runDir string, round int) lensFacts {
	var facts lensFacts
	usage, err := readCompletedRoundUsage(runDir, round)
	if err != nil {
		facts.UsageErr = escapeCell(err.Error())
	} else {
		facts.Fan = usage.Fan
		facts.Lenses = usage.Lenses
		facts.Excluded, _ = excludedLenses(name, runDir, round, usage.Fan)
	}

	byOrigin := map[string]*originCounts{}
	countsFor := func(origin string) *originCounts {
		if byOrigin[origin] == nil {
			byOrigin[origin] = &originCounts{Origin: origin, Severity: map[burlerengine.Severity]int{}, Class: map[burlerengine.Class]int{}}
		}
		return byOrigin[origin]
	}
	for _, lens := range facts.Lenses {
		countsFor("lens:" + lens)
	}

	raw, err := os.ReadFile(roundReviewPath(runDir, round))
	if err == nil {
		var findings []burlerengine.Finding
		_, findings, err = burlerengine.ParseReview(raw)
		for _, f := range findings {
			origin := f.Origin
			if origin == "" {
				origin = noOriginLabel
			}
			counts := countsFor(origin)
			counts.Findings++
			counts.Severity[f.Severity]++
			counts.Class[f.Class]++
		}
	}
	if err != nil {
		facts.ReviewErr = escapeCell(err.Error())
		return facts
	}
	for _, counts := range byOrigin {
		facts.Origins = append(facts.Origins, *counts)
	}
	sort.Slice(facts.Origins, func(i, j int) bool { return facts.Origins[i].Origin < facts.Origins[j].Origin })
	return facts
}

// computeRoundFacts returns the facts for round,
// from rounds 1..round's review files and rounds 1..round-1's ledgers inside runDir.
// A review that is missing or fails to parse yields a row carrying the error text,
// and a ledger that fails to parse is skipped from the key lists and named in EarlierLedgerErrs.
func computeRoundFacts(runDir string, round int) roundFacts {
	facts := roundFacts{Round: round}
	for n := 1; n <= round; n++ {
		facts.Rows = append(facts.Rows, reviewFactsRow(runDir, n))
	}
	facts.Recurring = recurringKeys(runDir, round-1)
	for key, h := range ledgerHistories(runDir, round-1) {
		if len(h.openRounds) > 0 {
			facts.EarlierOpen = append(facts.EarlierOpen, recurringKey{Key: key, Rounds: h.openRounds, Reopened: h.reopened})
		}
	}
	sort.Slice(facts.EarlierOpen, func(i, j int) bool { return facts.EarlierOpen[i].Key < facts.EarlierOpen[j].Key })
	for n := 1; n < round; n++ {
		raw, err := os.ReadFile(ledgerPath(runDir, n))
		if err == nil {
			_, err = parseLedger(raw)
		}
		if err != nil {
			facts.EarlierLedgerErrs = append(facts.EarlierLedgerErrs, fmt.Sprintf("ledger round %d: %s", n, escapeCell(err.Error())))
		}
	}
	return facts
}

// reviewFactsRow returns the counts of one round's review file, or the error that kept them from being computed.
func reviewFactsRow(runDir string, round int) roundFactsRow {
	row := roundFactsRow{Round: round}
	raw, err := os.ReadFile(roundReviewPath(runDir, round))
	if err != nil {
		row.Err = err.Error()
		return row
	}
	_, findings, err := burlerengine.ParseReview(raw)
	if err != nil {
		row.Err = err.Error()
		return row
	}

	row.Findings = len(findings)
	row.Severity = map[burlerengine.Severity]int{}
	row.Class = map[burlerengine.Class]int{}
	for _, f := range findings {
		row.Severity[f.Severity]++
		row.Class[f.Class]++
		if f.Class == burlerengine.GatingClass && (f.Severity == burlerengine.SeverityBlocking || f.Severity == burlerengine.SeverityMedium) {
			row.Gating++
		}
	}
	for _, s := range severityOrder {
		if row.Severity[s] > 0 {
			row.Highest = s
			break
		}
	}
	return row
}

// keyHistory is what ledgers 1..last say about one key:
// the ledger rounds in which its entry was open, ascending, and whether an open entry followed a resolved one.
type keyHistory struct {
	openRounds []int
	resolved   bool
	reopened   bool
}

// ledgerHistories returns each key's keyHistory over ledgers 1..last inside runDir.
// The rounds are the ledgers' own round numbers, never the entry's judge-written rounds list.
// An unreadable or unparseable ledger contributes nothing.
func ledgerHistories(runDir string, last int) map[string]*keyHistory {
	histories := map[string]*keyHistory{}
	for n := 1; n <= last; n++ {
		raw, err := os.ReadFile(ledgerPath(runDir, n))
		if err != nil {
			continue
		}
		ledger, err := parseLedger(raw)
		if err != nil {
			continue
		}
		for _, e := range ledger.Entries {
			h := histories[e.Key]
			if h == nil {
				h = &keyHistory{}
				histories[e.Key] = h
			}
			switch e.Status {
			case "resolved":
				h.resolved = true
			case "open":
				if h.resolved {
					h.reopened = true
				}
				if len(h.openRounds) == 0 || h.openRounds[len(h.openRounds)-1] != n {
					h.openRounds = append(h.openRounds, n)
				}
			}
		}
	}
	return histories
}

// recurringKeys returns the keys that ledgers 1..last have open in two or more distinct rounds.
// A key is reopened when an earlier ledger has it resolved and a later ledger has it open.
func recurringKeys(runDir string, last int) []recurringKey {
	var out []recurringKey
	for key, h := range ledgerHistories(runDir, last) {
		if len(h.openRounds) < 2 {
			continue
		}
		out = append(out, recurringKey{Key: key, Rounds: h.openRounds, Reopened: h.reopened})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// isGatingEntry reports whether e is gating by the judge stencil's definition:
// a design finding at MEDIUM or BLOCKING, or any BLOCKING.
// An unlabelled entry is not gating.
func isGatingEntry(e ledgerEntry) bool {
	if e.Severity == burlerengine.SeverityBlocking {
		return true
	}
	return e.Class == burlerengine.GatingClass && e.Severity == burlerengine.SeverityMedium
}

// circlingEvidence returns, sorted, the keys that are gating and open in round and were open in an earlier ledger too.
// Only a key open in two rounds counts, so a rising finding count or new keys alone yield nothing.
// An unreadable or unparseable ledger round yields no evidence.
func circlingEvidence(runDir string, round int) []string {
	raw, err := os.ReadFile(ledgerPath(runDir, round))
	if err != nil {
		return nil
	}
	ledger, err := parseLedger(raw)
	if err != nil {
		return nil
	}
	earlier := ledgerHistories(runDir, round-1)
	var out []string
	for _, e := range ledger.Entries {
		if e.Status != "open" || !isGatingEntry(e) {
			continue
		}
		if h := earlier[e.Key]; h != nil && len(h.openRounds) > 0 && !slices.Contains(out, e.Key) {
			out = append(out, e.Key)
		}
	}
	sort.Strings(out)
	return out
}

// renderRoundFacts renders f as deterministic Markdown:
// a heading, one table with a row per round, and the recurring-keys list.
// The keys open in an earlier round come next, with a parse-error line per unreadable earlier ledger.
// Severities and classes keep their constant order, and keys are sorted.
func renderRoundFacts(f roundFacts) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "# Round %d facts\n\n", f.Round)

	header := []string{"Round", "Findings"}
	for _, s := range severityOrder {
		header = append(header, string(s))
	}
	header = append(header, "Highest")
	for _, c := range classOrder {
		header = append(header, string(c))
	}
	header = append(header, "Gating")
	writeTableRow(&b, header)
	sep := make([]string, len(header))
	for i := range sep {
		sep[i] = "---"
	}
	writeTableRow(&b, sep)

	for _, row := range f.Rows {
		cells := []string{fmt.Sprint(row.Round)}
		if row.Err != "" {
			cells = append(cells, "parse error: "+escapeCell(row.Err))
			for len(cells) < len(header) {
				cells = append(cells, "")
			}
			writeTableRow(&b, cells)
			continue
		}
		cells = append(cells, fmt.Sprint(row.Findings))
		for _, s := range severityOrder {
			cells = append(cells, fmt.Sprint(row.Severity[s]))
		}
		highest := string(row.Highest)
		if highest == "" {
			highest = "-"
		}
		cells = append(cells, highest)
		for _, c := range classOrder {
			cells = append(cells, fmt.Sprint(row.Class[c]))
		}
		cells = append(cells, fmt.Sprint(row.Gating))
		writeTableRow(&b, cells)
	}

	b.WriteString("\n## Recurring keys (ledger rounds each key was open in)\n\n")
	if len(f.Recurring) == 0 {
		b.WriteString("No ledger key recurs across rounds.\n")
	}
	for _, k := range f.Recurring {
		rounds := make([]string, len(k.Rounds))
		for i, r := range k.Rounds {
			rounds[i] = fmt.Sprint(r)
		}
		fmt.Fprintf(&b, "- `%s`: rounds %s", k.Key, strings.Join(rounds, ", "))
		if k.Reopened {
			b.WriteString(" (reopened)")
		}
		b.WriteString("\n")
	}

	b.WriteString("\n## Keys open in an earlier round (ledger rounds each key was open in)\n\n")
	if len(f.EarlierOpen) == 0 {
		b.WriteString("No ledger key was open in an earlier round.\n")
	}
	for _, k := range f.EarlierOpen {
		rounds := make([]string, len(k.Rounds))
		for i, r := range k.Rounds {
			rounds[i] = fmt.Sprint(r)
		}
		fmt.Fprintf(&b, "- `%s`: rounds %s\n", k.Key, strings.Join(rounds, ", "))
	}
	for _, errLine := range f.EarlierLedgerErrs {
		fmt.Fprintf(&b, "- parse error: %s\n", errLine)
	}
	if f.UsageNote != "" {
		fmt.Fprintf(&b, "\nUsage record unreadable, so this round counts as solo for lens exclusions: %s\n", escapeCell(f.UsageNote))
	}
	if f.Lenses != nil {
		renderLensFacts(&b, *f.Lenses)
	}
	if len(f.ReviewWarnings) > 0 {
		if f.Lenses == nil {
			b.WriteString("\n## Lenses\n")
		}
		renderReviewWarnings(&b, f.ReviewWarnings)
	}
	if f.Section != "" {
		fmt.Fprintf(&b, "\n## Campaign facts\n\n%s\n", strings.TrimRight(f.Section, "\n"))
	}
	return []byte(b.String())
}

// renderLensFacts writes the "## Lenses" section.
// It states the fan, the lenses run, the lenses already excluded, and a per-origin table of the latest findings.
// A missing usage record or an unparseable review renders one line saying so instead.
func renderLensFacts(b *strings.Builder, l lensFacts) {
	b.WriteString("\n## Lenses (the latest round's findings per origin)\n\n")
	if l.UsageErr != "" {
		fmt.Fprintf(b, "Usage record unreadable, so the fan and lenses run are unknown: %s\n", l.UsageErr)
	} else {
		fmt.Fprintf(b, "Fan: `%s`\n\n", l.Fan)
		fmt.Fprintf(b, "Lenses run: %s\n\n", joinOrNone(l.Lenses))
		fmt.Fprintf(b, "Lenses already excluded for the next round: %s\n", joinOrNone(l.Excluded))
	}
	if l.ReviewErr != "" {
		fmt.Fprintf(b, "\nReview unparseable, so findings per origin are unknown: %s\n", l.ReviewErr)
		return
	}
	b.WriteString("\n")
	header := []string{"Origin", "Findings"}
	for _, s := range severityOrder {
		header = append(header, string(s))
	}
	for _, c := range classOrder {
		header = append(header, string(c))
	}
	writeTableRow(b, header)
	sep := make([]string, len(header))
	for i := range sep {
		sep[i] = "---"
	}
	writeTableRow(b, sep)
	for _, o := range l.Origins {
		cells := []string{"`" + o.Origin + "`", fmt.Sprint(o.Findings)}
		for _, s := range severityOrder {
			cells = append(cells, fmt.Sprint(o.Severity[s]))
		}
		for _, c := range classOrder {
			cells = append(cells, fmt.Sprint(o.Class[c]))
		}
		writeTableRow(b, cells)
	}
}

// renderReviewWarnings writes the warnings of the round's review forks.
// When one says a fork never returned a report, it also writes what that means for a lens with no findings.
func renderReviewWarnings(b *strings.Builder, warnings []string) {
	b.WriteString("\nWarnings from the audit of the latest round's review forks:\n\n")
	for _, warning := range warnings {
		fmt.Fprintf(b, "- %s\n", escapeCell(warning))
	}
	if !slices.ContainsFunc(warnings, burlerengine.IsUnreturnedForkWarning) {
		return
	}
	b.WriteString("\nA lens whose fork never returned a report found nothing because it did not finish, so its area is not reviewed.\n" +
		"The warning does not name the lens, so while a warning that a fork never returned a report stands, " +
		"a lens with no findings is not shown to be settled.\n")
}

// joinOrNone joins names with ", " and renders none as "none".
func joinOrNone(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

// writeTableRow writes one Markdown table row.
func writeTableRow(b *strings.Builder, cells []string) {
	b.WriteString("| ")
	b.WriteString(strings.Join(cells, " | "))
	b.WriteString(" |\n")
}

// escapeCell keeps an error text on one table line.
func escapeCell(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.ReplaceAll(s, "|", `\|`)
}

// writeRoundFacts writes the round's facts file inside runDir, overwriting any earlier file.
// The lens section is written only when clusterExcludes is true, so a solo segment's file carries none.
// Its warnings identify the section as name.
// The warnings about the round's review forks are written whatever clusterExcludes is.
// A non-empty usageNote is rendered as one line saying the round's recorded fan names could not be read.
// A non-nil section is called for the round, and its text is rendered under its own heading after everything else.
func writeRoundFacts(name, runDir string, round int, clusterExcludes bool, usageNote string, section func(int) (string, error)) error {
	facts := computeRoundFacts(runDir, round)
	facts.UsageNote = usageNote
	if section != nil {
		text, err := section(round)
		if err != nil {
			return fmt.Errorf("bouncer: round %d facts section: %w", round, err)
		}
		facts.Section = text
	}
	if clusterExcludes {
		lenses := computeLensFacts(name, runDir, round)
		facts.Lenses = &lenses
	}
	if usage, err := readRoundUsage(runDir, round); err == nil {
		facts.ReviewWarnings = usage.ReviewWarnings
	}
	content := renderRoundFacts(facts)
	path := factsPath(runDir, round)
	if err := fsx.AtomicWriteInExistingDir(path, content, 0o644); err != nil {
		return fmt.Errorf("bouncer: write facts file %s: %w", path, err)
	}
	return nil
}
