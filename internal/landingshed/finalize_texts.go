// finalize_texts.go composes the texts of a Finalize landing and their section of flaky test failures.
// The texts are the pull request's title and body and the landing commit's message.

package landingshed

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/summaryparser"
)

// flakyHeading opens the landing texts' section listing the gate failures a rerun on the same head did not repeat.
const flakyHeading = "## Flaky test failures"

// landingTexts composes from summary and credit the GitHub merge's title and body and the landing commit's message.
// The body and the message carry the flaky section after summary's body.
// The section lists each gate failure of this process that passed when run once more on the same head.
// The message ends in the trailer that names the run, so the landing is found on the parent branch.
func (fz *Finalize) landingTexts(summary summaryparser.Summary, credit string) (title, body, message string) {
	summary.Body = strings.TrimSpace(withSection(summary.Body, fz.flakySection()))
	message = fmt.Sprintf("%s\n\n%s: %s", strings.TrimRight(summary.LandingMessage(credit), "\n"), fabriclayout.LandingTrailerKey, fz.deps.Slug)
	return summary.Title, bodyWithCredit(summary.Body, credit), message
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
