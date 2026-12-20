// notice_test.go covers the notice step: the rendered line, the awaiting relay rule, delivery and its retries.
// The tests that capture log output replace the process-global logger output, so they do not run in parallel.

package battenshed

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRenderNotice(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	since := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	long := shedengine.Status{State: shedengine.StateFailed, CurrentProducer: "Publish", Error: "boom\nsecond\x1b[0m line " + strings.Repeat("x", 300), History: make([]shedengine.HistoryEntry, 7)}
	awaiting := shedengine.Status{State: shedengine.StateAwaiting, CurrentProducer: "PR-Gate", Error: "the pull request awaits review: /wt/task/_lym/review.md, beside /other/wt/task/x", History: make([]shedengine.HistoryEntry, 3)}
	done := shedengine.Status{State: shedengine.StateDone}
	tests := []struct {
		name string
		line noticeLine
		want []string
		deny []string
	}{
		{
			name: "AFailedChildLabelsItsReasonAnError",
			line: noticeLine{slug: "task", condition: haltText(long), status: long, since: since, report: reportClause("/wt/task/_lym/stop.md", true), pairDir: "/wt/task"},
			want: []string{"task: failed at Publish;", "error: boom second", "since 2026-01-02T03:04:05Z", "history 7", "report _lym/stop.md"},
			deny: []string{"/wt/task"},
		},
		{
			name: "NoReportYet",
			line: noticeLine{slug: "task", condition: haltText(parked(shedengine.StateBlocked)), status: parked(shedengine.StateBlocked), since: since, report: reportClause("", false), pairDir: "/wt/task"},
			want: []string{"task: blocked at Publish;", "error: stuck", "since 2026-01-02T03:04:05Z", "history 2", "report none yet"},
		},
		{
			name: "AnAwaitingChildIsWaitingNotAnError",
			line: noticeLine{slug: "task", condition: haltText(awaiting), status: awaiting, since: since, pairDir: "/wt/task"},
			want: []string{"task: awaiting at PR-Gate;", "waiting: the pull request awaits review: _lym/review.md, beside /other/wt/task/x;"},
			deny: []string{"error:", " /wt/task"},
		},
		{
			name: "ADoneNoticeCarriesNoReportAndNoReason",
			line: noticeLine{slug: "task", condition: haltText(done), status: done, since: since, pairDir: "/wt"},
			want: []string{"task: done;", "since 2026-01-02T03:04:05Z", "history 0"},
			deny: []string{"report", "error:", "waiting:"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			line := renderNotice(tt.line)
			if !strings.HasPrefix(line, noticePrefix) || strings.Contains(line, "reed attach") {
				t.Errorf("notice = %q; want the prefix and no attach command", line)
			}
			if strings.ContainsAny(line, "\n\r\x1b") {
				t.Errorf("notice = %q; want one line without control characters", line)
			}
			for _, want := range tt.want {
				if !strings.Contains(line, want) {
					t.Errorf("notice = %q; want it to contain %q", line, want)
				}
			}
			for _, deny := range tt.deny {
				if strings.Contains(line, deny) {
					t.Errorf("notice = %q; want it without %q", line, deny)
				}
			}
		})
	}

	// The child error is cut to its limit.
	const head = "boom\nsecond\x1b[0m line "
	kept := strings.Repeat("x", noticeErrorMax-len([]rune(head)))
	if line := renderNotice(tests[0].line); !strings.Contains(line, kept+";") {
		t.Errorf("notice = %q; want the error cut to %d characters", line, noticeErrorMax)
	}
}

// TestNotice_AwaitingLeavesTheRelayToTheDriver covers the awaiting child whose driver handed the parent a notice:
// while this batten holds the watched marker its notice waits for the relay, and goes when the driver ends;
// or after three minutes with no report, or ten minutes after the report with no decision.
func TestNotice_AwaitingLeavesTheRelayToTheDriver(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name         string
		parentNotice string
		watched      bool
		// at runs at the second Call's second check, with the stop's since.
		at         func(h *noticeHarness, since time.Time)
		wantNotice bool
	}{
		{name: "NoParentNoticeGoesLikeAnyStop", watched: true, at: func(h *noticeHarness, since time.Time) { h.writeReport(since) }, wantNotice: true},
		{name: "WithoutTheMarkerItGoesAtOnce", parentNotice: "pull request ready", at: func(h *noticeHarness, since time.Time) { h.writeReport(since) }, wantNotice: true},
		{name: "ALiveDriverWithAReportHoldsIt", parentNotice: "pull request ready", watched: true, at: func(h *noticeHarness, since time.Time) {
			h.writeReport(since)
			h.clock.advance(noticeRelayWait - time.Minute)
		}},
		{name: "TheDriverEndingReleasesIt", parentNotice: "pull request ready", watched: true, at: func(h *noticeHarness, since time.Time) {
			h.writeReport(since)
			h.alive = false
		}, wantNotice: true},
		{name: "NoReportAfterThreeMinutesReleasesIt", parentNotice: "pull request ready", watched: true, at: func(h *noticeHarness, since time.Time) { h.clock.advance(noticeReportWait) }, wantNotice: true},
		{name: "TenMinutesAfterTheReportUndecidedReleasesIt", parentNotice: "pull request ready", watched: true, at: func(h *noticeHarness, since time.Time) {
			h.writeReport(since)
			h.clock.advance(noticeRelayWait)
		}, wantNotice: true},
		{name: "ADecisionRecordKeepsItHeld", parentNotice: "pull request ready", watched: true, at: func(h *noticeHarness, since time.Time) {
			h.writeReport(since)
			h.decided = true
			h.clock.advance(noticeRelayWait)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newNoticeHarness(t)
			h.watched = tt.watched
			p := h.producer()
			awaiting := parked(shedengine.StateAwaiting)
			awaiting.ParentNotice = tt.parentNotice
			h.leaveRunning(p, awaiting)
			since := h.touched

			h.secondCheck(func() { tt.at(h, since) })
			h.drive(p)
			if got := len(h.notified) == 1; got != tt.wantNotice {
				t.Errorf("notified = %v; want a notice = %v", h.notified, tt.wantNotice)
			}
		})
	}
}

// TestNotice_DeliveryIsRecordedOnlyWhenQueuedAndRetriedWithinItsCaps covers the delivery seams:
// a queued notice is recorded sent;
// a missing orch strand makes no Notify call and warns once;
// a failing or unqueued Notify is retried at most once per notice probe and three times;
// and a restarted batten sends what was not sent.
func TestNotice_DeliveryIsRecordedOnlyWhenQueuedAndRetriedWithinItsCaps(t *testing.T) {
	tiergate.Require(t, 0)
	const probe = 30 * time.Second
	// ready is a harness whose parked child's notice may go at once, checked every ten seconds and probed every thirty.
	ready := func(t *testing.T) *noticeHarness {
		t.Helper()
		h := newNoticeHarness(t)
		h.probe, h.poll = probe, 10*time.Second
		h.setStatus(parked(shedengine.StateBlocked))
		h.writeReport(h.clock.Now())
		return h
	}

	t.Run("AQueuedNoticeIsRecordedSent", func(t *testing.T) {
		h := ready(t)
		h.run(h.producer(), 7)
		if len(h.notified) != 1 {
			t.Errorf("notified = %v; want one notice over seven checks", h.notified)
		}
		if keys := readNoticeKeys(noticeEpisodeFile(h.scratch, "Run-Shed")); len(keys) != 1 || !strings.HasPrefix(keys[0], noticeStateChanged+"|blocked|") {
			t.Errorf("episode keys = %v; want the sent notice's key", keys)
		}
	})

	for _, tt := range []struct {
		name  string
		queue bool
		err   error
	}{
		{name: "AnUnqueuedNoticeIsRetriedOncePerProbeThreeTimes", queue: false},
		{name: "AFailingNotifyIsRetriedOncePerProbeThreeTimes", err: errors.New("queue unavailable")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger.SetOutput(&buf)
			t.Cleanup(func() { logger.SetOutput(logger.DefaultOutput()) })

			h := ready(t)
			h.notifyQueued, h.notifyErr = tt.queue, tt.err
			h.run(h.producer(), 15)
			if len(h.notifyTimes) != noticeMaxAttempts {
				t.Fatalf("Notify calls at %v; want %d, then the notice dropped", h.notifyTimes, noticeMaxAttempts)
			}
			for i := 1; i < len(h.notifyTimes); i++ {
				if gap := h.notifyTimes[i].Sub(h.notifyTimes[i-1]); gap < probe {
					t.Errorf("Notify calls %d and %d are %s apart; want at least the notice probe %s", i-1, i, gap, probe)
				}
			}
			if !strings.Contains(buf.String(), "notice dropped") {
				t.Errorf("log lacks the drop warning: %s", buf.String())
			}
			if keys := readNoticeKeys(noticeEpisodeFile(h.scratch, "Run-Shed")); len(keys) != 0 {
				t.Errorf("episode keys = %v; want none for a notice that was never queued", keys)
			}
		})
	}

	t.Run("NoStrandMakesNoNotifyCallAndWarnsOncePerEpisode", func(t *testing.T) {
		var buf bytes.Buffer
		logger.SetOutput(&buf)
		t.Cleanup(func() { logger.SetOutput(logger.DefaultOutput()) })

		h := ready(t)
		h.strand = false
		p := h.producer()
		h.run(p, 7)
		if len(h.notifyTimes) != 0 {
			t.Errorf("Notify calls at %v; want none with no orch strand recorded", h.notifyTimes)
		}
		if got := strings.Count(buf.String(), "no orch strand is recorded"); got != 1 {
			t.Errorf("no-strand warnings = %d; want 1\nlog: %s", got, buf.String())
		}

		h.strand = true
		h.run(p, 4)
		if len(h.notified) != 1 {
			t.Errorf("notified = %v; want the notice once a strand is recorded", h.notified)
		}
	})

	t.Run("ARestartedBattenSendsWhatWasNotSent", func(t *testing.T) {
		h := ready(t)
		h.strand = false
		h.run(h.producer(), 3)
		h.strand = true
		// The retry spacing outlives the producer:
		// the unsent notice goes at the first pass a notice probe after the last try.
		h.run(h.producer(), 3)
		if len(h.notified) != 1 {
			t.Errorf("notified = %v; want the unsent notice sent by a later pass", h.notified)
		}
	})
}
