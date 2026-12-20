// wayforward_test.go tests the rendering of a way-forward clause.

package webstercore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/webstercore"
)

func TestWayForwardSteps(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name  string
		steps []string
		want  string
	}{
		{"NoStep", nil, ""},
		{"OneStep", []string{"a"}, "way forward: a"},
		{"ThreeSteps", []string{"a", "b", "c"}, "way forward: 1) a; 2) b; 3) c"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := webstercore.WayForwardSteps(tt.steps...); got != tt.want {
				t.Errorf("WayForwardSteps(%v) = %q; want %q", tt.steps, got, tt.want)
			}
		})
	}
}
