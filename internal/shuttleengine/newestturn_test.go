// newestturn_test.go covers the reading of what started the newest turn of a strand's running run.

package shuttleengine

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestReadNewestTurn_TellsTheOperatorsTextFromEveryOther(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const strand = "ly:task:approval"
	running := RunState{RunID: "run-new", CreatedAt: "2026-10-28T09:00:00Z", Outcome: runOutcomeRunning, StrandName: strand}
	tests := []struct {
		name   string
		run    RunState
		events string
		want   Turn
		found  bool
	}{
		{"TheOperatorTypedTheNewest", running, "PROMPT:skill load\nPROMPT:the prompt\nPROMPT:approve goal\n", Turn{Position: 56, OperatorText: "approve goal"}, true},
		{"ASendStartedTheNewest", running, "PROMPT:skill load\nPROMPT:the prompt\nPROMPT:approve goal\nPROMPT:a parent send\n", Turn{Position: 77}, true},
		{"ThePromptStartedTheNewest", running, "PROMPT:skill load\nPROMPT:approve goal\n", Turn{Position: 38}, true},
		{"TheRunHasEnded", RunState{RunID: "run-new", CreatedAt: running.CreatedAt, Outcome: string(OutcomeDone), StrandName: strand},
			"PROMPT:skill load\nPROMPT:the prompt\nPROMPT:approve goal\n", Turn{}, false},
		{"AnotherStrandsRun", RunState{RunID: "run-new", CreatedAt: running.CreatedAt, Outcome: runOutcomeRunning, StrandName: "ly:task:darn"},
			"PROMPT:skill load\nPROMPT:the prompt\nPROMPT:approve goal\n", Turn{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t, &fakeReed{}, instructionEngine{&fakeEngine{}})
			seedPredecessor(t, fx, tt.run, tt.events)

			got, found, err := ReadNewestTurn(fx.Runner.cfg, fx.Runner.anchorPath, fx.Runner.engines, strand)
			if err != nil || found != tt.found || got != tt.want {
				t.Errorf("ReadNewestTurn() = %+v, %v, %v; want %+v, %v, nil", got, found, err, tt.want, tt.found)
			}
		})
	}
}
