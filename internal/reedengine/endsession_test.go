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
	if _, err := endSessionByNameVia(cmd, "", "sock", "pair"); err == nil {
		t.Fatal("want error when has-session fails other than exit 1")
	}
}
