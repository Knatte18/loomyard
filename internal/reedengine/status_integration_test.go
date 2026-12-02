// status_integration_test.go proves Status and MarkRetiring against a real tmux server:
// the answer for a worktree whose session was never started;
// and the Retiring flag's round trip through the state file and Status.

package reedengine

import (
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStatus_NoSessionWrapsErrNoSession(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newSharedServerEngine(t)
	if err := e.tmux.run("kill-session", "-t", exactSessionTarget(e.SessionName())); err != nil {
		t.Fatalf("kill-session: %v", err)
	}

	_, err := e.Status()
	if err == nil {
		t.Fatal("Status on a worktree with no session = nil error, want a no-session error")
	}
	if !errors.Is(err, ErrNoSession) {
		t.Errorf("Status error = %v, want errors.Is(err, ErrNoSession)", err)
	}
	if want := `no reed session; run "lym reed up"`; !strings.Contains(err.Error(), want) {
		t.Errorf("Status error text = %q, want it to carry %q", err.Error(), want)
	}
}

func TestMarkRetiring_RoundTripsThroughStateAndStatus(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newSharedServerEngine(t)
	selvagePane := firstPaneOf(t, e)
	strandPane := splitPane(t, e, selvagePane, foregroundPaneCommand)
	st := &ReedState{
		SelvagePaneID:  selvagePane,
		PaneGeneration: readSessionGeneration(t, e, e.SessionName()),
		Strands: []Strand{
			{GUID: "marked", Name: "marked", PaneID: strandPane},
			{GUID: "other", Name: "other"},
		},
	}
	if err := SaveState(e.stateDir(), st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}

	if err := e.MarkRetiring("marked", true); err != nil {
		t.Fatalf("MarkRetiring(true): %v", err)
	}
	loaded, err := LoadState(e.stateDir())
	if err != nil || loaded == nil {
		t.Fatalf("LoadState = %v, %v", loaded, err)
	}
	if !loaded.Strands[0].Retiring || loaded.Strands[1].Retiring {
		t.Fatalf("persisted Retiring = [%v %v]; want [true false]", loaded.Strands[0].Retiring, loaded.Strands[1].Retiring)
	}

	result, err := e.Status()
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if !result.Strands[0].Retiring || result.Strands[1].Retiring {
		t.Fatalf("Status Retiring = [%v %v]; want [true false]", result.Strands[0].Retiring, result.Strands[1].Retiring)
	}

	if err := e.MarkRetiring("marked", false); err != nil {
		t.Fatalf("MarkRetiring(false): %v", err)
	}
	loaded, err = LoadState(e.stateDir())
	if err != nil || loaded == nil {
		t.Fatalf("LoadState = %v, %v", loaded, err)
	}
	if loaded.Strands[0].Retiring {
		t.Fatal("Retiring still set after MarkRetiring(false)")
	}
}
