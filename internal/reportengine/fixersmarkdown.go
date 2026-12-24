// fixersmarkdown.go renders a FixerReport as markdown: the selection, a table of runs and rows, then the total.

package reportengine

import (
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/durfmt"
)

// HeadingFixerRuns and HeadingFixerTotal are the level-two headings of a rendered fixer report.
const (
	HeadingFixerRuns  = "## Fixers per run and row"
	HeadingFixerTotal = "## Total"
)

// fixerTallyHeader is the column header of a fixer tally, in the order its cells are written.
var fixerTallyHeader = []string{"Episodes", "Done", "Dead", "Timeouts", "Interrupted", "Running", "Passed", "Handed back", "Pending", "Terminal", "Fixer time", "Timed"}

// RenderFixerMarkdown renders report as one document.
// It holds the selection the report was computed over, one table row per run and row, then the total over every run.
func RenderFixerMarkdown(report FixerReport) string {
	var b strings.Builder
	b.WriteString("# Fixer report\n\n")
	s := report.Selection
	fmt.Fprintf(&b, "- records branch: %s at %s\n", s.RecordsBranch, s.RecordsTip)
	fmt.Fprintf(&b, "- since: %s\n", s.Since.UTC().Format("2006-01-02"))
	fmt.Fprintf(&b, "- snapshot: %s\n", s.SnapshotAt.UTC().Format(time.RFC3339))
	fixedTags := map[string]bool{}
	for _, run := range report.Runs {
		fixedTags[run.Tag] = true
	}
	fmt.Fprintf(&b, "- runs: %d, with a fixer: %d, findings: %d\n", s.Runs, len(fixedTags), len(report.Findings))

	b.WriteString("\n" + HeadingFixerRuns + "\n\n")
	rows := make([][]string, len(report.Runs))
	for i, run := range report.Runs {
		rows[i] = append([]string{run.Tag, run.Row}, fixerTallyColumns(run.FixerTally)...)
	}
	table(&b, append([]string{"Tag", "Row"}, fixerTallyHeader...), rows)

	b.WriteString("\n" + HeadingFixerTotal + "\n\n")
	var total [][]string
	if report.Total.Episodes > 0 {
		total = [][]string{fixerTallyColumns(report.Total)}
	}
	table(&b, fixerTallyHeader, total)
	return b.String()
}

// fixerTallyColumns spells a tally's counts, then its summed time, then the count of timed episodes.
func fixerTallyColumns(t FixerTally) []string {
	return []string{
		fmt.Sprint(t.Episodes), fmt.Sprint(t.Done), fmt.Sprint(t.Dead), fmt.Sprint(t.Timeouts), fmt.Sprint(t.Interrupted),
		fmt.Sprint(t.Running), fmt.Sprint(t.Passed), fmt.Sprint(t.HandedBack),
		fmt.Sprint(t.Pending), fmt.Sprint(t.Terminal),
		durfmt.FormatSeconds(time.Duration(t.Seconds) * time.Second), fmt.Sprint(t.Timed),
	}
}
