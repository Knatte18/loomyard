// fixerreport.go declares the merge fixer's report model and ParseFixerReport,
// and the verdict-and-sections reader for the fixer's and the fix review's reports.
// ParseFixerReport is the one reader of the report format that contracts/specs/landing-fixer-report-spec.md defines.

package landingshed

import (
	"fmt"
	"os"
	"slices"
	"strings"
)

// FixerVerdict is the verdict on a merge fixer report's first line.
type FixerVerdict string

const (
	// FixerFixed is the verdict of a fixer that made every change the failure needed.
	FixerFixed FixerVerdict = "fixed"
	// FixerEscalate is the verdict of a fixer whose fix needs a decision the decision record does not make.
	FixerEscalate FixerVerdict = "escalate"
)

// fixerReportSpecName is the spec a fixer report's format errors point the reader to.
const fixerReportSpecName = "landing-fixer-report-spec.md"

// fixerVerdictPrefix opens a fixer report's first line.
const fixerVerdictPrefix = "verdict: "

// FixerReport is the parsed form of a merge fixer's end-of-turn report.
// ParentChanges and Fixes hold one entry per bullet with the bullet marker removed.
// Conflict is the trimmed `## Conflict` text, set on an escalate report only.
type FixerReport struct {
	Verdict       FixerVerdict
	ParentChanges []string
	Fixes         []string
	Conflict      string
}

// ParseFixerReport reads the fixer report at path.
// A missing file is an error wrapping fs.ErrNotExist.
func ParseFixerReport(path string) (FixerReport, error) {
	parsed, err := parseVerdictReport(path, "fixer", fixerReportSpecName, string(FixerFixed), string(FixerEscalate))
	if err != nil {
		return FixerReport{}, err
	}
	report := FixerReport{
		Verdict:       FixerVerdict(parsed.verdict),
		ParentChanges: bullets(parsed.sections["Parent changes"]),
		Fixes:         bullets(parsed.sections["Fixes"]),
	}
	if report.Verdict == FixerEscalate {
		report.Conflict = strings.TrimSpace(strings.Join(parsed.sections["Conflict"], "\n"))
		if report.Conflict == "" {
			return FixerReport{}, fmt.Errorf("landingshed: fixer report %s: an escalate report needs a non-empty \"## Conflict\" section, per %s", path, fixerReportSpecName)
		}
	}
	return report, nil
}

// verdictReport is a session report laid out as a verdict on its first line, then sections under `## ` headings.
type verdictReport struct {
	verdict string
	// sections holds the lines under each heading, keyed by the heading's text.
	sections map[string][]string
}

// parseVerdictReport reads the kind report at path, whose first line is fixerVerdictPrefix and one of verdicts.
// verdicts holds at least two.
// A missing file is an error wrapping fs.ErrNotExist.
func parseVerdictReport(path, kind, spec string, verdicts ...string) (verdictReport, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return verdictReport{}, fmt.Errorf("landingshed: read %s report %s: %w", kind, path, err)
	}
	lines := strings.Split(string(data), "\n")
	first := strings.TrimSpace(lines[0])
	verdict, ok := strings.CutPrefix(first, fixerVerdictPrefix)
	if !ok || !slices.Contains(verdicts, verdict) {
		return verdictReport{}, fmt.Errorf("landingshed: %s report %s: line 1 %q is no known verdict; the first line is %q or %q, per %s",
			kind, path, first, fixerVerdictPrefix+verdicts[0], fixerVerdictPrefix+verdicts[1], spec)
	}
	report := verdictReport{verdict: verdict, sections: map[string][]string{}}
	section := ""
	for _, line := range lines[1:] {
		if heading, ok := strings.CutPrefix(line, "## "); ok {
			section = strings.TrimSpace(heading)
			continue
		}
		report.sections[section] = append(report.sections[section], line)
	}
	return report, nil
}

// bullets returns the `- ` items of lines, each on one line with its marker removed.
// An indented line under an item belongs to that item.
func bullets(lines []string) []string {
	var items []string
	itemIndent := 0
	for _, line := range lines {
		text := strings.TrimSpace(line)
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		item, marked := strings.CutPrefix(text, "- ")
		switch {
		case marked && (len(items) == 0 || indent <= itemIndent):
			items = append(items, item)
			itemIndent = indent
		case indent > 0 && text != "" && len(items) > 0:
			items[len(items)-1] += " " + item
		}
	}
	return items
}
