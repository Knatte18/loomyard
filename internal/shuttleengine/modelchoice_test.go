// modelchoice_test.go verifies that a model spec, resolved or as text, maps onto the neutral choice.

package shuttleengine

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestNewModelChoice(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		resolved modelspec.Resolved
		want     ModelChoice
	}{
		{
			name:     "BothParamsMap",
			resolved: modelspec.Resolved{Engine: "claude", Model: "opus", Params: map[string]string{"effort": "high", "version": "5"}},
			want:     ModelChoice{Engine: "claude", Model: "opus", Effort: "high", Version: "5"},
		},
		{
			name:     "EmptyParamsLeaveEffortAndVersionEmpty",
			resolved: modelspec.Resolved{Engine: "claude", Model: "opus", Params: map[string]string{}},
			want:     ModelChoice{Engine: "claude", Model: "opus"},
		},
		{
			name:     "UnrelatedParamIgnored",
			resolved: modelspec.Resolved{Engine: "claude", Model: "opus", Params: map[string]string{"other": "x"}},
			want:     ModelChoice{Engine: "claude", Model: "opus"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := NewModelChoice(tt.resolved); got != tt.want {
				t.Errorf("NewModelChoice(%+v) = %+v; want %+v", tt.resolved, got, tt.want)
			}
		})
	}

	t.Run("EscapeFormResolvesThroughEmptyRegistry", func(t *testing.T) {
		t.Parallel()
		got, err := ResolveModelChoice("claude:some-model[high]", modelspec.Registry{})
		if err != nil {
			t.Fatalf("ResolveModelChoice(escape form) error: %v", err)
		}
		if want := (ModelChoice{Engine: "claude", Model: "some-model", Effort: "high"}); got != want {
			t.Errorf("ResolveModelChoice(escape form) = %+v; want %+v", got, want)
		}
	})
}
