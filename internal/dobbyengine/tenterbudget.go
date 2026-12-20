// tenterbudget.go implements the prime dobby's alerts on tenter's budget events.
// It reads the events file the hub's tenter policy names and sends each budget event to the orch and to Slack.
// It passes over each event whose start's label names another hub.

package dobbyengine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/Knatte18/loomyard/internal/tenting"
)

// tenterBudgetInterval is the shortest time the dobby lets pass between two reads of tenter's events file.
const tenterBudgetInterval = 10 * time.Second

// maxHostLength is the length in bytes of the longest DNS name, to which an alert cuts the host a tented program chose.
const maxHostLength = 253

// budgetEvent is the name of tenter's event for a budget an amount passed.
const budgetEvent = "budget"

// The budgets whose events name a host; a destination gets at most one line of each a UTC day.
const (
	budgetHostBytes = "host_bytes"
	budgetNewHosts  = "new_hosts"
)

// TenterBudgetDeps are the seams of the alerts on tenter's budget events.
// Each alert goes to the orch through Deps.Notice.
// It also goes to Slack through Deps.KnockOff.Slack while Deps.KnockOff.Reach reads the orch's slack button on.
type TenterBudgetDeps struct {
	// EventsPath reads the path of the events file tenter's proxy appends to.
	// It answers "" while sessions start outside tenter or the policy names no events file, which alerts on nothing.
	EventsPath func() (string, error)
}

// TenterBudgetState is the memory of the alerts on tenter's budget events, which a restarted dobby reads.
type TenterBudgetState struct {
	// Path is the events file the offsets belong to, empty before the first read.
	Path string `json:"path,omitempty"`
	// Orch and Slack are each destination's read of the file.
	Orch  TenterBudgetCursor `json:"orch,omitzero"`
	Slack TenterBudgetCursor `json:"slack,omitzero"`
}

// TenterBudgetCursor is one destination's read of tenter's events file.
type TenterBudgetCursor struct {
	// Offset is the byte offset past the last event the destination got or passed over.
	Offset int64 `json:"offset,omitempty"`
	// HostKinds holds, by host-naming budget, the day of the destination's last line of it and the events counted since.
	HostKinds map[string]TenterBudgetDay `json:"host_kinds,omitempty"`
}

// TenterBudgetDay is the UTC day of a destination's last line of a host-naming budget.
// Counted holds the events of that budget counted after the line on that day.
type TenterBudgetDay struct {
	Day     string `json:"day"`
	Counted int    `json:"counted,omitempty"`
}

// tenterEvent is the part of one tenter event the alerts read.
type tenterEvent struct {
	Event    string `json:"event"`
	Time     string `json:"time"`
	Budget   string `json:"budget"`
	Limit    int64  `json:"limit"`
	Amount   int64  `json:"amount"`
	Enforced bool   `json:"enforced"`
	Host     string `json:"host"`
	// Start is the random id tenter gives every event of one start.
	Start string `json:"start"`
	// Label is the label the start's caller gave it, empty for a start that set none.
	Label string `json:"label"`
}

// budgetDestination is one place the alerts go, named as the dobby's log names it.
// A nil send passes over every event without sending it.
type budgetDestination struct {
	name   string
	send   func(ctx context.Context, line string) error
	cursor *TenterBudgetCursor
}

// alertTenterBudgets reads tenter's events file at most once every tenterBudgetInterval.
// It sends one line for each budget event to the orch and, while the orch's slack button is on, to Slack.
// An event whose start's label names another hub is passed over, so each hub's prime alerts on its own starts alone.
// An event of a start that set no label is sent, since its hub cannot be told.
// The first read, and a read after the events path changes, start at the file's end and send nothing.
// A file shorter than an offset is read from its start, and a last line without its newline waits for the next read.
// Each destination keeps its own offset in State.TenterBudget, advanced only past what it got,
// so a failed send is retried at the next read for that destination alone.
// A destination gets at most one line of each host-naming budget a UTC day, by the event's time;
// it counts the later events of that budget in the dobby's log, and the next day's first line names that count.
// It runs only on the dobby wired with Deps.TenterBudget.EventsPath.
func (d *daemon) alertTenterBudgets(ctx context.Context, now time.Time) error {
	watch := d.deps.TenterBudget
	if watch.EventsPath == nil || (!d.lastTenterBudgetRead.IsZero() && now.Sub(d.lastTenterBudgetRead) < tenterBudgetInterval) {
		return nil
	}
	d.lastTenterBudgetRead = now
	path, err := watch.EventsPath()
	if err != nil || path == "" {
		return err
	}
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return err
	}
	memory := current.TenterBudget
	size, err := eventsFileSize(path)
	if err != nil {
		return err
	}
	if memory.Path != path {
		return UpdateState(d.geom.StatePath, func(s *State) error {
			s.TenterBudget = TenterBudgetState{Path: path, Orch: TenterBudgetCursor{Offset: size}, Slack: TenterBudgetCursor{Offset: size}}
			return nil
		})
	}
	destinations, reachErr := d.budgetDestinations(&memory)
	start := size
	for _, dest := range destinations {
		if dest.cursor.Offset > size {
			dest.cursor.Offset = 0
		}
		start = min(start, dest.cursor.Offset)
	}
	data, err := readEventsSpan(path, start, size)
	if err != nil {
		return err
	}
	sendErrs := []error{reachErr}
	source := budgetSource{hub: d.geom.HubName, eventsPath: path}
	for _, dest := range destinations {
		sendErrs = append(sendErrs, d.alertDestination(ctx, now, dest, source, data, start))
	}
	recordErr := UpdateState(d.geom.StatePath, func(s *State) error {
		s.TenterBudget = memory
		return nil
	})
	return errors.Join(append(sendErrs, recordErr)...)
}

// budgetDestinations answers the destinations of this read over the cursors in memory.
// The orch is one while Deps.Notice is set, and Slack one while Deps.KnockOff.Slack is.
// Slack passes over every event while the orch's slack button is off, so turning it on sends no backlog.
// A failed read of the button leaves Slack out of this read and is answered.
func (d *daemon) budgetDestinations(memory *TenterBudgetState) ([]budgetDestination, error) {
	var destinations []budgetDestination
	if d.deps.Notice != nil {
		destinations = append(destinations, budgetDestination{name: "orch", send: d.deps.Notice, cursor: &memory.Orch})
	}
	knockOff := d.deps.KnockOff
	if knockOff.Slack == nil {
		return destinations, nil
	}
	slack := budgetDestination{name: "Slack", cursor: &memory.Slack}
	if knockOff.Reach != nil {
		reach, err := knockOff.Reach()
		if err != nil {
			return destinations, fmt.Errorf("read the orch's slack button for the tenter budget alerts: %w", err)
		}
		if reach.ButtonOn {
			slack.send = knockOff.Slack
		}
	}
	return append(destinations, slack), nil
}

// budgetSource is where an alert's events come from: the events file and the hub whose dobby read it.
type budgetSource struct {
	hub, eventsPath string
}

// foreign reports whether event is of a start whose label names a hub other than the reading one.
func (s budgetSource) foreign(event tenterEvent) bool {
	hub, _, labelled := tenting.ParseStartLabel(event.Label)
	return labelled && hub != tenting.LabelText(s.hub)
}

// alertDestination sends dest each budget event past its cursor in data, the events file's bytes from offset start on.
// source names the file and the reading hub in each line.
// It stops at the first failed send, leaving the cursor at the event that failed.
func (d *daemon) alertDestination(ctx context.Context, now time.Time, dest budgetDestination, source budgetSource, data []byte, start int64) error {
	cursor := dest.cursor
	// A file that shrank between its size read and its byte read can leave the cursor past data.
	// The cursor stays, and a later read finds the file shorter than it and starts over.
	if cursor.Offset-start > int64(len(data)) {
		return nil
	}
	for {
		rest := data[cursor.Offset-start:]
		end := bytes.IndexByte(rest, '\n')
		if end < 0 {
			return nil
		}
		next := cursor.Offset + int64(end) + 1
		var event tenterEvent
		if json.Unmarshal(rest[:end], &event) != nil || event.Event != budgetEvent || dest.send == nil || source.foreign(event) {
			cursor.Offset = next
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, event.Time)
		if err != nil {
			at = now
		}
		line := tenterBudgetLine(event, at, source)
		if event.Budget == budgetHostBytes || event.Budget == budgetNewHosts {
			day := at.UTC().Format(time.DateOnly)
			last := cursor.HostKinds[event.Budget]
			if last.Day == day {
				last.Counted++
				cursor.HostKinds[event.Budget] = last
				d.logLine(now, fmt.Sprintf("tenter budget event counted, not sent to the %s: %s", dest.name, line))
				cursor.Offset = next
				continue
			}
			if last.Counted > 0 {
				line += fmt.Sprintf("; %d more %s events on %s are in the dobby's log", last.Counted, event.Budget, last.Day)
			}
			if err := dest.send(ctx, line); err != nil {
				return fmt.Errorf("send a tenter budget alert to the %s: %w", dest.name, err)
			}
			if cursor.HostKinds == nil {
				cursor.HostKinds = map[string]TenterBudgetDay{}
			}
			cursor.HostKinds[event.Budget] = TenterBudgetDay{Day: day}
			cursor.Offset = next
			continue
		}
		if err := dest.send(ctx, line); err != nil {
			return fmt.Errorf("send a tenter budget alert to the %s: %w", dest.name, err)
		}
		cursor.Offset = next
	}
}

// tenterBudgetLine renders the alert of event, which tenter wrote at at into the events file source names.
// It names the budget, its limit, the amount, the host when the event has one, and whether tenter enforced it.
// It also names the event's time, the start's id and the events file.
// A labelled start's line names the run or strand and the hub its label names.
// A start without a label names the hub whose dobby read it.
// Every hub whose tenter policy names that file writes to it, so that line says the start may be another hub's.
// The host is text the tented program chose, so it loses its control characters and is cut to maxHostLength bytes.
func tenterBudgetLine(event tenterEvent, at time.Time, source budgetSource) string {
	host := ""
	if event.Host != "" {
		host = ", host " + cutHost(event.Host)
	}
	enforced := "enforced"
	if !event.Enforced {
		enforced = "logged, not enforced"
	}
	attribution := fmt.Sprintf("tenter start %s, read from %s by the dobby of hub %s; "+
		"every hub whose tenter policy names that file writes to it, so the start may be another hub's",
		event.Start, source.eventsPath, source.hub)
	if hub, run, labelled := tenting.ParseStartLabel(event.Label); labelled {
		of := ""
		if run != "" {
			of = " of " + run
		}
		attribution = fmt.Sprintf("tenter start %s%s in hub %s, read from %s", event.Start, of, hub, source.eventsPath)
	}
	return fmt.Sprintf("[tenter] a tented program passed its %s budget of %d with %d%s; %s; at %s; %s",
		event.Budget, event.Limit, event.Amount, host, enforced, at.UTC().Format(time.RFC3339), attribution)
}

// cutHost drops host's control characters and cuts it to maxHostLength bytes, ending on a whole character.
func cutHost(host string) string {
	host = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, host)
	if len(host) <= maxHostLength {
		return host
	}
	return strings.ToValidUTF8(host[:maxHostLength], "")
}

// eventsFileSize answers the size of the events file at path, 0 when it does not exist yet.
func eventsFileSize(path string) (int64, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read tenter's events file %s: %w", path, err)
	}
	return info.Size(), nil
}

// readEventsSpan reads the bytes of the events file at path from offset start up to offset end.
func readEventsSpan(path string, start, end int64) ([]byte, error) {
	if start >= end {
		return nil, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read tenter's events file %s: %w", path, err)
	}
	defer file.Close()
	data := make([]byte, end-start)
	read, err := file.ReadAt(data, start)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("read tenter's events file %s: %w", path, err)
	}
	return data[:read], nil
}
