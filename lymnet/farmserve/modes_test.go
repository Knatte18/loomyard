// modes_test.go checks which command lines name a farm server mode.

package farmserve_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestFarmModeArgs(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name   string
		args   []string
		want   []string
		wantOK bool
	}{
		{"FarmWordIsStripped", []string{"farm", "serve", "-slots", "2"}, []string{"serve", "-slots", "2"}, true},
		{"BareServeIsKept", []string{"serve", "-slots", "1", "-swapped"}, []string{"serve", "-slots", "1", "-swapped"}, true},
		{"BareProbeIsKept", []string{"--probe", "-test-root", "/x"}, []string{"--probe", "-test-root", "/x"}, true},
		{"FarmWordAlone", []string{"farm"}, []string{}, true},
		{"FarmAfterAnotherVerb", []string{"gate", "farm", "listen"}, nil, false},
		{"NoArguments", []string{}, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := farmserve.ModeArgs(tt.args)
			if ok != tt.wantOK || !slices.Equal(got, tt.want) {
				t.Errorf("ModeArgs(%q) = %q, %v; want %q, %v", tt.args, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}
