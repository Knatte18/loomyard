// researchpreamble_test.go guards `PATTERN-research-preamble`:
// every report the research index lists opens with the preamble the index defines,
// and each index entry's outcome agrees with its report's status.

package main

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"testing/fstest"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/retroengine"
	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The statuses a report's preamble may hold.
const (
	researchStatusOpen       = "open"
	researchStatusActedOn    = "acted-on"
	researchStatusDeclined   = "declined"
	researchStatusSuperseded = "superseded"
)

// researchStatuses lists every status a report's preamble may hold.
var researchStatuses = []string{researchStatusOpen, researchStatusActedOn, researchStatusDeclined, researchStatusSuperseded}

// researchStatusWords are the statuses an index entry's outcome opens with; an acted-on study's outcome opens with none.
var researchStatusWords = []string{researchStatusOpen, researchStatusDeclined, researchStatusSuperseded}

// researchUnknown is what a preamble field holds when the sources do not give it.
const researchUnknown = "unknown"

// researchMinReports is the vacuous-scan floor for the reports the index lists.
const researchMinReports = 100

// The lines that frame an index entry's outcome and a report's preamble.
const (
	researchOutcomePrefix = "  Outcome: "
	researchPreambleOpen  = "```yaml"
	researchPreambleClose = "```"
)

var (
	// researchEntryPattern matches an index entry line and captures its report's path, relative to the index.
	researchEntryPattern = regexp.MustCompile(`^- \[[^\]]*\]\(([^)\s]+)\)`)
	// researchListLinkPattern matches a list item that opens with a link, whatever its indent, bullet or link target.
	researchListLinkPattern = regexp.MustCompile(`^\s*(?:[-*+]|\d+[.)])\s+\[.*\]\(`)
	// researchLinkPattern captures the target of each markdown link in an outcome.
	researchLinkPattern   = regexp.MustCompile(`\]\(([^)\s]+)\)`)
	researchDatePattern   = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	researchCommitPattern = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
	// researchLeadWordPattern captures the word an outcome opens with.
	researchLeadWordPattern = regexp.MustCompile(`^[a-z-]+`)
)

// researchPreamble is the fenced yaml block right under a report's title.
type researchPreamble struct {
	Date    string `yaml:"date"`
	Commit  string `yaml:"commit"`
	By      string `yaml:"by"`
	Status  string `yaml:"status"`
	Outcome string `yaml:"outcome"`
}

// researchIndexEntry is one report the index lists, with the outcome on the line below its entry, empty when it has none.
type researchIndexEntry struct {
	line    int
	report  string
	outcome string
}

// parseResearchIndex returns the index's entries in order, each report path relative to the index's directory.
// It also returns the numbers of the lines that list a link in a shape no entry takes.
func parseResearchIndex(index []byte) (entries []researchIndexEntry, misshapen []int) {
	lines := strings.Split(string(index), "\n")
	for i, line := range lines {
		match := researchEntryPattern.FindStringSubmatch(line)
		if match == nil {
			if researchListLinkPattern.MatchString(line) {
				misshapen = append(misshapen, i+1)
			}
			continue
		}
		entry := researchIndexEntry{line: i + 1, report: match[1]}
		if i+1 < len(lines) {
			if outcome, found := strings.CutPrefix(lines[i+1], researchOutcomePrefix); found {
				entry.outcome = outcome
			}
		}
		entries = append(entries, entry)
	}
	return entries, misshapen
}

// parseResearchPreamble returns the preamble of report.
// It is a yaml fence that is the first non-blank line after the `# ` title.
// The preamble holds the five fields and no other key.
func parseResearchPreamble(report []byte) (researchPreamble, error) {
	lines := strings.Split(string(report), "\n")
	if !strings.HasPrefix(lines[0], "# ") {
		return researchPreamble{}, fmt.Errorf("does not open with a `# ` title")
	}
	start := 1
	for start < len(lines) && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	if start == len(lines) || lines[start] != researchPreambleOpen {
		return researchPreamble{}, fmt.Errorf("has no fenced yaml preamble right under its title")
	}
	end := start + 1
	for end < len(lines) && lines[end] != researchPreambleClose {
		end++
	}
	if end == len(lines) {
		return researchPreamble{}, fmt.Errorf("has a preamble fence that is never closed")
	}
	decoder := yaml.NewDecoder(strings.NewReader(strings.Join(lines[start+1:end], "\n")))
	decoder.KnownFields(true)
	var preamble researchPreamble
	if err := decoder.Decode(&preamble); err != nil {
		return researchPreamble{}, fmt.Errorf("has a preamble that is not the five fields: %v", err)
	}
	return preamble, nil
}

// researchPreambleProblems returns what is wrong with preamble, the preamble of the report at reportPath in fsys.
func researchPreambleProblems(fsys fs.FS, reportPath string, preamble researchPreamble) []string {
	var problems []string
	fields := []struct {
		name, value  string
		mayBeUnknown bool
	}{
		{"date", preamble.Date, true},
		{"commit", preamble.Commit, true},
		{"by", preamble.By, true},
		{"status", preamble.Status, false},
		{"outcome", preamble.Outcome, false},
	}
	for _, field := range fields {
		if strings.TrimSpace(field.value) != "" {
			continue
		}
		problem := fmt.Sprintf("preamble field %s is missing", field.name)
		if field.mayBeUnknown {
			problem += fmt.Sprintf("; write %s where the sources do not give it", researchUnknown)
		}
		problems = append(problems, problem)
	}
	if strings.TrimSpace(preamble.Outcome) == researchUnknown {
		problems = append(problems, fmt.Sprintf("preamble outcome is %s; an outcome always has a value", researchUnknown))
	}
	if preamble.Date != "" && preamble.Date != researchUnknown && !researchDatePattern.MatchString(preamble.Date) {
		problems = append(problems, fmt.Sprintf("preamble date %q is neither YYYY-MM-DD nor %s", preamble.Date, researchUnknown))
	}
	if preamble.Commit != "" && preamble.Commit != researchUnknown && !researchCommitPattern.MatchString(preamble.Commit) {
		problems = append(problems, fmt.Sprintf("preamble commit %q is neither a hex commit nor %s", preamble.Commit, researchUnknown))
	}
	if preamble.Status != "" && !slices.Contains(researchStatuses, preamble.Status) {
		problems = append(problems, fmt.Sprintf("preamble status %q is not one of %s", preamble.Status, strings.Join(researchStatuses, ", ")))
	}
	switch preamble.Status {
	case researchStatusDeclined:
		reason := strings.TrimLeft(strings.TrimPrefix(strings.TrimSpace(preamble.Outcome), researchStatusDeclined), " ;,.:-")
		if reason == "" {
			problems = append(problems, "a declined study's outcome does not say why it was declined")
		}
	case researchStatusSuperseded:
		if !linksAnotherFile(fsys, reportPath, preamble.Outcome) {
			problems = append(problems, "a superseded study's outcome does not link the report of the study that replaced it")
		}
	}
	return problems
}

// linksAnotherFile reports whether text holds a markdown link to a file in fsys that is not the report at reportPath.
// A link's target is read against the report's directory.
func linksAnotherFile(fsys fs.FS, reportPath, text string) bool {
	for _, match := range researchLinkPattern.FindAllStringSubmatch(text, -1) {
		target, _, _ := strings.Cut(match[1], "#")
		linked := path.Join(path.Dir(reportPath), target)
		info, err := fs.Stat(fsys, linked)
		if err == nil && !info.IsDir() && linked != reportPath {
			return true
		}
	}
	return false
}

// researchOutcomeDisagreement returns why an index entry's outcome disagrees with status, its report's status.
// It returns "" when they agree.
// The outcome of an open, declined or superseded study opens with that status.
// An acted-on study's outcome opens with none of them.
func researchOutcomeDisagreement(outcome, status string) string {
	word := researchLeadWordPattern.FindString(outcome)
	switch {
	case status == researchStatusActedOn && slices.Contains(researchStatusWords, word):
		return fmt.Sprintf("its index outcome opens %q, but its preamble's status is %s", word, status)
	case status != researchStatusActedOn && word != status:
		return fmt.Sprintf("its index outcome does not open %q, its preamble's status", status)
	}
	return ""
}

// researchPreambleFailures checks the reports that the index at indexPath in fsys lists.
// It returns one sorted failure line per break of `PATTERN-research-preamble`, and how many reports the index lists.
func researchPreambleFailures(fsys fs.FS, indexPath string) ([]string, int, error) {
	index, err := fs.ReadFile(fsys, indexPath)
	if err != nil {
		return nil, 0, err
	}
	entries, misshapen := parseResearchIndex(index)
	var failures []string
	for _, line := range misshapen {
		failures = append(failures, fmt.Sprintf("%s: the index entry on line %d is not in the `- [name](path)` shape", indexPath, line))
	}
	for _, entry := range entries {
		reportPath := path.Join(path.Dir(indexPath), entry.report)
		if entry.outcome == "" {
			failures = append(failures, fmt.Sprintf("%s: its index entry on line %d has no outcome line below it", reportPath, entry.line))
		}
		report, err := fs.ReadFile(fsys, reportPath)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: listed in the index but unreadable: %v", reportPath, err))
			continue
		}
		preamble, err := parseResearchPreamble(report)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", reportPath, err))
			continue
		}
		for _, problem := range researchPreambleProblems(fsys, reportPath, preamble) {
			failures = append(failures, fmt.Sprintf("%s: %s", reportPath, problem))
		}
		if entry.outcome == "" || !slices.Contains(researchStatuses, preamble.Status) {
			continue
		}
		if disagreement := researchOutcomeDisagreement(entry.outcome, preamble.Status); disagreement != "" {
			failures = append(failures, fmt.Sprintf("%s: %s", reportPath, disagreement))
		}
	}
	sort.Strings(failures)
	return failures, len(entries), nil
}

// TestResearchPreamble_ListedReportsOpenWithThePreamble holds every report the research index lists to its preamble.
// It fails for a report with no preamble right under its title.
// It fails for a missing or malformed field, an unknown outcome, and a status outside the four.
// It fails for a declined study that does not say why, and for a superseded one that links no successor.
// It also fails for a misshapen index entry, and for one whose outcome disagrees with its report's status.
//
//lym:guard
//lym:watch docs/research/*.md docs/research/*/*.md docs/research/*/*/*.md docs/research/*/*/*/*.md docs/research/*/*/*/*/*.md
//lym:watch internal/retroengine/*.go internal/testkit/scankit/*.go
func TestResearchPreamble_ListedReportsOpenWithThePreamble(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	failures, listed, err := researchPreambleFailures(os.DirFS(scankit.Root(t)), retroengine.ResearchIndexRel)
	if err != nil {
		t.Fatalf("read the research index: %v", err)
	}
	scankit.RequireFloor(t, listed, researchMinReports, "research index entries")
	if len(failures) > 0 {
		t.Errorf("`PATTERN-research-preamble` violated; %s defines the preamble:\n%s", retroengine.ResearchIndexRel, strings.Join(failures, "\n"))
	}
}

func TestResearchPreamble_FailuresNameTheBreak(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const fence = "```"
	report := func(fields string) string {
		return "# A study\n\n" + fence + "yaml\n" + fields + fence + "\n\nBody.\n"
	}
	const open = "date: 2026-12-03\ncommit: b7b1c294e\nby: a-study, darn writer on claude-opus-5-5\nstatus: open\noutcome: open; nothing has acted on it.\n"
	tests := []struct {
		name string
		// outcome is the index entry's outcome, with any index lines that follow it.
		outcome string
		report  string
		want    []string
	}{
		{"OpenStudy", "open; nothing has acted on it.", report(open), nil},
		{"UnknownDateAndCommit", "declined; no change was needed.",
			report("date: unknown\ncommit: unknown\nby: unknown\nstatus: declined\noutcome: >-\n  declined; no change was needed.\n"), nil},
		{"SupersededLinkingItsSuccessor", "superseded; the later study replaced it.",
			report("date: 2026-12-03\ncommit: b7b1c294e\nby: unknown\nstatus: superseded\noutcome: superseded by [later](later.md).\n"), nil},
		{"OutcomeLineInPlaceOfThePreamble", "open; nothing.", "# A study\n\nOutcome: open; nothing.\n",
			[]string{"docs/study.md: has no fenced yaml preamble right under its title"}},
		{"PreambleAboveTheTitle", "open; nothing.", fence + "yaml\n" + open + fence + "\n\n# A study\n",
			[]string{"docs/study.md: does not open with a `# ` title"}},
		{"MissingField", "open; nothing.", report(strings.Replace(open, "by: a-study, darn writer on claude-opus-5-5\n", "", 1)),
			[]string{"docs/study.md: preamble field by is missing; write unknown where the sources do not give it"}},
		{"ExtraField", "open; nothing.", report(open + "model: opus\n"),
			[]string{"docs/study.md: has a preamble that is not the five fields"}},
		{"UnknownOutcome", "unknown", report(strings.Replace(strings.Replace(open, "status: open", "status: acted-on", 1), "outcome: open; nothing has acted on it.", "outcome: unknown", 1)),
			[]string{"docs/study.md: preamble outcome is unknown; an outcome always has a value"}},
		{"MalformedDateAndCommit", "open; nothing.", report(strings.Replace(strings.Replace(open, "2026-12-03", "3 Dec", 1), "b7b1c294e", "HEAD", 1)),
			[]string{
				`docs/study.md: preamble commit "HEAD" is neither a hex commit nor unknown`,
				`docs/study.md: preamble date "3 Dec" is neither YYYY-MM-DD nor unknown`,
			}},
		{"StatusOutsideTheFour", "done; it landed.", report(strings.Replace(open, "status: open", "status: done", 1)),
			[]string{`docs/study.md: preamble status "done" is not one of open, acted-on, declined, superseded`}},
		{"DeclinedWithoutAReason", "declined.", report(strings.Replace(strings.Replace(open, "status: open", "status: declined", 1), "outcome: open; nothing has acted on it.", "outcome: declined.", 1)),
			[]string{"docs/study.md: a declined study's outcome does not say why it was declined"}},
		{"SupersededLinkingNoFile", "superseded; replaced.",
			report("date: 2026-12-03\ncommit: b7b1c294e\nby: unknown\nstatus: superseded\noutcome: superseded by [later](gone.md).\n"),
			[]string{"docs/study.md: a superseded study's outcome does not link the report of the study that replaced it"}},
		{"SupersededLinkingItself", "superseded; replaced.",
			report("date: 2026-12-03\ncommit: b7b1c294e\nby: unknown\nstatus: superseded\noutcome: superseded by [this](study.md#body).\n"),
			[]string{"docs/study.md: a superseded study's outcome does not link the report of the study that replaced it"}},
		{"SupersededLinkingADirectory", "superseded; replaced.",
			report("date: 2026-12-03\ncommit: b7b1c294e\nby: unknown\nstatus: superseded\noutcome: superseded by [the folder](.).\n"),
			[]string{"docs/study.md: a superseded study's outcome does not link the report of the study that replaced it"}},
		{"IndexEntryInAnotherShape", "open; nothing has acted on it.\n* [star](later.md)\n- [titled](later.md \"later\")\n+ [plus](later.md)\n1. [numbered](later.md)\n  -  [spaced](later.md)\n- [nested [name]](later.md)", report(open),
			[]string{
				"docs/README.md: the index entry on line 10 is not in the `- [name](path)` shape",
				"docs/README.md: the index entry on line 5 is not in the `- [name](path)` shape",
				"docs/README.md: the index entry on line 6 is not in the `- [name](path)` shape",
				"docs/README.md: the index entry on line 7 is not in the `- [name](path)` shape",
				"docs/README.md: the index entry on line 8 is not in the `- [name](path)` shape",
				"docs/README.md: the index entry on line 9 is not in the `- [name](path)` shape",
			}},
		{"IndexOutcomeOpenForAnActedOnStudy", "open; nothing has acted on it.", report(strings.Replace(open, "status: open", "status: acted-on", 1)),
			[]string{`docs/study.md: its index outcome opens "open", but its preamble's status is acted-on`}},
		{"IndexOutcomeNotOpeningTheStatus", "the fix landed (`abc1234`).", report(open),
			[]string{`docs/study.md: its index outcome does not open "open", its preamble's status`}},
		{"IndexEntryWithoutAnOutcome", "", report(open),
			[]string{"docs/study.md: its index entry on line 3 has no outcome line below it"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			index := "# Research\n\n- [study](study.md) — a study.\n"
			if tt.outcome != "" {
				index += researchOutcomePrefix + tt.outcome + "\n"
			}
			fsys := fstest.MapFS{
				"docs/README.md": {Data: []byte(index)},
				"docs/study.md":  {Data: []byte(tt.report)},
				"docs/later.md":  {Data: []byte("# A later study\n")},
			}
			got, listed, err := researchPreambleFailures(fsys, "docs/README.md")
			if err != nil || listed != 1 {
				t.Fatalf("researchPreambleFailures() listed %d, error %v; want 1 and none", listed, err)
			}
			// The yaml decoder's own error text follows this separator, and it is no behaviour of the check.
			trimmed := make([]string, len(got))
			for i, failure := range got {
				trimmed[i], _, _ = strings.Cut(failure, ": yaml: ")
			}
			if strings.Join(trimmed, "\n") != strings.Join(tt.want, "\n") {
				t.Errorf("researchPreambleFailures() = %q; want %q", got, tt.want)
			}
		})
	}
}
