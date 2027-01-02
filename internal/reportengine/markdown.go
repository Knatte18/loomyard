// markdown.go renders a Report as markdown: the selection, then one section per board question.
// Each section is a table over the report's weeks, or over its versions when it groups by them.

package reportengine

import (
	"fmt"
	"sort"
	"strings"
)

// noData is what a figure no run or fix carries renders as.
const noData = "no data"

// The section headings of the markdown report, one per board question.
const (
	HeadingWakes      = "## Do orch wakes per run fall?"
	HeadingStops      = "## Do the same stop and failure classes recur?"
	HeadingFreshFixes = "## Does the fresh-code fix share fall?"
	HeadingRounds     = "## Do review rounds per segment fall?"
	// HeadingOrchSettles heads the section on how long the orch took to settle the stops handed back to it.
	HeadingOrchSettles = "## How long does the orch take to settle a stop?"
)

// figureGroup is one group of a rendered table: the cell that leads each of its rows, and its figures.
type figureGroup struct {
	label   string
	figures Figures
}

// figureGroups returns the groups the tables of r are rendered over, with the heading of the column that names them.
// They are the versions of a report that groups by them, and the weeks of any other.
func figureGroups(r Report) (heading string, groups []figureGroup) {
	if r.Selection.By != "" {
		for _, version := range r.Versions {
			groups = append(groups, figureGroup{label: version.Version, figures: version.Figures})
		}
		return versionHeading(r.Selection.By), groups
	}
	for _, week := range r.Weeks {
		groups = append(groups, figureGroup{label: week.Week, figures: week.Figures})
	}
	return "Week", groups
}

// versionHeading returns the heading of a column of the versions by names.
func versionHeading(by string) string {
	if by == GroupByLymBuild {
		return "Lym build"
	}
	return "Engine version"
}

// RenderMarkdown renders r as one document: the selection it was computed over, then one section per board question.
// A report that groups by a version shows its versions in place of its weeks.
// A figure the report holds as nil renders as no data.
func RenderMarkdown(r Report) string {
	var b strings.Builder
	b.WriteString("# Convergence report\n\n")
	s := r.Selection
	fmt.Fprintf(&b, "- parent branch: %s at %s\n", s.ParentBranch, s.ParentTip)
	fmt.Fprintf(&b, "- records branch: %s at %s\n", s.RecordsBranch, s.RecordsTip)
	fmt.Fprintf(&b, "- board branch: %s at %s\n", s.BoardBranch, s.BoardTip)
	fmt.Fprintf(&b, "- since: %s\n", s.Since.UTC().Format("2006-01-02"))
	fmt.Fprintf(&b, "- fresh days: %d\n", s.FreshDays)
	elsewhere := 0
	for _, landing := range r.Landings {
		if landing.Elsewhere {
			elsewhere++
		}
	}
	fmt.Fprintf(&b, "- runs: %d, partial runs: %d, landings: %d, landings elsewhere: %d, findings: %d\n",
		len(r.Runs), len(r.Partial), len(r.Landings)-elsewhere, elsewhere, len(r.Findings))

	heading, groups := figureGroups(r)
	b.WriteString("\n" + HeadingWakes + "\n\n")
	table(&b, []string{heading, "Runs", "Runs by recipe", "Runs counted", "Wakes per run", "Wakes by kind", "Automatic steps", "Paused"}, wakeRows(groups))

	b.WriteString("\n" + HeadingStops + "\n\n")
	table(&b, []string{heading, "Kind", "Class", "Stops", "Runs recurred in"}, stopRows(groups))

	b.WriteString("\n" + HeadingFreshFixes + "\n\n")
	table(&b, []string{heading, "Fix", "Feature", "Other", "Unmapped", "Hand", "Fix share", "Fix fresh / aged / no pre-image", "Unmapped share", "Unmapped fresh / aged / no pre-image"}, freshRows(groups))

	b.WriteString("\n" + HeadingRounds + "\n\n")
	table(&b, []string{heading, "Segment", "Mean rounds", "Runs", "Lacking", "Outcomes"}, roundRows(groups))

	b.WriteString("\n" + HeadingOrchSettles + "\n\n")
	table(&b, []string{"Class", "Settled", "Over chase", "Median"}, orchSettleRows(r.OrchSettles))
	return b.String()
}

// orchSettleRows spells each class's settled count, over-chase count and median settle time as a table row.
func orchSettleRows(settles []OrchSettle) [][]string {
	rows := make([][]string, len(settles))
	for i, settle := range settles {
		rows[i] = []string{settle.Class, fmt.Sprint(settle.Settled), fmt.Sprint(settle.OverChase), formatSeconds(settle.MedianSeconds)}
	}
	return rows
}

// table writes a markdown table, or no data under the heading when it has no rows.
func table(b *strings.Builder, header []string, rows [][]string) {
	if len(rows) == 0 {
		b.WriteString(noData + "\n")
		return
	}
	b.WriteString("| " + strings.Join(header, " | ") + " |\n")
	b.WriteString("|" + strings.Repeat(" --- |", len(header)) + "\n")
	for _, row := range rows {
		b.WriteString("| " + strings.Join(row, " | ") + " |\n")
	}
}

// formatFloat returns value to two decimal places, or no data when value is nil.
func formatFloat(value *float64) string {
	if value == nil {
		return noData
	}
	return fmt.Sprintf("%.2f", *value)
}

// formatInt returns value as a whole number, or no data when value is nil.
func formatInt(value *int) string {
	if value == nil {
		return noData
	}
	return fmt.Sprint(*value)
}

// formatCounts returns counts as sorted `key n` pairs.
// It returns no data when counts is nil, and none when it is empty.
func formatCounts(counts map[string]int) string {
	if counts == nil {
		return noData
	}
	if len(counts) == 0 {
		return "none"
	}
	keys := make([]string, 0, len(counts))
	for key := range counts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	pairs := make([]string, len(keys))
	for i, key := range keys {
		pairs[i] = fmt.Sprintf("%s %d", key, counts[key])
	}
	return strings.Join(pairs, ", ")
}

// formatWakes returns the wake kinds of every source as `source: kind n` pairs, sorted by source.
// It returns no data when wakes is nil.
func formatWakes(wakes map[string]map[string]int) string {
	if wakes == nil {
		return noData
	}
	sources := make([]string, 0, len(wakes))
	for source := range wakes {
		sources = append(sources, source)
	}
	sort.Strings(sources)
	var parts []string
	for _, source := range sources {
		parts = append(parts, source+": "+formatCounts(wakes[source]))
	}
	return strings.Join(parts, "; ")
}

// wakeRows spells each group's run, wake, automatic step and paused figures as a table row.
func wakeRows(groups []figureGroup) [][]string {
	rows := make([][]string, len(groups))
	for i, group := range groups {
		f := group.figures
		rows[i] = []string{group.label, fmt.Sprint(f.Runs), formatCounts(f.Recipes), fmt.Sprint(f.WakeRuns), formatFloat(f.WakesPerRun), formatWakes(f.Wakes), formatCounts(f.Automatic), formatInt(f.Paused)}
	}
	return rows
}

// stopRows spells each stop and failure class of each group as a table row.
// A kind a group holds as nil gets one no-data row.
func stopRows(groups []figureGroup) [][]string {
	var rows [][]string
	for _, group := range groups {
		for _, set := range []struct {
			kind    string
			classes []ClassCount
		}{{"stop", group.figures.StopClasses}, {"failure", group.figures.FailureClasses}} {
			if set.classes == nil {
				rows = append(rows, []string{group.label, set.kind, noData, noData, noData})
				continue
			}
			for _, class := range set.classes {
				rows = append(rows, []string{group.label, set.kind, class.Class, fmt.Sprint(class.Stops), fmt.Sprint(class.Runs)})
			}
		}
	}
	return rows
}

// freshCountsCell returns c as its fresh, aged and no pre-image counts, separated by slashes.
func freshCountsCell(c FreshCounts) string {
	return fmt.Sprintf("%d / %d / %d", c.Fresh, c.Aged, c.NoPreImage)
}

// freshRows spells each group as a table row: its landings by kind, its hand figure,
// and the fix and unmapped shares with their fresh, aged and no pre-image counts.
func freshRows(groups []figureGroup) [][]string {
	rows := make([][]string, len(groups))
	for i, group := range groups {
		f := group.figures
		rows[i] = []string{
			group.label,
			fmt.Sprint(f.Landings[LandingKindFix]), fmt.Sprint(f.Landings[LandingKindFeature]), fmt.Sprint(f.Landings[LandingKindOther]), fmt.Sprint(f.Landings[LandingKindUnmapped]),
			fmt.Sprint(f.Hand),
			formatFloat(f.FixShare), freshCountsCell(f.Fix),
			formatFloat(f.UnmappedShare), freshCountsCell(f.Unmapped),
		}
	}
	return rows
}

// roundRows spells each segment of each group as a table row, in order of segment name.
func roundRows(groups []figureGroup) [][]string {
	var rows [][]string
	for _, group := range groups {
		rounds := group.figures.Rounds
		segments := make([]string, 0, len(rounds))
		for segment := range rounds {
			segments = append(segments, segment)
		}
		sort.Strings(segments)
		for _, segment := range segments {
			held := rounds[segment]
			rows = append(rows, []string{group.label, segment, formatFloat(held.Mean), fmt.Sprint(held.Runs), fmt.Sprint(held.Lacking), formatCounts(held.Outcomes)})
		}
	}
	return rows
}
