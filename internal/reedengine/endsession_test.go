// endsession_test.go drives endSessionByNameVia through the fake tmux seam.

package reedengine

import (
	"errors"
	"testing"
)

// exitCodeErr stands in for tmux's exit-1 "no such session" answer without spawning a process.
type exitCodeErr struct{ code int }

func (e exitCodeErr) Error() string { return "exit status" }
func (e exitCodeErr) ExitCode() int { return e.code }

func testEndSessionByNameHasSessionFailure(t *testing.T) {
	var cmd TmuxCmd
	fake := installFakeTmuxOn(t, &cmd)
	fake.answer("has-session", "", errors.New("tmux unreachable"))
	fake.mustNotCall("kill-session", "kill-server")
	noScan := func() ([]socketServer, error) { return nil, nil }
	if _, err := endSessionByNameVia(serverProbe{cmd: cmd, scan: noScan}, "", "sock", "pair", t.TempDir()); err == nil {
		t.Fatal("want error when has-session fails other than exit 1")
	}
}

func testEndSessionByNameServerTeardown(t *testing.T) {
	lostServer := errors.New("lost server")
	tests := []struct {
		name            string
		listing         string
		listingErr      error
		servers         []socketServer
		socketScanErr   error
		wantServerEnded bool
	}{
		{name: "LastSession", wantServerEnded: true},
		{name: "SiblingLive", listing: "sibling\n"},
		{name: "NoServerAnswersTheListing", listingErr: errors.New("no server running on /tmp/tmux-1000/lym-hub"), wantServerEnded: true},
		{name: "ListingFailsWithTheSocketFree", listingErr: lostServer, wantServerEnded: true},
		{name: "ListingFailsWithAServerOnTheSocket", listingErr: lostServer, servers: []socketServer{{PID: 5151}}},
		{name: "ListingFailsWithOnlyAnIdleHelperOnTheSocket", listingErr: lostServer, servers: []socketServer{{PID: 5151, HostsNone: true}}, wantServerEnded: true},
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
			scan := func() ([]socketServer, error) { return tt.servers, tt.socketScanErr }

			ended, err := endSessionByNameVia(serverProbe{cmd: cmd, scan: scan}, "", "lym-endsession-"+tt.name, "pair", lockDir)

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
