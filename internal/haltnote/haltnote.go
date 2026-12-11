// haltnote.go renders and tolerantly parses the Go-authored loom halt note.
// It is the friction note a `blocked` or `failed` loom halt leaves.

package haltnote

import (
	"bytes"
	"errors"
	"strconv"
	"strings"
)

// NoteID is the friction note stem a halt note is written under.
const NoteID = "loom-halt"

const (
	titlePrefix   = "loom halted "
	fence         = "```"
	historyHeader = "history:"
	noHistoryLine = "no history entries"
	// routedPrefix opens a history row's last field when the row's step routed the run on.
	// The field names the producer the row's step routed the run on to, by a routed Stuck or a reroute.
	routedPrefix = "routed to "
	// repeatsPrefix and lastAtInfix frame a folded history row's `repeats <N>, last at <time>` field.
	// The field counts the further identical steps folded into the row and names the newest one's time.
	repeatsPrefix = "repeats "
	lastAtInfix   = ", last at "
	// parentHeader opens a section that older binaries wrote; Parse skips every line under it.
	parentHeader    = "parent fabric status:"
	rowSeparator    = " / "
	noteFileName    = NoteID + ".md"
	numberedPrefix  = NoteID + "-"
	noteFileSuffix  = ".md"
	fenceThenFields = "\n" + fence + "\n\nproducer: "
)

// Note is one halt note. Every field is a string or an int.
type Note struct {
	Producer string
	State    string
	Reason   string
	// Anomaly is the anomaly kind the halt classifies as; empty omits the `anomaly:` line.
	Anomaly string
	// HistoryEntries is the value of the `history_entries:` line.
	HistoryEntries int
	TraceFile      string
	History        []Row
}

// Row is one history row of a halt note.
type Row struct {
	Producer string
	Outcome  string
	At       string
	// RoutedTo names the producer the row's step handed the run on to, empty when it handed it to none.
	// It tells a step that routed the run on, by a routed Stuck or a reroute, from a step that stopped the run.
	RoutedTo string
	// Repeats counts the further identical steps folded into the row, zero when none.
	Repeats int
	// LastAt is the time of the newest step folded into the row, empty when none.
	LastAt string
}

// Render returns the halt note file for n: a title, the reason in a fence, then the producer, state and history lines.
// A history row that folds repeated steps carries `repeats <N>, last at <time>`,
// so a note written at a repeat halt shows the repeat and its time.
// A history row whose step handed the run on ends with `routed to <producer>`.
func Render(n Note) []byte {
	var b strings.Builder
	b.WriteString(titlePrefix + n.State + " at " + n.Producer + "\n\n")
	b.WriteString(fence + "\n" + n.Reason + "\n" + fence + "\n\n")
	b.WriteString("producer: " + n.Producer + "\n")
	b.WriteString("state: " + n.State + "\n")
	if n.Anomaly != "" {
		b.WriteString("anomaly: " + n.Anomaly + "\n")
	}
	b.WriteString("history_entries: " + strconv.Itoa(n.HistoryEntries) + "\n")
	b.WriteString("trace_file: " + n.TraceFile + "\n")
	b.WriteString("\n" + historyHeader + "\n")
	if len(n.History) == 0 {
		b.WriteString(noHistoryLine + "\n")
	}
	for _, r := range n.History {
		b.WriteString("- " + r.Producer + rowSeparator + r.Outcome + rowSeparator + r.At)
		if r.Repeats > 0 {
			b.WriteString(rowSeparator + repeatsPrefix + strconv.Itoa(r.Repeats) + lastAtInfix + r.LastAt)
		}
		if r.RoutedTo != "" {
			b.WriteString(rowSeparator + routedPrefix + r.RoutedTo)
		}
		b.WriteString("\n")
	}
	return []byte(b.String())
}

// Parse reads a halt note back, skipping every line it does not know.
// It errors only when the `producer:` or `state:` line is missing.
func Parse(data []byte) (Note, error) {
	var n Note
	var sawProducer, sawState bool

	rest := data
	if i := bytes.Index(data, []byte(fenceThenFields)); i >= 0 {
		head := string(data[:i])
		if open := strings.Index(head, fence+"\n"); open >= 0 {
			n.Reason = head[open+len(fence)+1:]
		}
		rest = data[i+len("\n"+fence+"\n\n"):]
	}

	section := ""
	for _, line := range strings.Split(string(rest), "\n") {
		switch {
		case line == historyHeader:
			section = historyHeader
			continue
		case line == parentHeader:
			section = parentHeader
			continue
		}
		switch section {
		case historyHeader:
			if row, ok := parseRow(line); ok {
				n.History = append(n.History, row)
			}
		case parentHeader:
		default:
			key, value, ok := strings.Cut(line, ": ")
			if !ok {
				continue
			}
			switch key {
			case "producer":
				n.Producer, sawProducer = value, true
			case "state":
				n.State, sawState = value, true
			case "anomaly":
				n.Anomaly = value
			case "history_entries":
				n.HistoryEntries, _ = strconv.Atoi(value)
			case "trace_file":
				n.TraceFile = value
			}
		}
	}

	if !sawProducer || !sawState {
		return Note{}, errors.New("haltnote: note lacks its producer or state line")
	}
	return n, nil
}

func parseRow(line string) (Row, bool) {
	body, ok := strings.CutPrefix(line, "- ")
	if !ok {
		return Row{}, false
	}
	parts := strings.Split(body, rowSeparator)
	if len(parts) < 3 {
		return Row{}, false
	}
	row := Row{Producer: parts[0], Outcome: parts[1], At: parts[2]}
	for _, field := range parts[3:] {
		if routedTo, ok := strings.CutPrefix(field, routedPrefix); ok {
			row.RoutedTo = routedTo
			continue
		}
		if fold, ok := strings.CutPrefix(field, repeatsPrefix); ok {
			count, lastAt, _ := strings.Cut(fold, lastAtInfix)
			row.Repeats, _ = strconv.Atoi(count)
			row.LastAt = lastAt
		}
	}
	return row, true
}

// IsNoteName reports whether a friction directory file name is a halt note: `loom-halt.md` or `loom-halt-<N>.md`.
func IsNoteName(name string) bool {
	if name == noteFileName {
		return true
	}
	number, ok := strings.CutPrefix(name, numberedPrefix)
	if !ok {
		return false
	}
	number, ok = strings.CutSuffix(number, noteFileSuffix)
	if !ok || number == "" {
		return false
	}
	for _, r := range number {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
