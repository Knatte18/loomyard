// endsession_test.go drives endSessionByNameVia through the fake tmux seam.

package reedengine

import (
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// exitCodeErr stands in for tmux's exit-1 "no such session" answer without spawning a process.
type exitCodeErr struct{ code int }

func (e exitCodeErr) Error() string { return "exit status" }
func (e exitCodeErr) ExitCode() int { return e.code }

func TestEndSessionByName_HasSessionFailureIsAnError(t *testing.T) {
	tiergate.Require(t, 0)
	var cmd TmuxCmd
	fake := installFakeTmuxOn(t, &cmd)
	fake.answer("has-session", "", errors.New("tmux unreachable"))
	fake.mustNotCall("kill-session", "kill-server")
	noScan := func() ([]int, error) { return nil, nil }
	if _, err := endSessionByNameVia(cmd, noScan, "", "sock", "pair", t.TempDir()); err == nil {
		t.Fatal("want error when has-session fails other than exit 1")
	}
}

// TestEndSessionByName_EndsTheServerOnlyWhenNoSessionCanRemain pins the server teardown after a session ended by name.
// The server ends on an empty session listing, one no server answers, or one that fails with the socket free.
// It stays up on a listing that names a session.
// It also stays up on a failed listing while a process holds the socket or the socket scan fails.
// Every tmux call from the session check through the teardown holds the hub-wide server lock.
func TestEndSessionByName_EndsTheServerOnlyWhenNoSessionCanRemain(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	lostServer := errors.New("lost server")
	tests := []struct {
		name            string
		listing         string
		listingErr      error
		socketPIDs      []int
		socketScanErr   error
		wantServerEnded bool
	}{
		{name: "LastSession", wantServerEnded: true},
		{name: "SiblingLive", listing: "sibling\n"},
		{name: "NoServerAnswersTheListing", listingErr: errors.New("no server running on /tmp/tmux-1000/lym-hub"), wantServerEnded: true},
		{name: "ListingFailsWithTheSocketFree", listingErr: lostServer, wantServerEnded: true},
		{name: "ListingFailsWithAProcessOnTheSocket", listingErr: lostServer, socketPIDs: []int{5151}},
		{name: "ListingAndSocketScanFail", listingErr: lostServer, socketScanErr: errors.New("list /proc: permission denied")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			lockDir := t.TempDir()
			var cmd TmuxCmd
			fake := installFakeTmuxOn(t, &cmd)
			var unlocked []string
			for _, verb := range []string{"has-session", "kill-session", "list-sessions", "kill-server"} {
				fake.answerFunc(verb, func([]string) (string, error) {
					if !serverLockHeld(t, lockDir) {
						unlocked = append(unlocked, verb)
					}
					if verb == "list-sessions" {
						return tt.listing, tt.listingErr
					}
					return "", nil
				})
			}
			scan := func() ([]int, error) { return tt.socketPIDs, tt.socketScanErr }

			ended, err := endSessionByNameVia(cmd, scan, "", "lym-endsession-"+tt.name, "pair", lockDir)

			if err != nil || !ended {
				t.Fatalf("endSessionByNameVia() = %v, %v; want true, nil", ended, err)
			}
			if got := fake.Count("kill-server"); (got == 1) != tt.wantServerEnded || got > 1 {
				t.Errorf("kill-server calls = %d; want the server ended = %v", got, tt.wantServerEnded)
			}
			if len(unlocked) != 0 {
				t.Errorf("tmux calls made without the server lock = %v; want none", unlocked)
			}
		})
	}
}
