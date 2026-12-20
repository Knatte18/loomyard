// outcomerules_test.go tables the steps of the plan executor, lead seat and half outcome rules.

package shedadapters

import (
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// TestDecideWebster covers what a plan executor run maps to.
func TestDecideWebster(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts websterFacts
		want  websterStep
	}{
		{"OperatorOnlyError", websterFacts{runErr: websterengine.ErrBatchDeadEnd}, websterHalt},
		{"OtherError", websterFacts{runErr: errors.New("bad")}, websterFail},
		{"Done", websterFacts{outcome: "done"}, websterDone},
		{"Stuck", websterFacts{outcome: "stuck"}, websterStuck},
		{"Unrecognized", websterFacts{outcome: "other"}, websterUnrecognized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := decideWebster(tt.facts); got != tt.want {
				t.Errorf("decideWebster(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}

// TestDecideLead covers what a lead seat's table maps to.
func TestDecideLead(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts leadFacts
		want  leadStep
	}{
		{"WriterEnded", leadFacts{writerEnded: true, ended: shuttleengine.OutcomeDone}, leadExitAsWriter},
		{"DoneWithoutOutputs", leadFacts{ended: shuttleengine.OutcomeDone}, leadFailNoOutputs},
		{"DoneWithFailedGate", leadFacts{ended: shuttleengine.OutcomeDone, outputs: 1, gateFailed: true}, leadStuckGate},
		{"Done", leadFacts{ended: shuttleengine.OutcomeDone, outputs: 1}, leadPass},
		{"NeverStartedWithError", leadFacts{ended: shuttleengine.OutcomeDied, notStarted: true, startError: true}, leadFailNotStartedWithError},
		{"NeverStarted", leadFacts{ended: shuttleengine.OutcomeTimeout, notStarted: true}, leadFailNotStarted},
		{"Died", leadFacts{ended: shuttleengine.OutcomeDied}, leadFailDied},
		{"TimedOut", leadFacts{ended: shuttleengine.OutcomeTimeout}, leadStuckTimeout},
		{"Unrecognized", leadFacts{ended: "other"}, leadFailUnrecognized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := decideLead(tt.facts); got != tt.want {
				t.Errorf("decideLead(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}

// TestDecideHalf covers what one review or fix half's ending leads to.
func TestDecideHalf(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	done, died := shuttleengine.OutcomeDone, shuttleengine.OutcomeDied
	tests := []struct {
		name  string
		facts halfFacts
		want  halfStep
	}{
		{"ResumedDied", halfFacts{ended: died, resumeProbe: true}, halfRespawn},
		{"FirstDied", halfFacts{ended: died, attempt: 1}, halfRetry},
		{"LaterForkMismatch", halfFacts{ended: done, attempt: 2, forkMismatch: true}, halfFailForkRun},
		{"Done", halfFacts{ended: done, attempt: 1}, halfAccept},
		{"DiedAfterFork", halfFacts{ended: died, attempt: 2, priorForkFail: true}, halfFailAfterFork},
		{"DiedTwice", halfFacts{ended: shuttleengine.OutcomeTimeout, attempt: 2}, halfFailTwice},
		{"Unrecognized", halfFacts{ended: "other", attempt: 1}, halfUnrecognized},
		{"FirstForkMismatch", halfFacts{ended: done, attempt: 1, forkMismatch: true}, halfRetry},
		{"ResumedForkMismatch", halfFacts{ended: done, forkMismatch: true, resumeProbe: true}, halfRespawn},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := decideHalf(tt.facts); got != tt.want {
				t.Errorf("decideHalf(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}
