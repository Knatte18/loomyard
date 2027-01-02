// costmarkdown.go renders a CostReport as markdown: the selection, a table of cost cells and the spend split tables.

package reportengine

import (
	"fmt"
	"strings"
	"time"
)

// The level-two headings of the tables in a rendered cost report.
const (
	HeadingCostCells       = "## Cost per recipe, profile and stored record"
	HeadingCostByRole      = "## Spend by role"
	HeadingCostByModel     = "## Spend by model"
	HeadingCostByRoleModel = "## Spend by role and model"
)

// RenderCostMarkdown renders report as one document: the selection it was computed over, then one table row per cell.
// Each of the report's warnings stands on a line of its own between the two.
// Tables of the spend by role, by model and by both follow, one row per group.
// A figure the report holds as nil renders as no data.
func RenderCostMarkdown(report CostReport) string {
	var b strings.Builder
	b.WriteString("# Cost report\n\n")
	s := report.Selection
	fmt.Fprintf(&b, "- records branch: %s at %s\n", s.RecordsBranch, s.RecordsTip)
	fmt.Fprintf(&b, "- since: %s\n", s.Since.UTC().Format("2006-01-02"))
	fmt.Fprintf(&b, "- minimum runs per cell: %d\n", s.MinRuns)
	fmt.Fprintf(&b, "- snapshot: %s\n", s.SnapshotAt.UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "- cells: %d, findings: %d\n", len(report.Cells), len(report.Findings))
	for _, warning := range report.Warnings {
		fmt.Fprintf(&b, "\n**Warning:** %s\n", warning)
	}

	b.WriteString("\n" + HeadingCostCells + "\n\n")
	header := []string{"Recipe", "Profile", "Stored record"}
	if s.By != "" {
		header = append(header, versionHeading(s.By))
	}
	header = append(header, "Runs", "Mean USD", "Mean hours", "USD fixed", "USD per 100 lines", "USD correlation", "Hours fixed", "Hours per 100 lines", "Hours correlation", "Note")
	table(&b, header, costRows(report.Cells))

	b.WriteString("\n" + HeadingCostByRole + "\n\n")
	table(&b, []string{"Role", "Runs", "USD", "Share", "Mean USD per run", "Unpriced sessions"}, shareRows(report.ByRole, true, false))
	b.WriteString("\n" + HeadingCostByModel + "\n\n")
	table(&b, []string{"Model", "Runs", "USD", "Share", "Mean USD per run", "Unpriced sessions"}, shareRows(report.ByModel, false, true))
	b.WriteString("\n" + HeadingCostByRoleModel + "\n\n")
	table(&b, []string{"Role", "Model", "Runs", "USD", "Share", "Mean USD per run", "Unpriced sessions"}, shareRows(report.ByRoleModel, true, true))
	return b.String()
}

// shareRows spells each share as a table row, led by its role, its model or both as withRole and withModel say.
// An empty role or model renders as no data, and the share as a percentage.
func shareRows(shares []CostShare, withRole, withModel bool) [][]string {
	rows := make([][]string, len(shares))
	for i, share := range shares {
		var row []string
		if withRole {
			row = append(row, nameOrNoData(share.Role))
		}
		if withModel {
			row = append(row, nameOrNoData(share.Model))
		}
		percent := noData
		if share.Share != nil {
			percent = fmt.Sprintf("%.1f%%", *share.Share*100)
		}
		rows[i] = append(row, fmt.Sprint(share.Runs), formatFigure(&share.CostUSD), percent, formatFigure(&share.MeanUSD), fmt.Sprint(share.UnpricedSessions))
	}
	return rows
}

// nameOrNoData returns name, or no data when it is empty.
func nameOrNoData(name string) string {
	if name == "" {
		return noData
	}
	return name
}

// costRows spells each cell as one table row, and an empty note as no data.
// Only a cell that has a version gets a column for it.
func costRows(cells []CostCell) [][]string {
	rows := make([][]string, len(cells))
	for i, cell := range cells {
		row := []string{cell.Recipe, cell.Profile, fmt.Sprint(cell.StoredRecord)}
		if cell.Version != "" {
			row = append(row, cell.Version)
		}
		row = append(row, fmt.Sprint(cell.Runs), formatFigure(cell.MeanUSD), formatFigure(cell.MeanHours))
		row = append(row, fitColumns(cell.USDFit)...)
		row = append(row, fitColumns(cell.HoursFit)...)
		note := cell.Note
		if note == "" {
			note = noData
		}
		rows[i] = append(row, note)
	}
	return rows
}

// fitColumns spells a fit as its fixed cost, cost per 100 lines and correlation, each no data when the fit is nil.
func fitColumns(fit *CostFit) []string {
	if fit == nil {
		return []string{noData, noData, noData}
	}
	return []string{formatFigure(&fit.Fixed), formatFigure(&fit.Per100Lines), formatFigure(&fit.Correlation)}
}

// formatFigure spells a figure to two decimals, no data when nil.
func formatFigure(figure *float64) string {
	if figure == nil {
		return noData
	}
	return fmt.Sprintf("%.2f", *figure)
}
