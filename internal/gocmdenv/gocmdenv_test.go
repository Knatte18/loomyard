// gocmdenv_test.go checks the entries the pin leaves in an environment.

package gocmdenv_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/gocmdenv"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestPins(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		env  []string
		want []string
	}{
		{
			name: "LocalReadOnly_ReplacesEveryToolchainEntry",
			env:  []string{"GOTOOLCHAIN=auto", "GOFLAGS=-mod=mod", "GOTOOLCHAIN=go1.99.0"},
			want: []string{"GOFLAGS=-mod=mod -mod=readonly", "GOTOOLCHAIN=local"},
		},
		{
			name: "LocalReadOnly_AddsGoFlagsWhenNoneIsSet",
			env:  []string{"PATH=/bin", "GOTOOLCHAIN=auto"},
			want: []string{"PATH=/bin", "GOFLAGS=-mod=readonly", "GOTOOLCHAIN=local"},
		},
		{
			name: "LocalReadOnly_AppendsToTheLastGoFlagsValue",
			env:  []string{"GOFLAGS=-count=1", "PATH=/bin", "GOFLAGS=-p=4  -trimpath"},
			want: []string{"PATH=/bin", "GOFLAGS=-p=4 -trimpath -mod=readonly", "GOTOOLCHAIN=local"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := slices.Clone(tt.env)
			if got := gocmdenv.LocalReadOnly(env); !slices.Equal(got, tt.want) {
				t.Errorf("LocalReadOnly(%q) = %q; want %q", tt.env, got, tt.want)
			}
			if !slices.Equal(env, tt.env) {
				t.Errorf("LocalReadOnly(%q) changed its argument to %q; want it unchanged", tt.env, env)
			}
		})
	}
}
