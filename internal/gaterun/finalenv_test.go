// finalenv_test.go pins how an attempt's final override set rewrites an environment.

package gaterun_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFinalEnvApply(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		final gaterun.FinalEnv
		env   []string
		want  []string
	}{
		{
			name:  "SetReplacesEveryEntryOfItsName",
			final: gaterun.FinalEnv{Set: []string{"HOME=/run/home"}},
			env:   []string{"HOME=/a", "X=1", "HOME=/b"},
			want:  []string{"X=1", "HOME=/run/home"},
		},
		{
			name:  "UnsetRemovesTheVariable",
			final: gaterun.FinalEnv{Unset: []string{"XDG_RUNTIME_DIR"}},
			env:   []string{"XDG_RUNTIME_DIR=/run/user/1000", "X=1"},
			want:  []string{"X=1"},
		},
		{
			name:  "GoFlagsFollowTheLastGOFLAGSEntry",
			final: gaterun.FinalEnv{GoFlags: []string{"-mod=readonly"}},
			env:   []string{"GOFLAGS=-v", "X=1", "GOFLAGS=-count=1 -trimpath"},
			want:  []string{"X=1", "GOFLAGS=-count=1 -trimpath -mod=readonly"},
		},
		{
			name:  "GoFlagsStandAloneWithNoGOFLAGS",
			final: gaterun.FinalEnv{GoFlags: []string{"-mod=readonly"}},
			env:   []string{"X=1"},
			want:  []string{"X=1", "GOFLAGS=-mod=readonly"},
		},
		{
			name:  "AnEmptySetLeavesTheEnvironment",
			final: gaterun.FinalEnv{},
			env:   []string{"GOFLAGS=-v", "X=1"},
			want:  []string{"GOFLAGS=-v", "X=1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.final.Apply(tt.env); !slices.Equal(got, tt.want) {
				t.Errorf("%+v.Apply(%q) = %q; want %q", tt.final, tt.env, got, tt.want)
			}
		})
	}
}
