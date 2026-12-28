// sleepjournal.go parses the machine's suspends and hibernates out of `journalctl` output.
// It maps one journalctl run to the sleeps, a reason clause and whether the journal was read.

package sleepjournal

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const (
	// sleepEntered starts the message systemd-sleep logs right before the machine sleeps.
	sleepEntered = "Performing sleep operation "
	// sleepReturned starts the message systemd-sleep logs once the machine is awake again.
	sleepReturned = "System returned from sleep operation "
)

// Interval is one sleep, from the moment the machine went to sleep to the moment it returned.
type Interval struct {
	From, To time.Time
}

// Args returns the arguments, after the executable, that make journalctl print systemd-sleep's entries as JSON.
// The output is one object per line.
func Args() []string {
	return []string{"-t", "systemd-sleep", "-o", "json", "--output-fields=MESSAGE,_BOOT_ID", "--no-pager"}
}

// journalEntry is the part of one `journalctl -o json` line that sleep intervals are read from.
type journalEntry struct {
	// Realtime is the entry's wall time in microseconds since the Unix epoch, as a decimal string.
	Realtime string `json:"__REALTIME_TIMESTAMP"`
	Boot     string `json:"_BOOT_ID"`
	// Message is a JSON string, or a byte array for a message that is not valid UTF-8.
	Message json.RawMessage `json:"MESSAGE"`
}

// Parse reads systemd-sleep's journal entries, one JSON object per line in time order, into sleep intervals.
// A sleep runs from an entry that starts a sleep operation to the next entry that returns from the same operation.
// Both entries must be in the same boot.
// Beside a sleep, a start with no such return and a return with no start add nothing; other messages never do.
// Sleep operations of which none gives a sleep are an error, so an empty result means the journal holds none.
// A line that does not decode, or a timestamp that does not parse, is an error.
func Parse(data []byte) ([]Interval, error) {
	// sleepStart is the start of a sleep operation that awaits its return.
	type sleepStart struct {
		at              time.Time
		boot, operation string
	}
	var sleeps []Interval
	var pending *sleepStart
	operationSeen := false
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		if len(bytes.TrimSpace(scanner.Bytes())) == 0 {
			continue
		}
		var entry journalEntry
		if err := json.Unmarshal(scanner.Bytes(), &entry); err != nil {
			return nil, fmt.Errorf("journal line %q does not decode: %w", scanner.Text(), err)
		}
		var message string
		if json.Unmarshal(entry.Message, &message) != nil {
			continue
		}
		micros, err := strconv.ParseInt(entry.Realtime, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("journal timestamp %q does not parse: %w", entry.Realtime, err)
		}
		at := time.UnixMicro(micros)
		switch {
		case strings.HasPrefix(message, sleepEntered):
			operationSeen = true
			pending = &sleepStart{at, entry.Boot, sleepOperation(message, sleepEntered)}
		case strings.HasPrefix(message, sleepReturned):
			operationSeen = true
			if pending != nil && pending.boot == entry.Boot && pending.operation == sleepOperation(message, sleepReturned) {
				sleeps = append(sleeps, Interval{pending.at, at})
			}
			pending = nil
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if operationSeen && len(sleeps) == 0 {
		return nil, errors.New("the journal records systemd-sleep operations, but none with both its start and its return in one boot")
	}
	return sleeps, nil
}

// sleepOperation returns the quoted operation name, such as hibernate, that follows prefix in message.
func sleepOperation(message, prefix string) string {
	operation, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(message, prefix), "'"), "'")
	return operation
}

// Read maps one journalctl run to the sleeps, a reason clause and whether the journal was read.
// Its inputs are the output, standard error and exit error of a run started with Args.
// With a sleep found the clause is empty.
// Otherwise there are no sleeps, and the clause says why:
// journalctl absent; journalctl failing; a journal the user may not read; output that does not parse;
// systemd-sleep operations that give no sleep; or a journal with no systemd-sleep operation.
// A user without journal access gets exit status 0, empty output and a permission hint on standard error.
// Such a run reads as unread.
// The journal reads as read only when a sleep is found or the journal has no systemd-sleep operation.
// A caller can tell a machine that did not sleep from one whose sleep is unknown.
func Read(out, stderr []byte, runErr error) ([]Interval, string, bool) {
	if runErr != nil {
		if errors.Is(runErr, exec.ErrNotFound) {
			return nil, "journalctl is not on PATH", false
		}
		return nil, fmt.Sprintf("journalctl failed: %v", runErr), false
	}
	if len(bytes.TrimSpace(out)) == 0 && journalAccessDenied(stderr) {
		return nil, "the journal is not readable by this user", false
	}
	sleeps, err := Parse(out)
	if err != nil {
		return nil, err.Error(), false
	}
	if len(sleeps) == 0 {
		return nil, "the journal records no systemd-sleep operation", true
	}
	return sleeps, "", true
}

// journalAccessDenied reports whether journalctl's standard error says the user may not see the system journal.
func journalAccessDenied(stderr []byte) bool {
	text := string(stderr)
	return strings.Contains(text, "not seeing messages from other users and the system") ||
		strings.Contains(text, "No journal files were opened due to insufficient permissions")
}
