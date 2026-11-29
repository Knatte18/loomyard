// deadline_test.go covers the warnings Wait gives once a run's deadline is near:
// the parent's notice and the line typed into the session.

package shuttleengine

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// typedPaneReed is a fakeReed whose pane shows every line typed into it, so each send is confirmed.
// It records the elapsed run time and the text of each deadline line typed.
type typedPaneReed struct {
	*fakeReed
	elapsed func() time.Duration
	pane    string
	typedAt []time.Duration
	typed   []string
}

func (r *typedPaneReed) SendText(guid, text string, submit bool) error {
	r.pane += "\n" + text
	if strings.HasPrefix(text, "[lym] This session is stopped ") {
		r.typedAt = append(r.typedAt, r.elapsed())
		r.typed = append(r.typed, text)
	}
	return r.fakeReed.SendText(guid, text, submit)
}

func (r *typedPaneReed) CapturePane(string) (string, error) { return r.pane, nil }

// TestWait_DeadlineNotice pins when the deadline warnings go out and what they name.
// The run starts at 12:00:00 UTC with its deadline five minutes out, and the run clock moves dialogTick per sleep.
// stubInputSleep swaps a package variable, so neither the test nor its rows run in parallel.
func TestWait_DeadlineNotice(t *testing.T) {
	tiergate.Require(t, 0)
	const strandName = "lym:slug:writer"
	const limitKey = "step.timeout_min"
	const timeout = 5 * time.Minute
	tests := []struct {
		name        string
		lead        time.Duration
		noNotifier  bool
		notifierErr bool
		noLimitKey  bool
		// busyPolls is how many idle-wait readings find the operator active in the pane before it reads idle.
		busyPolls int
		// pausedUntil has a pause cover the run from its start until that elapsed time; zero is no pause.
		pausedUntil time.Duration
		// The machine sleeps for sleepFor at the elapsed time sleepAt.
		sleepAt, sleepFor time.Duration
		// wantNoticeAt is the elapsed time of each deadline notice, and wantLeft the time left each names.
		wantNoticeAt []time.Duration
		wantLeft     []time.Duration
		wantRaise    bool
		// wantTypedAt is the elapsed time of each typed deadline line, and wantStopAt the clock time each names.
		wantTypedAt []time.Duration
		wantStopAt  []string
	}{
		{
			name: "both warnings go out once, at the first tick the deadline is the lead away", lead: time.Minute,
			wantNoticeAt: []time.Duration{4 * time.Minute}, wantLeft: []time.Duration{time.Minute}, wantRaise: true,
			wantTypedAt: []time.Duration{4 * time.Minute}, wantStopAt: []string{"12:05:00 UTC"},
		},
		{
			name: "a lead longer than the time left warns at the first tick", lead: 10 * time.Minute,
			wantNoticeAt: []time.Duration{0}, wantLeft: []time.Duration{timeout}, wantRaise: true,
			wantTypedAt: []time.Duration{0}, wantStopAt: []string{"12:05:00 UTC"},
		},
		{
			name: "a runner with no notifier still types the line", lead: time.Minute, noNotifier: true,
			wantTypedAt: []time.Duration{4 * time.Minute}, wantStopAt: []string{"12:05:00 UTC"},
		},
		{
			name: "a failing notifier still has the line typed", lead: time.Minute, notifierErr: true,
			wantNoticeAt: []time.Duration{4 * time.Minute}, wantLeft: []time.Duration{time.Minute}, wantRaise: true,
			wantTypedAt: []time.Duration{4 * time.Minute}, wantStopAt: []string{"12:05:00 UTC"},
		},
		{
			name: "a notice with no limit key names no setting to raise", lead: time.Minute, noLimitKey: true,
			wantNoticeAt: []time.Duration{4 * time.Minute}, wantLeft: []time.Duration{time.Minute},
			wantTypedAt: []time.Duration{4 * time.Minute}, wantStopAt: []string{"12:05:00 UTC"},
		},
		{name: "a zero lead warns neither", lead: 0},
		{
			// The first attempt waits out the 60s send-ready window, in thirteen readings, and ends at 3m.
			name: "a line a busy session does not take is tried again 30s after the attempt ended", lead: 3 * time.Minute, busyPolls: 13,
			wantNoticeAt: []time.Duration{2 * time.Minute}, wantLeft: []time.Duration{3 * time.Minute}, wantRaise: true,
			wantTypedAt: []time.Duration{3*time.Minute + 30*time.Second}, wantStopAt: []string{"12:05:00 UTC"},
		},
		{
			name: "a pause defers both warnings, which name the moved deadline", lead: 10 * time.Minute, pausedUntil: time.Minute,
			wantNoticeAt: []time.Duration{time.Minute}, wantLeft: []time.Duration{timeout}, wantRaise: true,
			wantTypedAt: []time.Duration{time.Minute}, wantStopAt: []string{"12:06:00 UTC"},
		},
		{
			name: "a deadline moved out by more than the lead after the line is warned about again", lead: time.Minute,
			sleepAt: 4*time.Minute + 10*time.Second, sleepFor: 2 * time.Minute,
			wantNoticeAt: []time.Duration{4 * time.Minute, 6*time.Minute + 10*time.Second},
			wantLeft:     []time.Duration{time.Minute, 50 * time.Second}, wantRaise: true,
			wantTypedAt: []time.Duration{4 * time.Minute, 6*time.Minute + 10*time.Second},
			wantStopAt:  []string{"12:05:00 UTC", "12:07:00 UTC"},
		},
		{
			name: "a deadline moved out before the session takes the line is warned about again", lead: 3 * time.Minute, busyPolls: 13,
			sleepAt: 3*time.Minute + 5*time.Second, sleepFor: 4 * time.Minute,
			wantNoticeAt: []time.Duration{2 * time.Minute, 7*time.Minute + 5*time.Second},
			wantLeft:     []time.Duration{3 * time.Minute, time.Minute + 55*time.Second}, wantRaise: true,
			wantTypedAt: []time.Duration{7*time.Minute + 5*time.Second}, wantStopAt: []string{"12:09:00 UTC"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runDir := t.TempDir()
			start := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
			fc := newFakeClock(start)
			elapsed := func() time.Duration { return fc.Now().Sub(start) }
			resume := func(time.Time) {}
			step := func() {
				if tt.pausedUntil > 0 && elapsed() == tt.pausedUntil {
					resume(fc.Now())
				}
				if tt.sleepFor > 0 && elapsed() == tt.sleepAt {
					fc.asleep(tt.sleepFor)
				}
			}
			// One step per sleep, for longer than any row's last scripted time.
			clk := &jumpStepClock{multiStepClock: &multiStepClock{fakeClock: fc, steps: slices.Repeat([]func(){step}, 100)}, jump: dialogTick}

			active := append(slices.Repeat([]bool{true}, tt.busyPolls), false)
			reed := &typedPaneReed{
				fakeReed: &fakeReed{StatusQueue: liveStrandStatus(true), ActiveQueue: active},
				elapsed:  elapsed,
				pane:     "IDLE",
			}
			// An engine with an idle-session reading, so a send into a busy session waits out the send-ready window.
			engine := &idleEngine{sessionFakeEngine{waitingEngine: waitingEngine{fakeEngine: fakeEngine{StartupScript: []StartupState{StartupReady}}}}}
			fx := newFixture(t, reed, engine, withConfig(gateConfig), withClock(clk))
			stubInputSleep(t)
			if tt.pausedUntil > 0 {
				geometry, resumeCoverage := coverHub(t, start)
				fx.Runner.SetPause(geometry)
				resume = resumeCoverage
			}
			spec := Spec{
				OutputFiles:    []string{filepath.Join(runDir, "out.md")},
				Timeout:        timeout,
				DeadlineNotice: DeadlineNotice{Lead: tt.lead, LimitKey: limitKey},
			}
			if tt.noLimitKey {
				spec.DeadlineNotice.LimitKey = ""
			}
			run := fx.newRun(spec,
				withRunState(RunState{StrandGUID: "strand-1", StrandName: strandName, SessionID: "session-1", Started: true}),
				withRunEvents(""),
				withRunClock(clk, start.Add(timeout)))

			var notices []string
			var noticeAt []time.Duration
			if !tt.noNotifier {
				fx.Runner.SetNotifier(func(line string) error {
					if strings.Contains(line, "time limit in") {
						notices = append(notices, line)
						noticeAt = append(noticeAt, elapsed())
					}
					if tt.notifierErr {
						return errors.New("mail refused")
					}
					return nil
				})
			}
			result, err := run.Wait()
			if err != nil {
				t.Fatalf("Wait() error: %v", err)
			}
			if result.Outcome != OutcomeTimeout {
				t.Errorf("outcome = %q, want %q: a deadline warning stops no session and changes no outcome", result.Outcome, OutcomeTimeout)
			}

			if !slices.Equal(noticeAt, tt.wantNoticeAt) {
				t.Fatalf("deadline notices at %v = %q, want them at %v", noticeAt, notices, tt.wantNoticeAt)
			}
			for i, line := range notices {
				if !strings.HasPrefix(line, "Shuttle notice:") || strings.ContainsAny(line, "\n\r") {
					t.Errorf("deadline notice = %q, want one line opening Shuttle notice:", line)
				}
				for _, part := range []string{strandName, "its 5m0s time limit in " + tt.wantLeft[i].String()} {
					if !strings.Contains(line, part) {
						t.Errorf("deadline notice = %q, want it to hold %q", line, part)
					}
				}
				if got := strings.Contains(line, "raise "); got != tt.wantRaise {
					t.Errorf("deadline notice = %q, holds %q = %t, want %t", line, "raise ", got, tt.wantRaise)
				}
				if tt.wantRaise && !strings.Contains(line, "raise "+limitKey) {
					t.Errorf("deadline notice = %q, want it to name %q", line, limitKey)
				}
			}

			if !slices.Equal(reed.typedAt, tt.wantTypedAt) {
				t.Fatalf("deadline lines typed at %v = %q, want them at %v", reed.typedAt, reed.typed, tt.wantTypedAt)
			}
			for i, line := range reed.typed {
				if want := "[lym] This session is stopped at " + tt.wantStopAt[i] + ","; !strings.HasPrefix(line, want) {
					t.Errorf("typed deadline line = %q, want it to open %q", line, want)
				}
			}
		})
	}
}
