// finalize_texts.go composes the texts of a Finalize landing and their sections of fixes and of flaky test failures.
// The texts are the pull request's title and body and the landing commit's message.

package landingshed

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/summaryparser"
)

// fixesHeading opens the landing texts' section listing what the merge fixer changed.
const fixesHeading = "## Fixes made while landing"

// flakyHeading opens the landing texts' section listing the gate failures a rerun on the same head did not repeat.
const flakyHeading = "## Flaky test failures"

// landingTexts composes from summary and credit the GitHub merge's title and body and the landing commit's message.
// The body and the message carry the fixes section and then the flaky section after summary's body.
// The fixes section lists what the merge fixer has reported changing in this run so far.
// The flaky section lists each gate failure of this process that passed when run once more on the same head.
// The message ends in the trailer that names the run, so the landing is found on the parent branch.
func (fz *Finalize) landingTexts(summary summaryparser.Summary, credit string) (landingText, error) {
	fixes, err := fz.fixesSection()
	if err != nil {
		return landingText{}, err
	}
	summary.Body = strings.TrimSpace(withSection(withSection(summary.Body, fixes), fz.flakySection()))
	return landingText{
		title:   summary.Title,
		body:    bodyWithCredit(summary.Body, credit),
		message: fmt.Sprintf("%s\n\n%s: %s", strings.TrimRight(summary.LandingMessage(credit), "\n"), fabriclayout.LandingTrailerKey, fz.deps.Slug),
	}, nil
}

// fixesSection renders the section that lists, each once and oldest first, the fixes in the run's kept fixer reports.
// It is empty when they hold none.
// A report that does not parse is logged and left out.
func (fz *Finalize) fixesSection() (string, error) {
	if fz.deps.KeptDir == "" {
		return "", nil
	}
	paths, err := shedrun.LandingReportPaths(fz.deps.KeptDir, finalizeName, shedrun.LandingReportFixer)
	if err != nil {
		return "", fmt.Errorf("landingshed: %s: list the fixer's kept reports: %w", finalizeName, err)
	}
	var fixes []string
	for _, path := range paths {
		report, err := ParseFixerReport(path)
		if err != nil {
			logger.Warn("landingshed: the landing message leaves out a fixer report that does not parse", "producer", finalizeName, "path", path, "cause", err)
			continue
		}
		for _, fix := range report.Fixes {
			if !slices.Contains(fixes, fix) {
				fixes = append(fixes, fix)
			}
		}
	}
	if len(fixes) == 0 {
		return "", nil
	}
	return fixesHeading + "\n\nBeside the change described above, these fixes were made while landing, oldest first; " +
		"a later one may change or undo an earlier one:\n\n- " + strings.Join(fixes, "\n- "), nil
}

// flakySection renders the section that lists, each once, the gate failures a rerun on the same head did not repeat.
// It is empty when there were none.
func (fz *Finalize) flakySection() string {
	var failures []string
	for _, pass := range fz.flaky {
		for _, failure := range pass.failures {
			if !slices.Contains(failures, failure) {
				failures = append(failures, failure)
			}
		}
	}
	if len(failures) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(flakyHeading + "\n\nThe landing gate failed on these and passed when run once more on the same head, so no fixer ran for them:\n")
	for _, failure := range failures {
		fmt.Fprintf(&b, "\n- `%s`", failure)
	}
	return b.String()
}
