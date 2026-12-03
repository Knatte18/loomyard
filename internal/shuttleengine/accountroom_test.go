// accountroom_test.go covers a start's wait for account room: what it registers while held, and when it launches.

package shuttleengine

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// roomEngine is a fakeEngine that implements LaunchRoomKeeper with scripted answers, the last sticking.
// It records how many strands reed held at each ask, and the time of each ask.
type roomEngine struct {
	*fakeEngine

	answers []LaunchRoom
	err     error
	reed    *fakeReed
	clock   Clock
	// strandsAtAsk is the count of AddStrand calls reed had seen at each ask.
	strandsAtAsk []int
	askedAt      []time.Time
}

// ReserveLaunchRoom records the ask and answers the next scripted answer.
func (e *roomEngine) ReserveLaunchRoom(Spec) (LaunchRoom, error) {
	e.strandsAtAsk = append(e.strandsAtAsk, len(e.reed.AddStrandCalls))
	e.askedAt = append(e.askedAt, e.clock.Now())
	if e.err != nil {
		return LaunchRoom{}, e.err
	}
	answer := e.answers[min(len(e.strandsAtAsk), len(e.answers))-1]
	return answer, nil
}

// TestRunner_Start_WaitsForAccountRoom pins that a fresh start registers no strand and prepares nothing before admission.
// It asks its engine again on a doubling wait.
// An error from the ask refuses the start before anything is prepared.
func TestRunner_Start_WaitsForAccountRoom(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	refused := LaunchRoom{Account: AccountPick{Letter: "A", Number: 1}, Forecast: "5h 97%", Reason: "five_hour forecasts 97%"}
	tests := []struct {
		name    string
		answers []LaunchRoom
		err     error
		// wantGaps is the wait before each ask after the first.
		wantGaps []time.Duration
		wantErr  bool
	}{
		{
			name:     "ALaunchRefusedThriceStartsAtTheFourthAsk",
			answers:  []LaunchRoom{refused, refused, refused, {Admitted: true}},
			wantGaps: []time.Duration{15 * time.Second, 30 * time.Second, time.Minute},
		},
		{name: "AnAdmittedLaunchStartsAtOnce", answers: []LaunchRoom{{Admitted: true}}},
		{name: "AnAskThatFailsRefusesTheStart", err: errors.New("no account"), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}}
			clock := newFakeClock(time.Now())
			engine := &roomEngine{fakeEngine: &fakeEngine{PrepareLaunch: Launch{Cmd: "launch-cmd", SessionID: "session-1"}}, answers: tt.answers, err: tt.err, reed: reed, clock: clock}
			readyStart(reed, engine.fakeEngine)
			fx := newFixture(t, reed, engine, withConfig(fastConfig), withClock(clock))

			_, err := fx.Runner.Start(Spec{Prompt: "do the thing", OutputFiles: []string{"out.md"}})

			if tt.wantErr {
				if err == nil || len(engine.PrepareCalls) != 0 || len(reed.AddStrandCalls) != 0 {
					t.Errorf("Start() error = %v, Prepare calls %d, AddStrand calls %d; want an error and nothing prepared",
						err, len(engine.PrepareCalls), len(reed.AddStrandCalls))
				}
				return
			}
			if err != nil {
				t.Fatalf("Start() error: %v", err)
			}
			if want := make([]int, len(tt.answers)); !slices.Equal(engine.strandsAtAsk, want) {
				t.Errorf("strands registered at each ask = %v; want %v, none before the admission", engine.strandsAtAsk, want)
			}
			var gaps []time.Duration
			for i := 1; i < len(engine.askedAt); i++ {
				gaps = append(gaps, engine.askedAt[i].Sub(engine.askedAt[i-1]))
			}
			if !slices.Equal(gaps, tt.wantGaps) {
				t.Errorf("waits between asks = %v; want %v", gaps, tt.wantGaps)
			}
			if len(engine.PrepareCalls) != 1 || len(reed.AddStrandCalls) != 1 {
				t.Errorf("Prepare calls %d, AddStrand calls %d; want one of each once admitted", len(engine.PrepareCalls), len(reed.AddStrandCalls))
			}
		})
	}
}
