// record.go holds the intake record.
// The record names the strand the intake agent runs in and the issues it works, with their trust verdicts.

package intakeagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/state"
)

// Record is the intake agent's record, standing from the agent's start until its conclusion clears it.
type Record struct {
	// StrandGUID is the shuttle strand the agent runs in.
	StrandGUID string `json:"strand_guid"`
	// AgentName is the strand's full agent name, compared with a writing session's name.
	AgentName string `json:"agent_name"`
	// StartedAt is when the agent started;
	// its time limit runs from it.
	StartedAt time.Time `json:"started_at"`
	// ReportPath is the one file the agent writes.
	ReportPath string `json:"report_path"`
	// Starter is who started the agent: StarterDobby, the agent name of the verb's caller, or the operator.
	Starter string `json:"starter"`
	// Issues is the listing the agent works, in the start's order.
	Issues []ListedIssue `json:"issues"`
}

// ListedIssue is one issue of the intake agent's listing.
type ListedIssue struct {
	Number int `json:"number"`
	// Untrusted reports whether any read during the strand's life saw an author the hub does not trust.
	// Once set it stays set.
	Untrusted bool `json:"untrusted"`
}

// ErrNotNamed is wrapped by a verdict write the record refuses, because no record stands or it names another strand.
var ErrNotNamed = errors.New("intakeagent: the intake record does not name the strand")

// Listed reports whether the issue numbered number is in the listing.
func (r Record) Listed(number int) bool {
	return slices.ContainsFunc(r.Issues, func(issue ListedIssue) bool { return issue.Number == number })
}

// Untrusted maps each issue number of the listing to its verdict.
func (r Record) Untrusted() map[int]bool {
	verdicts := make(map[int]bool, len(r.Issues))
	for _, issue := range r.Issues {
		verdicts[issue.Number] = issue.Untrusted
	}
	return verdicts
}

// Waiting returns the numbers of the listing's untrusted issues in its order.
// Those issues wait for the operator's vetting.
func (r Record) Waiting() []int {
	var waiting []int
	for _, issue := range r.Issues {
		if issue.Untrusted {
			waiting = append(waiting, issue.Number)
		}
	}
	return waiting
}

// Numbers renders the listing's issue numbers in its order, as "#3, #7".
func (r Record) Numbers() string {
	rendered := make([]string, len(r.Issues))
	for i, issue := range r.Issues {
		rendered[i] = fmt.Sprintf("#%d", issue.Number)
	}
	return strings.Join(rendered, ", ")
}

// lockPath returns the lock file of the record at path.
func lockPath(path string) string { return path + ".lock" }

// ReadRecord reads the record at path, reporting false when none stands.
func ReadRecord(path string) (Record, bool, error) {
	return state.ReadJSON[Record](path, lockPath(path))
}

// RecordVerdicts writes the verdicts of one read made by the strand named strandName into the record at path.
// verdicts maps an issue number to whether the read saw it untrusted.
// A verdict for an issue outside the listing is ignored,
// and a set verdict is never cleared.
// It refuses with an error wrapping ErrNotNamed when no record stands or the record names another strand.
func RecordVerdicts(path, strandName string, verdicts map[int]bool) error {
	return state.UpdateJSON(path, lockPath(path), func(record Record, found bool) (Record, error) {
		if !found || record.AgentName != strandName {
			return record, fmt.Errorf("%w %s", ErrNotNamed, strandName)
		}
		for i := range record.Issues {
			if verdicts[record.Issues[i].Number] {
				record.Issues[i].Untrusted = true
			}
		}
		return record, nil
	})
}

// takeRecord removes the record at path that names the strand strandGUID and returns it as it stands by then.
// No other write of the record comes in between.
// It reports false when no record stands, and when the one that stands names another strand, which it leaves.
func takeRecord(path, strandGUID string) (Record, bool, error) {
	held, err := lock.AcquireWriteLock(lockPath(path))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Record{}, false, nil
		}
		return Record{}, false, fmt.Errorf("lock the intake record: %w", err)
	}
	defer held.Release()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Record{}, false, nil
	}
	if err != nil {
		return Record{}, false, fmt.Errorf("read the intake record: %w", err)
	}
	var record Record
	if err := json.Unmarshal(data, &record); err != nil {
		return Record{}, false, fmt.Errorf("decode the intake record %s: %w", path, err)
	}
	if record.StrandGUID != strandGUID {
		return Record{}, false, nil
	}
	if err := os.Remove(path); err != nil {
		return Record{}, false, fmt.Errorf("clear the intake record: %w", err)
	}
	return record, true, nil
}
