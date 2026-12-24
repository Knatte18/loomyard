// dobbywatch_test.go drives the watcher's dobby check over scripted reads of whether the dobby runs.

package orchengine

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// heldLock records whether it is locked.
type heldLock struct{ held bool }

// Lock implements sync.Locker.
func (l *heldLock) Lock() { l.held = true }

// Unlock implements sync.Locker.
func (l *heldLock) Unlock() { l.held = false }

func TestWatchDobby(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const started = "the dobby of prime was not running, so the orch watcher started it again; its log, /hub/prime/.lym/beam/dobby.log, names why the one before it ended where lym could read it"
	const goneAgain = "the dobby of prime is gone again since the orch watcher started it, and the watcher starts it no more; way forward: read why it ended in /hub/prime/.lym/beam/dobby.log, fix that, then run lym beam start"
	const startFailed = "the dobby of prime is not running, and the orch watcher could not start it: an anchor change stands; way forward: fix the cause it names, then run lym beam start"

	tests := []struct {
		name string
		// live is what each read answers, in order;
		// the check ends after the last.
		live     []bool
		startErr error
		// startFindsLive makes each start report a dobby that was live already.
		startFindsLive bool
		// postErrs fail the first posts, one each, in order.
		postErrs      []error
		wantStarts    int
		wantPosted    []string
		wantPostTries int
	}{
		{name: "ALiveDobbyIsNeverStarted", live: []bool{true, true, true}},
		{name: "ADobbyGoneAtNoTwoReadsInARowIsNotStarted", live: []bool{false, true, false, true}},
		{name: "ADobbyGoneAtTwoReadsInARowIsStartedAndTheOrchToldOnce", live: []bool{false, false, true, true}, wantStarts: 1, wantPosted: []string{started}, wantPostTries: 1},
		{name: "AStartedDobbyGoneAgainIsToldOnceAndStartedNoMore", live: []bool{false, false, false, false, false, false, false}, wantStarts: 1, wantPosted: []string{started, goneAgain}, wantPostTries: 2},
		{name: "AFailedStartIsToldOnceWithItsCause", live: []bool{false, false, false, false, false}, startErr: errors.New("an anchor change stands"), wantStarts: 1, wantPosted: []string{startFailed}, wantPostTries: 1},
		{name: "ADobbyGoneAgainAfterItReadLiveIsStartedAgain", live: []bool{false, false, true, false, false}, wantStarts: 2, wantPosted: []string{started, started}, wantPostTries: 2},
		{name: "ALineThatDoesNotPostIsSentAgainAtTheNextRead", live: []bool{false, false, true}, postErrs: []error{errors.New("creel down")}, wantStarts: 1, wantPosted: []string{started}, wantPostTries: 2},
		{name: "AStartThatFindsTheDobbyLiveTellsNothingAndEndsTheAbsence", live: []bool{false, false, false, false}, startFindsLive: true, wantStarts: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ready := make(chan time.Time)
			close(ready)
			reads, starts, postTries := 0, 0, 0
			postErrs := slices.Clone(tt.postErrs)
			var posted []string
			var waits []time.Duration
			hold := &heldLock{}

			WatchDobby(ctx, DobbyWatch{
				Hold:     hold,
				Worktree: "prime",
				LogPath:  "/hub/prime/.lym/beam/dobby.log",
				Every:    time.Minute,
				After: func(d time.Duration) <-chan time.Time {
					waits = append(waits, d)
					return ready
				},
				Live: func() (bool, error) {
					reads++
					if reads == len(tt.live) {
						cancel()
					}
					return tt.live[reads-1], nil
				},
				Start: func() (bool, error) {
					if !hold.held {
						t.Error("Start ran without Hold locked")
					}
					starts++
					return tt.startFindsLive, tt.startErr
				},
				Post: func(line string) error {
					if !hold.held {
						t.Error("Post ran without Hold locked")
					}
					postTries++
					if len(postErrs) > 0 {
						err := postErrs[0]
						postErrs = postErrs[1:]
						return err
					}
					posted = append(posted, line)
					return nil
				},
			})

			if hold.held {
				t.Error("Hold is still locked after the check ended")
			}
			if reads != len(tt.live) {
				t.Errorf("reads = %d; want %d", reads, len(tt.live))
			}
			if starts != tt.wantStarts {
				t.Errorf("starts = %d; want %d", starts, tt.wantStarts)
			}
			if !slices.Equal(posted, tt.wantPosted) {
				t.Errorf("posted = %q; want %q", posted, tt.wantPosted)
			}
			if postTries != tt.wantPostTries {
				t.Errorf("post tries = %d; want %d", postTries, tt.wantPostTries)
			}
			if slices.ContainsFunc(waits, func(d time.Duration) bool { return d != time.Minute }) {
				t.Errorf("waits = %v; want each a minute", waits)
			}
		})
	}
}
