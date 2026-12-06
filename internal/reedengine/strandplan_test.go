// strandplan_test.go pins at tier0 what the strand ops decide from the strand table over a scripted tmux.
// It covers the hold ops' refusals and the add's attribution log line, which no live server is needed to show.

package reedengine

import (
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestHoldOps_RefuseWhatTheStrandTableCannotServe pins how the hold ops read the strand table.
// A release clears the held mark and nothing else.
// An end, a release or a relaunch naming a strand the table lacks wraps ErrUnknownStrand, so a removal in between wins.
// A relaunch of a strand that is not held is refused and leaves its commands as they were.
func TestHoldOps_RefuseWhatTheStrandTableCannotServe(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	spec := RelaunchSpec{Cmd: "sleep 601", ResumeCmd: "sleep 602", SessionID: "session-2"}
	tests := []struct {
		name        string
		op          func(e *Engine) error
		wantUnknown bool
		wantErr     string
		wantHeld    bool
	}{
		{"ReleaseClearsTheHeldMark", func(e *Engine) error { return e.ReleaseStrandHold("held") }, false, "", false},
		{"ReleaseOfAnUnknownStrand", func(e *Engine) error { return e.ReleaseStrandHold("gone") }, true, "", true},
		{"EndOfAnUnknownStrand", func(e *Engine) error { return e.EndStrandProcess("gone") }, true, "", true},
		{"RelaunchOfARemovedStrand", func(e *Engine) error { return e.RelaunchStrand("gone", spec) }, true, "", true},
		{"RelaunchOfAStrandThatIsNotHeld", func(e *Engine) error { return e.RelaunchStrand("running", spec) }, false, "not held", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newTestEngine(t)
			installFakeTmux(t, e)
			own := render.Display{Anchor: render.AnchorOwnWindow}
			err := SaveState(e.stateDir(), &ReedState{Strands: []Strand{
				{GUID: "held", Name: "tc:tslug:held", Held: true, Cmd: "sleep 600", Display: own},
				{GUID: "running", Name: "tc:tslug:running", PaneID: "%2", Cmd: "sleep 600", Display: own},
			}})
			if err != nil {
				t.Fatalf("SaveState: %v", err)
			}

			err = tt.op(e)

			switch {
			case tt.wantUnknown:
				if !errors.Is(err, ErrUnknownStrand) {
					t.Errorf("error = %v, want one wrapping ErrUnknownStrand", err)
				}
			case tt.wantErr != "":
				if err == nil || errors.Is(err, ErrUnknownStrand) || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("error = %v, want a refusal naming %q", err, tt.wantErr)
				}
			case err != nil:
				t.Errorf("error = %v, want nil", err)
			}
			held, ok := stateStrand(t, e, "held")
			if !ok || held.Held != tt.wantHeld || held.Cmd != "sleep 600" {
				t.Errorf("held strand after the op = (%+v, %v), want Held %v and its command kept", held, ok, tt.wantHeld)
			}
			running, ok := stateStrand(t, e, "running")
			if !ok || running.Cmd != "sleep 600" || running.PaneID != "%2" || running.Held {
				t.Errorf("running strand after the op = (%+v, %v), want it untouched", running, ok)
			}
		})
	}
}

// TestLogColdAddAttribution_NamesTheSocketAndSessionOnlyWhenTheAddBooted pins the attribution line of an add.
// A cold add booted a session and logs the line with the engine's socket and session.
// A warm add booted nothing and logs none.
// It captures the process-global logger, so it does not run in parallel.
func TestLogColdAddAttribution_NamesTheSocketAndSessionOnlyWhenTheAddBooted(t *testing.T) {
	tiergate.Require(t, 0)
	const attributionLine = "reed: add self-healed a cold worktree's session"
	tests := []struct {
		name   string
		booted bool
	}{
		{"ColdAddBootedTheSession", true},
		{"WarmAddBootedNothing", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := logcapture.CaptureVerbose(t)
			e := newTestEngine(t)

			e.logColdAddAttribution(tt.booted)

			got := logs.String()
			if strings.Contains(got, attributionLine) != tt.booted {
				t.Fatalf("log = %q, want the attribution line = %v", got, tt.booted)
			}
			if !tt.booted {
				return
			}
			for _, field := range []string{"socket=" + e.Socket(), "session=" + e.SessionName()} {
				if !strings.Contains(got, field) {
					t.Errorf("log = %q, want it to carry %s", got, field)
				}
			}
		})
	}
}
