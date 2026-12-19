// tenterbudget_test.go pins the prime dobby's alerts on tenter's budget events over a temp events file and state record.
// It pins which events reach the orch and Slack, the offsets each destination keeps, and the daily cap of the host kinds.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// tenterBudgetHarness drives a daemon's tenter budget alerts over a temp events file and recording destinations.
type tenterBudgetHarness struct {
	statePath, eventsPath string
	// buttonOn is what the slack button reads, and slackErr what each Slack send returns.
	buttonOn bool
	slackErr error
	// orch and slack hold the lines each destination got, slackTries every Slack send, and logged the dobby's log lines.
	orch, slack, logged []string
	slackTries          int
	// now is the time of the next read, ten seconds past the last.
	now time.Time
}

func newTenterBudgetHarness(t *testing.T) *tenterBudgetHarness {
	t.Helper()
	dir := t.TempDir()
	return &tenterBudgetHarness{
		statePath:  filepath.Join(dir, StateFileName),
		eventsPath: filepath.Join(dir, "hub-events.jsonl"),
		buttonOn:   true,
		now:        time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC),
	}
}

// read runs one read of a fresh daemon over the harness's state record, as a restarted dobby would.
func (h *tenterBudgetHarness) read(t *testing.T) error {
	t.Helper()
	d := &daemon{
		geom: Geometry{HubRoot: "/hubs/lym-test", WorktreeName: "prime", StatePath: h.statePath},
		deps: Deps{
			TenterBudget: TenterBudgetDeps{EventsPath: func() (string, error) { return h.eventsPath, nil }},
			Notice: func(_ context.Context, line string) error {
				h.orch = append(h.orch, line)
				return nil
			},
			KnockOff: KnockOffDeps{
				Slack: func(_ context.Context, line string) error {
					h.slackTries++
					if h.slackErr != nil {
						return h.slackErr
					}
					h.slack = append(h.slack, line)
					return nil
				},
				Reach: func() (SlackReach, error) { return SlackReach{ButtonOn: h.buttonOn}, nil },
			},
			Log: func(_, line string, _ bool) { h.logged = append(h.logged, line) },
		},
	}
	h.now = h.now.Add(tenterBudgetInterval)
	return d.alertTenterBudgets(context.Background(), h.now)
}

// mustRead runs read and fails the test on its error.
func (h *tenterBudgetHarness) mustRead(t *testing.T) {
	t.Helper()
	if err := h.read(t); err != nil {
		t.Fatalf("alertTenterBudgets() = %v; want nil", err)
	}
}

// appendEvents appends lines, each ended by a newline, to the events file.
func (h *tenterBudgetHarness) appendEvents(t *testing.T, lines ...string) {
	t.Helper()
	file, err := os.OpenFile(h.eventsPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("open the events file: %v", err)
	}
	defer file.Close()
	for _, line := range lines {
		if _, err := file.WriteString(line + "\n"); err != nil {
			t.Fatalf("append to the events file: %v", err)
		}
	}
}

// attribution is the part of an alert that names the start's id, the harness's events file and the reading hub.
func (h *tenterBudgetHarness) attribution(start string) string {
	return "; tenter start " + start + ", read from " + h.eventsPath + " by the dobby of hub lym-test; " +
		"every hub whose tenter policy names that file writes to it, so the start may be another hub's"
}

// budgetEventLine renders a tenter budget event at at, naming host when it is not empty.
func budgetEventLine(at, budget, host string, limit, amount int64) string {
	hostField := ""
	if host != "" {
		hostField = fmt.Sprintf(`,"host":%q`, host)
	}
	return fmt.Sprintf(`{"time":%q,"start":"S1","event":"budget","conn":3,"budget":%q,"limit":%d,"amount":%d,"enforced":true%s}`,
		at, budget, limit, amount, hostField)
}

func TestAlertTenterBudgets(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const sessionAlertHead = "[tenter] a tented program passed its session_bytes budget of 1048576 with 1048600; enforced; at 2026-12-11T12:00:01Z"
	sessionEvent := budgetEventLine("2026-12-11T12:00:01Z", "session_bytes", "", 1048576, 1048600)

	t.Run("TheFirstReadStartsAtTheEndAndEachLaterEventReachesBoth", func(t *testing.T) {
		t.Parallel()
		h := newTenterBudgetHarness(t)
		h.appendEvents(t, budgetEventLine("2026-12-11T11:00:00Z", "daily_bytes", "", 16, 17))
		h.mustRead(t)
		h.appendEvents(t, `{"time":"2026-12-11T12:00:00Z","start":"S1","event":"connect","host":"example.com"}`, sessionEvent)
		// A last line without its newline waits for the next read.
		file, err := os.OpenFile(h.eventsPath, os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatalf("open the events file: %v", err)
		}
		if _, err := file.WriteString(budgetEventLine("2026-12-11T12:00:02Z", "daily_bytes", "", 16, 18)); err != nil {
			t.Fatalf("append a partial line: %v", err)
		}
		file.Close()
		h.mustRead(t)
		want := []string{sessionAlertHead + h.attribution("S1")}
		if !slices.Equal(h.orch, want) || !slices.Equal(h.slack, want) {
			t.Errorf("orch = %q, slack = %q; want %q at each", h.orch, h.slack, want)
		}
	})

	t.Run("TheOffsetsSurviveARestart", func(t *testing.T) {
		t.Parallel()
		h := newTenterBudgetHarness(t)
		h.mustRead(t)
		h.appendEvents(t, sessionEvent)
		h.mustRead(t)
		// Each read builds a fresh daemon, so this one reads only the state record the last one left.
		h.mustRead(t)
		if len(h.orch) != 1 || len(h.slack) != 1 {
			t.Errorf("orch = %q, slack = %q; want one line at each", h.orch, h.slack)
		}
	})

	t.Run("AFailedSlackSendIsRetriedWithoutASecondOrchLine", func(t *testing.T) {
		t.Parallel()
		h := newTenterBudgetHarness(t)
		h.mustRead(t)
		h.appendEvents(t, sessionEvent)
		h.slackErr = errors.New("creel down")
		if err := h.read(t); err == nil {
			t.Fatalf("alertTenterBudgets() = nil; want the failed Slack send")
		}
		h.slackErr = nil
		h.mustRead(t)
		if len(h.orch) != 1 || !slices.Equal(h.slack, []string{sessionAlertHead + h.attribution("S1")}) || h.slackTries != 2 {
			t.Errorf("orch = %q, slack = %q after %d tries; want one line at each after 2 Slack tries", h.orch, h.slack, h.slackTries)
		}
	})

	t.Run("AButtonOffSendsSlackNoBacklog", func(t *testing.T) {
		t.Parallel()
		h := newTenterBudgetHarness(t)
		h.mustRead(t)
		h.buttonOn = false
		h.appendEvents(t, sessionEvent)
		h.mustRead(t)
		h.buttonOn = true
		h.mustRead(t)
		if len(h.orch) != 1 || len(h.slack) != 0 {
			t.Errorf("orch = %q, slack = %q; want one orch line and none at Slack", h.orch, h.slack)
		}
	})

	t.Run("TheHostKindsSendOneLineEachADayAndTheNextNamesTheCount", func(t *testing.T) {
		t.Parallel()
		h := newTenterBudgetHarness(t)
		h.mustRead(t)
		var events []string
		for i := range 5 {
			events = append(events, budgetEventLine("2026-12-11T12:00:00Z", "host_bytes", fmt.Sprintf("h%d.example", i), 262144, 262200))
			events = append(events, budgetEventLine("2026-12-11T12:00:00Z", "new_hosts", fmt.Sprintf("n%d.example", i), 100, 101))
		}
		// A second start's session_bytes event that day sends its own line, naming its own start.
		events = append(events, sessionEvent, strings.Replace(sessionEvent, `"S1"`, `"S2"`, 1))
		h.appendEvents(t, events...)
		h.mustRead(t)
		h.appendEvents(t, budgetEventLine("2026-12-12T08:00:00Z", "host_bytes", "next.example", 262144, 262300))
		h.mustRead(t)
		want := []string{
			"[tenter] a tented program passed its host_bytes budget of 262144 with 262200, host h0.example; enforced; at 2026-12-11T12:00:00Z" + h.attribution("S1"),
			"[tenter] a tented program passed its new_hosts budget of 100 with 101, host n0.example; enforced; at 2026-12-11T12:00:00Z" + h.attribution("S1"),
			sessionAlertHead + h.attribution("S1"),
			sessionAlertHead + h.attribution("S2"),
			"[tenter] a tented program passed its host_bytes budget of 262144 with 262300, host next.example; enforced; at 2026-12-12T08:00:00Z" +
				h.attribution("S1") + "; 4 more host_bytes events on 2026-12-11 are in the dobby's log",
		}
		if !slices.Equal(h.orch, want) || !slices.Equal(h.slack, want) {
			t.Errorf("orch = %q\nslack = %q\nwant %q at each", h.orch, h.slack, want)
		}
		// Each destination counts the four later events of each host kind.
		if len(h.logged) != 16 {
			t.Errorf("logged %d lines %q; want 16 counted events", len(h.logged), h.logged)
		}
	})

	t.Run("AHostPastTheLongestDNSNameIsCut", func(t *testing.T) {
		t.Parallel()
		h := newTenterBudgetHarness(t)
		h.mustRead(t)
		h.appendEvents(t, budgetEventLine("2026-12-11T12:00:00Z", "host_bytes", strings.Repeat("a", 300), 262144, 262200))
		h.mustRead(t)
		want := "[tenter] a tented program passed its host_bytes budget of 262144 with 262200, host " + strings.Repeat("a", 253) + "; enforced; at 2026-12-11T12:00:00Z" + h.attribution("S1")
		if !slices.Equal(h.orch, []string{want}) {
			t.Errorf("orch = %q; want %q", h.orch, want)
		}
	})
}
