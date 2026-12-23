// flowwalk_test.go holds what the tests of the flows share.
// One driver walks a rule to its end, and the checks run a rule and its verdict over tables of made-up snapshots.

package fabriccore_test

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
)

// walkFlow asks rule for its next step, from snapshot on, until it asks for none, and returns the snapshot it ends on.
// Before onRead fills what the asked fields find into the snapshot, the snapshot holds the phase asked for.
// A phase whose read onRead records as failed is not kept, and a refusal fails the test.
// onRun returns the outcome of one action, and an action that is not done ends its list.
// The fields an answer reads again are read once its list ended, however it ended.
func walkFlow(
	t *testing.T, rule fabriccore.Rule, snapshot fabriccore.Snapshot,
	onRead func(*fabriccore.Snapshot, []fabriccore.Field), onRun func(fabriccore.Action) fabriccore.Outcome,
) fabriccore.Snapshot {
	t.Helper()
	for range 40 {
		answer := rule(snapshot)
		switch {
		case answer.Refusal != nil:
			t.Fatalf("the flow refused: %v", answer.Refusal)
		case answer.Phase != "":
			snapshot.Phases = append(snapshot.Phases, answer.Phase)
			failures := len(snapshot.ReadFailures)
			onRead(&snapshot, answer.Read)
			if len(snapshot.ReadFailures) > failures {
				snapshot.Phases = snapshot.Phases[:len(snapshot.Phases)-1]
			}
		case len(answer.Actions) > 0:
			for _, action := range answer.Actions {
				outcome := onRun(action)
				snapshot.Outcomes = append(snapshot.Outcomes, outcome)
				if outcome.Class != fabriccore.OutcomeDone {
					break
				}
			}
			if len(answer.Reread) > 0 {
				onRead(&snapshot, answer.Reread)
			}
		default:
			return snapshot
		}
	}
	t.Fatalf("the flow did not end; outcomes %+v", snapshot.Outcomes)
	return snapshot
}

// ranActions returns a done outcome per action, the last one failed when failLast is set.
func ranActions(failLast bool, actions ...fabriccore.Action) []fabriccore.Outcome {
	var outcomes []fabriccore.Outcome
	for _, action := range actions {
		outcomes = append(outcomes, fabriccore.Outcome{Action: action, Class: fabriccore.OutcomeDone})
	}
	if failLast {
		outcomes[len(outcomes)-1].Class = fabriccore.OutcomeFailed
	}
	return outcomes
}

// flowRow is one made-up snapshot and what a flow's rule answers to it.
type flowRow struct {
	name     string
	snapshot fabriccore.Snapshot
	want     fabriccore.Answer
}

// checkFlow runs each row's snapshot through rule.
func checkFlow(t *testing.T, rule fabriccore.Rule, rows []flowRow) {
	t.Helper()
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := rule(tt.snapshot); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("answer = %+v; want %+v", got, tt.want)
			}
		})
	}
}

// flowEndRow is one made-up snapshot and what a flow's rule answers to it.
// verdict is the flow's verdict there, set only on a row whose want is the empty answer.
type flowEndRow[V any] struct {
	name     string
	snapshot fabriccore.Snapshot
	want     fabriccore.Answer
	verdict  V
}

// checkFlowEnds runs each row's snapshot through rule, and through verdict too when the row wants the flow to end there.
func checkFlowEnds[V any](t *testing.T, rule fabriccore.Rule, verdict func(fabriccore.Snapshot) V, rows []flowEndRow[V]) {
	t.Helper()
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := rule(tt.snapshot); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("answer = %+v; want %+v", got, tt.want)
			}
			if !reflect.DeepEqual(tt.want, fabriccore.Answer{}) {
				return
			}
			if got := verdict(tt.snapshot); !reflect.DeepEqual(got, tt.verdict) {
				t.Errorf("verdict = %+v; want %+v", got, tt.verdict)
			}
		})
	}
}

// flowVerdictRow is one made-up snapshot and the verdict a flow gives on it.
type flowVerdictRow[V any] struct {
	name     string
	snapshot fabriccore.Snapshot
	want     V
}

// checkVerdicts runs each row's snapshot through verdict, in a subtest named prefix followed by the row's name.
func checkVerdicts[V any](t *testing.T, prefix string, verdict func(fabriccore.Snapshot) V, rows []flowVerdictRow[V]) {
	t.Helper()
	for _, tt := range rows {
		t.Run(prefix+tt.name, func(t *testing.T) {
			t.Parallel()
			if got := verdict(tt.snapshot); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("verdict = %+v; want %+v", got, tt.want)
			}
		})
	}
}

// read is the answer that asks phase to read field.
func read(phase fabriccore.Phase, field fabriccore.Field) fabriccore.Answer {
	return fabriccore.Answer{Phase: phase, Read: []fabriccore.Field{field}}
}
