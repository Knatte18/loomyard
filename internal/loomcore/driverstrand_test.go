// driverstrand_test.go covers what `lym loom start` and `lym loom resume` do with a run's driver.

package loomcore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestResumeStepOf pins what resume does for a run by its state, its driver strand and its locks.
func TestResumeStepOf(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts loomcore.ResumeFacts
		want  loomcore.ResumeStep
	}{
		{"ARunningRunWithALiveDriverIsAlreadyRunning", loomcore.ResumeFacts{Running: true, DriverLive: true}, loomcore.ResumeAlreadyRunning},
		{"ARunningRunUnderItsRunLockIsAlreadyRunning", loomcore.ResumeFacts{Running: true, RunLockHeld: true}, loomcore.ResumeAlreadyRunning},
		{"ARunningRunUnderItsDriverLockIsAlreadyRunning", loomcore.ResumeFacts{Running: true, DriverLockHeld: true}, loomcore.ResumeAlreadyRunning},
		{"ARunningRunWithNoDriverAtAllHasNoLiveDriver", loomcore.ResumeFacts{Running: true}, loomcore.ResumeNoLiveDriver},
		{"AHaltedRunWhoseGoDriverWaitsIsAnswered", loomcore.ResumeFacts{DriverLockHeld: true, RunLockHeld: true, DriverWaiting: true}, loomcore.ResumeDriverWaiting},
		{"AHaltedRunUnderItsRunLockIsRefused", loomcore.ResumeFacts{DriverLive: true, RunLockHeld: true, DriverLockHeld: true}, loomcore.ResumeRunLockBusy},
		{"AHaltedRunUnderItsDriverLockIsRefused", loomcore.ResumeFacts{DriverLockHeld: true}, loomcore.ResumeDriverLockBusy},
		{"AHaltedRunWithNoLiveDriverHasNone", loomcore.ResumeFacts{}, loomcore.ResumeNoLiveDriver},
		{"AHaltedRunWithALiveDriverWakesItOnceParked", loomcore.ResumeFacts{DriverLive: true}, loomcore.ResumeWakeParked},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.ResumeStepOf(tt.facts); got != tt.want {
				t.Errorf("ResumeStepOf(%+v) = %v; want %v", tt.facts, got, tt.want)
			}
		})
	}
}

// TestNoLiveDriverRefusal pins the way forward of a resume with no driver to wake, by what reed holds for the strand.
func TestNoLiveDriverRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const head = "loom resume: the run has no live driver to wake, and resume starts none; "
	tests := []struct {
		name            string
		found, retiring bool
		want            string
	}{
		{"NoStrand", false, false, head + `reed holds no driver strand for it, so run "start-verb" in the task worktree`},
		{"ARetiringStrand", true, true, head + `its driver strand is retiring, so run "start-verb" in the task worktree, which removes the retiring strand and spawns a fresh driver`},
		{"ADeadStrand", true, false, head + `its driver strand is dead, so run "lym batten run <slug>" from the prime when no batten run is watching the child, which brings the driver back, then run "resume-verb" again; run "start-verb" in the task worktree when a batten run is already watching or its revive failed`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.NoLiveDriverRefusal(tt.found, tt.retiring, "start-verb", "resume-verb"); got != tt.want {
				t.Errorf("NoLiveDriverRefusal(%v, %v) = %q; want %q", tt.found, tt.retiring, got, tt.want)
			}
		})
	}
}

// TestStartStrandFacts pins what start does with a run's driver by its locks, its strand and its park marker.
func TestStartStrandFacts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name                 string
		facts                loomcore.StartStrandFacts
		wantParkedLive       bool
		wantPostRunWorkHolds bool
		wantPutsDriverToWork bool
		wantDriverAtWork     bool
	}{
		{name: "NoDriverSpawnsOne", facts: loomcore.StartStrandFacts{MustSpawn: true}, wantPutsDriverToWork: true},
		{name: "AParkedStrandIsWoken", facts: loomcore.StartStrandFacts{StrandLive: true, MarkerPresent: true}, wantParkedLive: true, wantPutsDriverToWork: true},
		{
			name:                 "AParkedStrandUnderTheRunLockWaitsOutThePostRunWork",
			facts:                loomcore.StartStrandFacts{StrandLive: true, MarkerPresent: true, RunLockHeld: true},
			wantParkedLive:       true,
			wantPostRunWorkHolds: true,
			wantPutsDriverToWork: true,
		},
		{name: "ALiveStrandWithNoMarkerIsLeftAtWork", facts: loomcore.StartStrandFacts{StrandLive: true}, wantDriverAtWork: true},
		{name: "AHeldDriverLockIsADriverAtWork", facts: loomcore.StartStrandFacts{DriverLockHeld: true}, wantDriverAtWork: true},
		{name: "ARunLockWithNoDriverAliveIsPostRunWork", facts: loomcore.StartStrandFacts{RunLockHeld: true}, wantPostRunWorkHolds: true},
		{name: "ARunLockBesideAHeldDriverLockIsADriverAtWork", facts: loomcore.StartStrandFacts{RunLockHeld: true, DriverLockHeld: true}, wantDriverAtWork: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := tt.facts
			if got := f.ParkedLive(); got != tt.wantParkedLive {
				t.Errorf("ParkedLive() = %v; want %v", got, tt.wantParkedLive)
			}
			if got := f.PostRunWorkHolds(); got != tt.wantPostRunWorkHolds {
				t.Errorf("PostRunWorkHolds() = %v; want %v", got, tt.wantPostRunWorkHolds)
			}
			if got := f.PutsDriverToWork(); got != tt.wantPutsDriverToWork {
				t.Errorf("PutsDriverToWork() = %v; want %v", got, tt.wantPutsDriverToWork)
			}
			if got := f.DriverAtWork(); got != tt.wantDriverAtWork {
				t.Errorf("DriverAtWork() = %v; want %v", got, tt.wantDriverAtWork)
			}
		})
	}
}
