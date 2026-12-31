// markdowntable.go writes the tables of the markdown report and the texts of their cells.

package stretchengine

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/durfmt"
	"github.com/Knatte18/loomyard/internal/reportengine"
)

// noData is the cell of a figure the records do not give.
const noData = "no data"

// unknown stands for a fact about fixes that the records do not settle.
const unknown = "unknown"

// shortCommit is how many digits of a commit a cell shows.
const shortCommit = 12

// delivery is the tally of one event class.
type delivery = reportengine.DigestDelivery

// writeTable writes heading and a table under it, or one line in the table's place when it has no row.
func writeTable(b *strings.Builder, heading string, header []string, rows [][]string) {
	fmt.Fprintf(b, "\n%s\n\n", heading)
	if len(rows) == 0 {
		b.WriteString("None.\n")
		return
	}
	b.WriteString("| " + strings.Join(header, " | ") + " |\n")
	b.WriteString("|" + strings.Repeat(" --- |", len(header)) + "\n")
	for _, row := range rows {
		cells := make([]string, len(row))
		for i, cell := range row {
			cells[i] = strings.ReplaceAll(oneLine(cell), "|", `\|`)
		}
		b.WriteString("| " + strings.Join(cells, " | ") + " |\n")
	}
}

// writeRecordTable writes as writeTable does, but a table with no row of a record that is not recorded says noData.
func writeRecordTable(b *strings.Builder, recorded bool, heading string, header []string, rows [][]string) {
	if !recorded && len(rows) == 0 {
		fmt.Fprintf(b, "\n%s\n\n%s\n", heading, noData)
		return
	}
	writeTable(b, heading, header, rows)
}

// rowsOf returns the row of each item.
func rowsOf[T any](items []T, row func(T) []string) [][]string {
	rows := make([][]string, len(items))
	for i, item := range items {
		rows[i] = row(item)
	}
	return rows
}

// cut returns the first mostRows items, and the line that says how many it left out, empty when none.
func cut[T any](items []T) ([]T, string) {
	if len(items) <= mostRows {
		return items, ""
	}
	return items[:mostRows], fmt.Sprintf("\n%d more are left out.\n", len(items)-mostRows)
}

// oneLine folds text onto one line.
func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

// clock returns at to the minute, in UTC.
func clock(at time.Time) string { return at.UTC().Format(minuteLayout) }

// duration returns seconds as a short text, such as `12m05s`.
func duration(seconds int64) string {
	return durfmt.FormatSeconds(time.Duration(seconds) * time.Second)
}

// number returns value with as many decimals as it needs.
func number(value float64) string { return strconv.FormatFloat(oneDecimal(value), 'f', -1, 64) }

// optional returns value, or noData for nil.
func optional(value *float64) string {
	if value == nil {
		return noData
	}
	return number(*value)
}

// known returns count, or noData for zero.
func known(count int) string {
	if count == 0 {
		return noData
	}
	return strconv.Itoa(count)
}

// yesNo returns value as a word.
func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}
