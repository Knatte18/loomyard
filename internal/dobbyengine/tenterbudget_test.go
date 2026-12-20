// tenterbudget_test.go pins the prime dobby's alerts on tenter's budget events over a temp events file and state record.
// It pins which events reach the orch and Slack, the offsets each destination keeps, and the daily cap of the host kinds.

package dobbyengine

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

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

	t.Run("TheFirstReadStartsAtTheEndAndEachLaterEventOfThisHubReachesBoth", func(t *testing.T) {
		t.Parallel()
		h := newTenterBudgetHarness(t)
		h.appendEvents(t, budgetEventLine("2026-12-11T11:00:00Z", "daily_bytes", "", 16, 17))
		h.mustRead(t)
		// A start labelled with this hub is named by its strand, and one labelled with another hub is passed over.
		ownStart := strings.Replace(sessionEvent, `"start":"S1"`, `"start":"S3","label":"lym-test/lt:fix-x:darn"`, 1)
		otherHubsStart := strings.Replace(sessionEvent, `"start":"S1"`, `"start":"S4","label":"other/ot:fix-y:darn"`, 1)
		h.appendEvents(t, `{"time":"2026-12-11T12:00:00Z","start":"S1","event":"connect","host":"example.com"}`, sessionEvent, ownStart, otherHubsStart)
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
		want := []string{
			sessionAlertHead + h.attribution("S1"),
			sessionAlertHead + "; tenter start S3 of lt:fix-x:darn in hub lym-test, read from " + h.eventsPath,
		}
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
