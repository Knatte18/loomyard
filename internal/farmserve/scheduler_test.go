// scheduler_test.go covers the farm's lease queue over a fake free space and clock.

package farmserve

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// answerLog records the answers of a scheduler in the order they came.
type answerLog struct{ answers []farmwire.LeaseAnswer }

// ask requests slots at priority as the run runID.
func (l *answerLog) ask(s *scheduler, runID uint32, slots, priority int) {
	s.request("hub", farmwire.LeaseRequest{RunID: runID, Slots: slots, Priority: priority, ExpectedSeconds: 90},
		func(answer farmwire.LeaseAnswer) { l.answers = append(l.answers, answer) })
}

// granted returns the run ids granted so far, in the order of the grants.
func (l *answerLog) granted() []uint32 {
	var ids []uint32
	for _, answer := range l.answers {
		if answer.Granted {
			ids = append(ids, answer.RunID)
		}
	}
	return ids
}

func TestScheduler(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	started := time.Unix(100, 0)
	schedulerOf := func(slots int, free int64, freeErr error) *scheduler {
		return newScheduler(slots, func() (int64, error) { return free, freeErr }, func() time.Time { return started })
	}
	checkGrants := func(t *testing.T, log *answerLog, want ...uint32) {
		t.Helper()
		if got := log.granted(); !slices.Equal(got, want) {
			t.Errorf("granted runs = %v; want %v", got, want)
		}
	}

	t.Run("ADrainRefusesTheQueueAndLaterRequestsAndIdlesOnceTheGrantedRunsEnd", func(t *testing.T) {
		t.Parallel()
		s, log := schedulerOf(1, 8000, nil), &answerLog{}
		log.ask(s, 1, 1, 0)
		log.ask(s, 2, 1, 0)

		idle := s.drain()
		log.ask(s, 3, 1, 9)

		checkGrants(t, log, 1)
		var refused []uint32
		for _, answer := range log.answers {
			if answer.Refusal == drainRefusal {
				refused = append(refused, answer.RunID)
			}
		}
		if !slices.Equal(refused, []uint32{2, 3}) {
			t.Errorf("runs refused for the drain = %v; want [2 3]", refused)
		}
		select {
		case <-idle:
			t.Fatal("the drain idled while run 1 held its slot")
		default:
		}
		s.release("hub", 1)
		select {
		case <-idle:
		default:
			t.Error("the drain did not idle once run 1 released its slot")
		}
	})

	t.Run("ASecondRequestWaitsForTheRelease", func(t *testing.T) {
		t.Parallel()
		s, log := schedulerOf(1, 8000, nil), &answerLog{}
		log.ask(s, 1, 1, 0)
		log.ask(s, 2, 1, 0)
		checkGrants(t, log, 1)

		s.release("hub", 1)

		checkGrants(t, log, 1, 2)
	})

	t.Run("AHigherPriorityPassesAnEarlierRequest", func(t *testing.T) {
		t.Parallel()
		s, log := schedulerOf(1, 8000, nil), &answerLog{}
		log.ask(s, 1, 1, 0)
		log.ask(s, 2, 1, 0)
		log.ask(s, 3, 1, 2)

		s.release("hub", 1)

		checkGrants(t, log, 1, 3)
	})

	for _, tt := range []struct {
		name  string
		slots int
	}{{"NoSlotCountAsksForEverySlot", 0}, {"ACountAboveTheFarmsIsClamped", 5}} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s, log := schedulerOf(2, 8000, nil), &answerLog{}

			log.ask(s, 1, tt.slots, 0)

			want := farmwire.LeaseAnswer{RunID: 1, Granted: true, Slots: 2}
			if len(log.answers) != 1 || log.answers[0] != want {
				t.Errorf("answers = %+v; want %+v", log.answers, want)
			}
		})
	}

	for _, tt := range []struct {
		name    string
		free    int64
		freeErr error
		want    []string
	}{
		{"ShortFreeSpaceAnswersBusy", 4000, nil, []string{"busy", "4000 MB", "gocache", "gomodcache"}},
		{"AnUnreadableRootRefuses", 0, errors.New("no RAM root at /srv/lf"), []string{"RAM root at /srv/lf", "way forward"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s, log := schedulerOf(2, tt.free, tt.freeErr), &answerLog{}

			log.ask(s, 1, 1, 0)

			if len(log.answers) != 1 || log.answers[0].Granted {
				t.Fatalf("answers = %+v; want one refusal", log.answers)
			}
			for _, want := range tt.want {
				if !strings.Contains(log.answers[0].Refusal, want) {
					t.Errorf("refusal = %q; want it to hold %q", log.answers[0].Refusal, want)
				}
			}
			if held := s.report().Holders; len(held) != 0 {
				t.Errorf("holders = %+v; want none", held)
			}
		})
	}

	t.Run("ACancelledQueuedRequestIsNeverGranted", func(t *testing.T) {
		t.Parallel()
		s, log := schedulerOf(1, 8000, nil), &answerLog{}
		log.ask(s, 1, 1, 0)
		log.ask(s, 2, 1, 0)

		s.cancel("hub", 2)
		s.release("hub", 1)

		checkGrants(t, log, 1)
		if len(log.answers) != 1 {
			t.Errorf("answers = %+v; want none for the cancelled request", log.answers)
		}
	})

	t.Run("CancellingAGrantedRunFreesItsSlots", func(t *testing.T) {
		t.Parallel()
		s, log := schedulerOf(1, 8000, nil), &answerLog{}
		log.ask(s, 1, 1, 0)
		log.ask(s, 2, 1, 0)

		s.cancel("hub", 1)

		checkGrants(t, log, 1, 2)
	})

	t.Run("TheReportListsHoldersAndQueuedRequests", func(t *testing.T) {
		t.Parallel()
		s, log := schedulerOf(1, 8000, nil), &answerLog{}
		log.ask(s, 1, 1, 0)
		log.ask(s, 2, 1, 0)

		got := s.report()

		want := farmwire.QueueHolder{RunID: 1, Since: started, Slots: 1, ExpectedSeconds: 90}
		if got.Slots != 1 || len(got.Holders) != 1 || got.Holders[0] != want || len(got.Queued) != 1 {
			t.Errorf("report() = %+v; want 1 slot, the holder %+v and one queued request", got, want)
		}
	})
}
