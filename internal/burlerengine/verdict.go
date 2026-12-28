// verdict.go defines the review-file contract: the Verdict, Severity and Finding types.
// It also holds ParseReview, the strict parser that turns a review file's bytes into those types.
// The review-parse gate (CheckReviewFile, ReviewGate) lets a round's reviewer repair an unparseable review file.
// The review file is YAML frontmatter over unconstrained prose.
// ParseReview enforces every pinned rule fail-loud, so a malformed round can never look approved.

package burlerengine

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/codefence"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// Verdict is the round-level judgment recorded in a review file's frontmatter.
type Verdict string

// The two legal Verdict values.
// Their spelling is case-sensitive, because the review file is machine-read.
const (
	VerdictApproved Verdict = "APPROVED"
	VerdictBlocking Verdict = "BLOCKING"
)

// Severity is the per-finding severity tag.
// It is one of four fixed values, and every rubric criterion must resolve into one of them.
type Severity string

// The four legal Severity values.
const (
	SeverityBlocking Severity = "BLOCKING"
	SeverityMedium   Severity = "MEDIUM"
	SeverityLow      Severity = "LOW"
	SeverityNit      Severity = "NIT"
)

// Class is the per-finding class tag.
// It says what kind of finding it is.
// It decides who decides the finding and when a review loop stops, never whether it is fixed.
type Class string

// The four legal Class values.
const (
	// ClassDesign: the design is wrong, a decision is missing or rests on a false premise.
	ClassDesign Class = "design"
	// ClassScope: a call site, file or case the work missed.
	ClassScope Class = "scope"
	// ClassDecision: a choice left open that the author must make.
	ClassDecision Class = "decision"
	// ClassConsistency: two parts of the artifact disagree, or it departs from its own conventions.
	ClassConsistency Class = "consistency"
)

// GatingClass is the one class that decides when a review loop stops, in every segment.
// A round with no finding of this class has nothing left that holds the loop open.
const GatingClass = ClassDesign

// Finding is one review-file finding.
// Its ID is unique within the file, so it can be cited unambiguously across rounds.
// Location names the site the fix changes.
// When Fix opens with site not found, Location names where the defect shows instead.
// Summary states the problem in prose.
type Finding struct {
	ID       string   `yaml:"id"`
	Severity Severity `yaml:"severity"`
	Class    Class    `yaml:"class"`
	Location string   `yaml:"location"`
	Summary  string   `yaml:"summary"`
	// Origin is optional free-text provenance, such as `lens:<name>` or `handler`.
	// It is never validated.
	Origin string `yaml:"origin"`
	// Fix is the exact change to make and where, so a fixer can act on the review alone.
	// The parser does not require it, so a review file without it still parses;
	// the strict parse of the current round rejects a finding whose fix is empty.
	Fix string `yaml:"fix"`
	// ParentIDs names the ids of the parent's report that a finding kept from that report covers, such as P1.
	// It is optional and never validated.
	ParentIDs []string `yaml:"parent_ids"`
	// Carries names the id of the earlier round's finding this finding carries forward, empty for a new finding.
	// Parsing does not check it.
	Carries string `yaml:"carries"`
}

// reviewHeader mirrors the review file's YAML frontmatter shape.
// The decoder tolerates unknown keys, since agent-written metadata in the header is harmless.
// Prior holds the review's answer to each finding of the round before it.
type reviewHeader struct {
	Verdict  string       `yaml:"verdict"`
	Prior    []PriorEntry `yaml:"prior"`
	Findings []Finding    `yaml:"findings"`
}

// ParseReview parses the raw bytes of a review file into a Verdict and Findings.
// A valid file opens with YAML frontmatter that is present, closed and valid.
// Its verdict is exactly "APPROVED" or "BLOCKING" (case-sensitive).
// Every finding has a non-empty id, severity, class, location and summary,
// its severity and class are each one of the four legal values, and its id is unique within the file.
// A BLOCKING verdict carries at least one BLOCKING-severity finding, and an APPROVED verdict carries none.
// A self-contradictory or malformed file must never silently pass.
func ParseReview(content []byte) (Verdict, []Finding, error) {
	parsed, err := parseReviewHeader(content)
	if err != nil {
		return "", nil, err
	}
	return Verdict(parsed.Verdict), parsed.Findings, nil
}

// parseReviewHeader returns the frontmatter of the review file in content, held to every rule of a valid review file.
// The entries of its prior list are returned unchecked.
func parseReviewHeader(content []byte) (reviewHeader, error) {
	header, _, err := splitFrontmatter(content)
	if err != nil {
		return reviewHeader{}, err
	}

	var parsed reviewHeader
	if err := yaml.Unmarshal([]byte(header), &parsed); err != nil {
		return reviewHeader{}, fmt.Errorf("burler: review file frontmatter is not valid YAML: %w%s", err, quotingHint(header, err))
	}

	verdict, err := parseVerdict(parsed.Verdict)
	if err != nil {
		return reviewHeader{}, err
	}

	if err := validateFindings(parsed.Findings); err != nil {
		return reviewHeader{}, err
	}

	// A self-contradictory file (BLOCKING with nothing blocking it, or APPROVED despite a blocking finding)
	// must never look approved, so both directions are hard errors.
	blockingCount := 0
	for _, f := range parsed.Findings {
		if f.Severity == SeverityBlocking {
			blockingCount++
		}
	}
	if verdict == VerdictBlocking && blockingCount == 0 {
		return reviewHeader{}, fmt.Errorf("burler: review file verdict is BLOCKING but carries zero BLOCKING-severity findings")
	}
	if verdict == VerdictApproved && blockingCount > 0 {
		return reviewHeader{}, fmt.Errorf("burler: review file verdict is APPROVED but carries %d BLOCKING-severity finding(s) — a self-contradictory review file must never look approved", blockingCount)
	}

	return parsed, nil
}

// proseFindingHeading matches the heading line of a finding's prose block.
// The heading is `### [SEVERITY] <title>`, with SEVERITY one of the four legal severities.
var proseFindingHeading = regexp.MustCompile(`(?m)^### \[(BLOCKING|MEDIUM|LOW|NIT)\]`)

// severityWords matches the four legal severities and the common words a reviewer writes in their place.
const severityWords = `(?:BLOCKING|MEDIUM|LOW|NIT|BLOCKER|CRITICAL|SEVERE|HIGH|MAJOR|MINOR)`

// severityHeading matches a heading line of any level that opens with a severity word, whatever its case.
// The word stands in brackets or before a colon, and either may be emphasized.
// In brackets it stands alone, or a separator and more text follow it:
// a comma, a colon, a slash, a vertical bar, an opening parenthesis, or a dash with a space before it.
// Before a colon, a parenthesized part may stand between the two.
var severityHeading = regexp.MustCompile("(?i)^ {0,3}#{1,6}[ \\t]*[*_`]*(?:\\[[ \\t]*" + severityWords + "(?:[ \\t]*(?:[,:/|(][^\\]]*)?|[ \\t]+[-–—][^\\]]*)\\]|" +
	severityWords + "[*_`]*(?:[ \\t]*\\([^)]*\\)[*_`]*)?[ \\t]*:)")

// ParseCurrentReview parses the raw bytes of the current round's review file into a Verdict and Findings,
// as the strict parse.
// On top of what every review file holds, a valid current one gives every finding a fix with text in it.
// Its frontmatter has no top-level key other than verdict, findings and prior.
// No heading of it opens with a severity in any other form than `### [SEVERITY]`.
// It has as many `### [SEVERITY]` prose blocks of each severity as its frontmatter lists findings of it.
// A zero-findings result means the reviewer wrote no finding.
func ParseCurrentReview(content []byte) (Verdict, []Finding, error) {
	verdict, findings, err := ParseReview(content)
	if err != nil {
		return "", nil, err
	}
	for _, f := range findings {
		if strings.TrimSpace(f.Fix) == "" {
			return "", nil, fmt.Errorf("burler: review file finding %q is missing a non-empty fix; rewrite it with a `fix` key holding the exact change to make and where", f.ID)
		}
	}
	header, body, err := splitFrontmatter(content)
	if err != nil {
		return "", nil, err
	}
	if err := checkReviewKeys(header); err != nil {
		return "", nil, err
	}
	linesAbove := strings.Count(string(content), "\n") - strings.Count(body, "\n")
	if err := checkHeadingForms(body, linesAbove); err != nil {
		return "", nil, err
	}
	if err := checkProseBlocks(body, findings); err != nil {
		return "", nil, err
	}
	return verdict, findings, nil
}

// checkReviewKeys refuses a frontmatter header holding a top-level key other than verdict, findings and prior.
// Findings under a misspelled key would otherwise decode as no findings at all.
func checkReviewKeys(header string) error {
	var keys map[string]yaml.Node
	if err := yaml.Unmarshal([]byte(header), &keys); err != nil {
		return fmt.Errorf("burler: review file frontmatter is not valid YAML: %w", err)
	}
	var stray []string
	for key := range keys {
		if key != "verdict" && key != "findings" && key != "prior" {
			stray = append(stray, key)
		}
	}
	if len(stray) == 0 {
		return nil
	}
	sort.Strings(stray)
	return fmt.Errorf("burler: review file frontmatter has the top-level key %q; its only keys are `verdict`, `findings` and `prior`, so rewrite the frontmatter with those three", stray[0])
}

// checkHeadingForms refuses a review body in which a heading opens with a severity but not as `### [SEVERITY]`.
// A heading inside a fenced code block is a quoted example and is left alone.
// linesAbove is the number of the review file's lines above body.
func checkHeadingForms(body string, linesAbove int) error {
	lines := strings.Split(body, "\n")
	fenced := codefence.Lines(lines)
	for i, line := range lines {
		if fenced[i] || !severityHeading.MatchString(line) || proseFindingHeading.MatchString(line) {
			continue
		}
		return fmt.Errorf("burler: review file line %d has the heading %q, which is not of the form `### [SEVERITY] <title>` with SEVERITY one of %s, %s, %s or %s; rewrite a finding's heading in that form and list the finding in the frontmatter, and open no other heading with a severity",
			linesAbove+i+1, strings.TrimSpace(line), SeverityBlocking, SeverityMedium, SeverityLow, SeverityNit)
	}
	return nil
}

// checkProseBlocks refuses a review body whose `### [SEVERITY]` block count per severity differs from the frontmatter.
func checkProseBlocks(body string, findings []Finding) error {
	severities := []Severity{SeverityBlocking, SeverityMedium, SeverityLow, SeverityNit}
	prose := make(map[Severity]int, len(severities))
	for _, match := range proseFindingHeading.FindAllStringSubmatch(body, -1) {
		prose[Severity(match[1])]++
	}
	listed := make(map[Severity]int, len(severities))
	for _, f := range findings {
		listed[f.Severity]++
	}
	for _, severity := range severities {
		if prose[severity] != listed[severity] {
			return fmt.Errorf("burler: review file has %d `### [%s]` prose block(s) but %d %s finding(s) in its frontmatter; rewrite it with exactly one prose block per finding", prose[severity], severity, listed[severity], severity)
		}
	}
	return nil
}

// reviewGateAttempts is the re-prompt budget of the review-parse gate.
const reviewGateAttempts = 3

// CheckReviewFile reads the review file at path.
// It returns the strict parse's error for the file, or nil when the file parses.
func CheckReviewFile(path string) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("burler: read review file %q: %w", path, err)
	}
	_, _, err = ParseCurrentReview(content)
	return err
}

// ReviewGate returns a gate that passes when the review file at reviewPath parses.
// A missing or unparseable review file is a failed result, never a gate error:
// its findings carry the parse error verbatim, with any quoting hint, and a closing line names the file to rewrite.
func ReviewGate(reviewPath string) shuttleengine.Gate {
	return func() (shuttleengine.GateResult, error) {
		err := CheckReviewFile(reviewPath)
		if err == nil {
			return shuttleengine.GateResult{Passed: true}, nil
		}
		return shuttleengine.GateResult{
			Findings: fmt.Sprintf("%s\n\nRewrite the review file (%s) so it parses.", err.Error(), reviewPath),
		}, nil
	}
}

// ReviewGateEntry returns a gate entry that re-prompts the reviewer to repair an unparseable review file at reviewPath.
// It lets the run through once its re-prompt budget is spent, even if the file still does not parse.
func ReviewGateEntry(reviewPath string) shuttleengine.GateEntry {
	return shuttleengine.GateEntry{Name: "review", Gate: ReviewGate(reviewPath), Attempts: reviewGateAttempts, PassOnCap: true}
}

// malformedQuotedSummary matches a `summary:` line whose value opens with a double-quoted fragment
// and then carries more, unquoted content on the same line: `summary: "capital" is misspelled as "captial"`.
// That is invalid YAML, since a quoted scalar must end the value.
// A fully quoted summary never matches, also when it holds backslash-escaped quotes
// or is followed by a `#` YAML comment.
var malformedQuotedSummary = regexp.MustCompile(`(?m)^[ \t]*summary:[ \t]*"(?:[^"\\]|\\.)*"[ \t]*[^\s#]`)

// unquotedColonError is the text the YAML parser's error carries when a plain value holds a colon followed by a space.
const unquotedColonError = "mapping values are not allowed"

// quotingHint returns a diagnostic suffix for a header that parseErr refused, or "" when no hint fits.
// It covers a quoted summary fragment followed by trailing prose, and a plain value holding a colon followed by a space.
// The suffix points at the fix.
func quotingHint(header string, parseErr error) string {
	if malformedQuotedSummary.MatchString(header) {
		return " (a summary containing a \" character must be ONE double-quoted string covering the whole value, not a quoted fragment followed by trailing prose)"
	}
	if strings.Contains(parseErr.Error(), unquotedColonError) {
		return " (a value holding \": \" must be ONE double-quoted string covering the whole value, with each \" and \\ inside it escaped by a backslash)"
	}
	return ""
}

// splitFrontmatter extracts the YAML header text between the file's opening and closing "---" delimiter lines.
// It returns the body below the closing delimiter.
// CRLF content parses identically to LF content.
func splitFrontmatter(content []byte) (header, body string, err error) {
	lines := strings.Split(string(content), "\n")
	if len(lines) == 0 || strings.TrimRight(lines[0], "\r") != "---" {
		return "", "", fmt.Errorf("burler: review file must open with a \"---\" frontmatter delimiter line")
	}

	closingIdx := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimRight(lines[i], "\r") == "---" {
			closingIdx = i
			break
		}
	}
	if closingIdx == -1 {
		return "", "", fmt.Errorf("burler: review file frontmatter is missing its closing \"---\" delimiter line")
	}

	header = strings.Join(lines[1:closingIdx], "\n")
	if strings.TrimSpace(header) == "" {
		return "", "", fmt.Errorf("burler: review file frontmatter is empty")
	}
	return header, strings.Join(lines[closingIdx+1:], "\n"), nil
}

// parseVerdict validates raw against the two legal verdict values, case-sensitively.
// The review file is machine-read, so a lowercase or misspelled verdict must never default silently.
func parseVerdict(raw string) (Verdict, error) {
	switch Verdict(raw) {
	case VerdictApproved, VerdictBlocking:
		return Verdict(raw), nil
	default:
		return "", fmt.Errorf("burler: review file verdict must be exactly %q or %q, got %q", VerdictApproved, VerdictBlocking, raw)
	}
}

// validateFindings enforces the per-finding rules that do not depend on the verdict:
// every finding has a non-empty id, severity, location, summary and class;
// severity and class are in their vocabularies; and ids are unique.
func validateFindings(findings []Finding) error {
	seenIDs := make(map[string]bool, len(findings))
	for _, f := range findings {
		if strings.TrimSpace(f.ID) == "" {
			return fmt.Errorf("burler: review file finding is missing a non-empty id")
		}
		if strings.TrimSpace(string(f.Severity)) == "" {
			return fmt.Errorf("burler: review file finding %q is missing a non-empty severity", f.ID)
		}
		if strings.TrimSpace(f.Location) == "" {
			return fmt.Errorf("burler: review file finding %q is missing a non-empty location", f.ID)
		}
		if strings.TrimSpace(f.Summary) == "" {
			return fmt.Errorf("burler: review file finding %q is missing a non-empty summary", f.ID)
		}
		switch f.Severity {
		case SeverityBlocking, SeverityMedium, SeverityLow, SeverityNit:
		default:
			return fmt.Errorf("burler: review file finding %q has unknown severity %q; want one of %q, %q, %q, %q", f.ID, f.Severity, SeverityBlocking, SeverityMedium, SeverityLow, SeverityNit)
		}
		if strings.TrimSpace(string(f.Class)) == "" {
			return fmt.Errorf("burler: review file finding %q is missing a non-empty class; want one of %q, %q, %q, %q", f.ID, ClassDesign, ClassScope, ClassDecision, ClassConsistency)
		}
		switch f.Class {
		case ClassDesign, ClassScope, ClassDecision, ClassConsistency:
		default:
			return fmt.Errorf("burler: review file finding %q has unknown class %q; want one of %q, %q, %q, %q", f.ID, f.Class, ClassDesign, ClassScope, ClassDecision, ClassConsistency)
		}
		if seenIDs[f.ID] {
			return fmt.Errorf("burler: review file has duplicate finding id %q", f.ID)
		}
		seenIDs[f.ID] = true
	}
	return nil
}
