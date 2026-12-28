// driverlocks_test.go covers what `lym loom resume` does with a run's driver.

package loomcore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestResumeStepOf(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts loomcore.ResumeFacts
		want  loomcore.ResumeStep
	}{
		{"ARunningRunUnderItsRunLockIsAlreadyRunning", loomcore.ResumeFacts{Running: true, RunLockHeld: true}, loomcore.ResumeAlreadyRunning},
		{"ARunningRunUnderItsDriverLockIsAlreadyRunning", loomcore.ResumeFacts{Running: true, DriverLockHeld: true}, loomcore.ResumeAlreadyRunning},
		{"ARunningRunWithNoHeldLockHasNoDriver", loomcore.ResumeFacts{Running: true}, loomcore.ResumeNoDriver},
		{"AHaltedRunWhoseGoDriverWaitsIsAnswered", loomcore.ResumeFacts{DriverLockHeld: true, RunLockHeld: true, DriverWaiting: true}, loomcore.ResumeDriverWaiting},
		{"AHaltedRunUnderItsRunLockIsRefused", loomcore.ResumeFacts{RunLockHeld: true, DriverLockHeld: true}, loomcore.ResumeRunLockBusy},
		{"AHaltedRunUnderItsDriverLockIsRefused", loomcore.ResumeFacts{DriverLockHeld: true}, loomcore.ResumeDriverLockBusy},
		{"AHaltedRunWithNoHeldLockHasNoDriver", loomcore.ResumeFacts{}, loomcore.ResumeNoDriver},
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
