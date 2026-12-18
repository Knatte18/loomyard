// intake.go holds the module's intake timer, which runs `lym board intake start` once an interval,
// and its memory of the issues an intake agent reported failed and those already named as waiting for vetting.

package autonomyengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// intakeMemory is the module's memory of its intake timer, kept in its cache.
type intakeMemory struct {
	// ListedAt is when the timer last ran the intake verb, so a restart inside the interval runs nothing.
	ListedAt time.Time `json:"listed_at,omitzero"`
	// Failed holds the issues an intake agent reported failed, which the verb leaves out while they stand open.
	Failed []int `json:"failed,omitempty"`
	// Waiting holds the issues already named to the orch as waiting for vetting.
	// The verb leaves them out while they read untrusted.
	Waiting []int `json:"waiting,omitempty"`
	// Flood marks a flood of waiting issues already named to the orch, so it is named once until a listing finds none.
	Flood bool `json:"flood,omitempty"`
}

// intakeStart is the output of `lym board intake start`.
type intakeStart struct {
	OK     bool   `json:"ok"`
	Error  string `json:"error"`
	Strand string `json:"strand"`
	// Issues are the trusted issues the agent takes, and Waiting the untrusted ones not yet named.
	Issues  []int `json:"issues"`
	Waiting []int `json:"waiting"`
	// WaitingSummary names the waiting issues by count and first numbers.
	WaitingSummary string `json:"waiting_summary"`
	// Flood marks a listing with too many untrusted open issues to start an agent.
	// Waiting then holds only the first of all of them, those already named included.
	Flood bool `json:"flood"`
	// LeftOut holds each left-out issue a fresh listing still shows open, marked untrusted where it reads so.
	LeftOut []leftOutIssue `json:"left_out"`
}

// leftOutIssue is one issue the intake verb left out that a fresh listing still shows open.
type leftOutIssue struct {
	Number    int  `json:"number"`
	Untrusted bool `json:"untrusted"`
}

// runIntake runs the intake timer at now, and reports whether a listing that started no agent owes triage its line.
// It runs once interval has passed since the last listing, where the intake row gives the module the step at reading.
// A zero interval runs nothing.
// The listing's time is kept whatever the verb gives, so a failure is tried again at the next interval.
// The verb leaves out each failed issue, and each issue already named as waiting while it reads untrusted.
// The memory drops a failed issue once the verb's left-out list lacks it,
// and a named issue once that list no longer shows it untrusted.
// With no agent started, the orch is mailed the waiting issues the verb printed, each named once.
// A start that failed after the listing mails the waiting issues the same.
// They are then named while the start keeps failing.
// A listing that prints a flood of waiting issues mails the orch one line naming their count and first numbers,
// and no later one does until a listing finds no flood.
func (m *Module) runIntake(ctx context.Context, now time.Time, interval time.Duration, reading stopclass.Reading) (bool, error) {
	if interval <= 0 || stopclass.Decide(stopclass.ActionIntake, reading) != stopclass.VerdictModule {
		return false, nil
	}
	memory, err := readCacheField(m.deps.Paths, func(c cache) intakeMemory { return c.Intake })
	if err != nil {
		return false, err
	}
	if !memory.ListedAt.IsZero() && now.Sub(memory.ListedAt) < interval {
		return false, nil
	}
	if err := m.updateCache(func(c *cache) { c.Intake.ListedAt = now }); err != nil {
		return false, err
	}
	payload, err := json.Marshal(struct {
		LeaveOut     []int `json:"leave_out,omitempty"`
		NamedWaiting []int `json:"named_waiting,omitempty"`
	}{LeaveOut: memory.Failed, NamedWaiting: memory.Waiting})
	if err != nil {
		return false, fmt.Errorf("write the intake start's payload: %w", err)
	}
	var listing intakeStart
	if err := m.deps.Verb(ctx, &listing, "board", "intake", "start", string(payload)); err != nil {
		return false, fmt.Errorf("start the intake agent: %w", err)
	}
	if !listing.OK {
		failure := fmt.Errorf("start the intake agent: %s", listing.Error)
		// Only a refusal after a listing prints a left-out list, and that listing found no flood.
		if listing.LeftOut != nil {
			if err := m.updateCache(func(c *cache) { c.Intake.Flood = false }); err != nil {
				return false, errors.Join(failure, err)
			}
		}
		if len(listing.Waiting) == 0 {
			return false, failure
		}
		return false, errors.Join(failure, m.mailWaiting(listing, reading))
	}
	err = m.updateCache(func(c *cache) {
		c.Intake.Failed = slices.DeleteFunc(c.Intake.Failed, func(number int) bool { return !listing.leftOut(number, false) })
		c.Intake.Waiting = slices.DeleteFunc(c.Intake.Waiting, func(number int) bool { return !listing.leftOut(number, true) })
		c.Intake.Flood = c.Intake.Flood && listing.Flood
	})
	if err != nil {
		return false, err
	}
	switch {
	case listing.Strand != "":
		m.record("", fmt.Sprintf("started the intake agent %s over %s", listing.Strand, issueList(listing.Issues)),
			"the intake row gives the module the timed intake")
		return false, nil
	case listing.Flood && memory.Flood:
		return true, nil
	case listing.Flood:
		return true, m.mailIntakeLine(floodLine(listing.WaitingSummary), reading, func(c *cache) { c.Intake.Flood = true })
	case len(listing.Waiting) == 0:
		return true, nil
	}
	return true, m.mailWaiting(listing, reading)
}

// mailWaiting mails the orch the waiting issues of listing, the operator's channel named at reading.
// Once mailed, the memory takes them as named.
func (m *Module) mailWaiting(listing intakeStart, reading stopclass.Reading) error {
	return m.mailIntakeLine(waitingLine(listing.WaitingSummary), reading, func(c *cache) {
		c.Intake.Waiting = appendNew(c.Intake.Waiting, listing.Waiting...)
	})
}

// mailIntakeLine mails the orch one line of the intake timer, the operator's channel named at reading.
// Once mailed, remember writes what the line named into the memory.
func (m *Module) mailIntakeLine(line string, reading stopclass.Reading, remember func(c *cache)) error {
	orch, recorded := m.deps.Orch()
	if !recorded {
		return fmt.Errorf("mail the orch the issues waiting for vetting: %w", errNoOrch)
	}
	it := item{kind: intakeKind, line: line, reach: stopclass.OperatorReach(reading)}
	if err := m.mail(it, orch, stopclass.VerdictOrch); err != nil {
		return err
	}
	return m.updateCache(remember)
}

// leftOut reports whether the verb's left-out list holds the issue number, read untrusted where untrusted is set.
func (s intakeStart) leftOut(number int, untrusted bool) bool {
	return slices.ContainsFunc(s.LeftOut, func(issue leftOutIssue) bool {
		return issue.Number == number && (!untrusted || issue.Untrusted)
	})
}

// handIntakeConclusion mails the orch an intake agent's conclusion, the operator's channel named at reading.
// Once mailed, the memory takes the issues it reports failed and those it names as waiting for vetting.
// A memory that is not written leaves the line mailed; the next listing then takes those issues in again.
func (m *Module) handIntakeConclusion(line Line, reading stopclass.Reading) Outcome {
	outcome := m.mailOutcome(item{kind: intakeKind, line: line.Text, reach: stopclass.OperatorReach(reading)}, stopclass.VerdictOrch)
	if outcome.Kind != OutcomeMailed {
		return outcome
	}
	err := m.updateCache(func(c *cache) {
		c.Intake.Failed = appendNew(c.Intake.Failed, line.FailedIssues...)
		c.Intake.Waiting = appendNew(c.Intake.Waiting, line.WaitingIssues...)
	})
	if err != nil {
		logger.Warn("autonomyengine: the intake conclusion's issues were not remembered", "error", err)
	}
	return outcome
}

// waitingLine names the issues summary describes as waiting for the operator's vetting.
func waitingLine(summary string) string {
	return "the intake timer started no agent; waiting for the operator's vetting, left open on GitHub and off the board: " + summary
}

// floodLine names the flood of issues summary describes, which keeps the intake timer from starting any agent.
func floodLine(summary string) string {
	return "the intake timer starts no agent, trusted issues included, while a flood of issues waits for the operator's vetting, " +
		"left open on GitHub and off the board: " + summary +
		"; it names the flood this once, and takes issues in again once the operator has vetted or closed enough of them"
}

// issueList renders numbers as GitHub issue references, such as "#7, #9".
func issueList(numbers []int) string {
	refs := make([]string, len(numbers))
	for i, number := range numbers {
		refs[i] = "#" + strconv.Itoa(number)
	}
	return strings.Join(refs, ", ")
}

// appendNew appends each of values to list that list does not hold.
func appendNew(list []int, values ...int) []int {
	for _, value := range values {
		if !slices.Contains(list, value) {
			list = append(list, value)
		}
	}
	return list
}
