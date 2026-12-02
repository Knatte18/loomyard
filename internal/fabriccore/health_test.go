// health_test.go tests the pair health verdict and the junction health verdict.
// It also tests the sync status line and the scan-failure entry.

package fabriccore_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func healthyJunction(name string) fabriccore.JunctionFacts {
	return fabriccore.JunctionFacts{
		Name: name, LinkPresent: true, IsLink: true, ResolvedLink: "/weft/" + name, ResolvedTarget: "/weft/" + name,
	}
}

func TestJudgePairHealth(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	readErr := errors.New("read failed")
	tests := []struct {
		name         string
		warp, weft   string
		configErr    error
		names        []string
		junctions    map[string]fabriccore.JunctionFacts
		wantReadErr  bool
		want         fabriclayout.HealthReason
		wantReadOnly []string
	}{
		{
			name: "InSyncIsTheZeroVerdict",
			warp: "feat", weft: "feat-weft",
			names:     []string{"_lym", "_extra"},
			junctions: map[string]fabriccore.JunctionFacts{"_lym": healthyJunction("_lym"), "_extra": healthyJunction("_extra")},
		},
		{
			name: "NoWiredNamesIsInSync",
			warp: "feat", weft: "feat-weft",
		},
		{
			name: "WeftOnAnotherBranchIsABranchMismatch",
			warp: "off-branch", weft: "main-weft",
			names: []string{"_lym"},
			want: fabriclayout.HealthReason{
				Cause:  fabriclayout.CauseBranchMismatch,
				Detail: "fabric out of sync: on off-branch (want off-branch-weft)",
			},
		},
		{
			name: "WeftOnTheWarpBranchItselfIsABranchMismatch",
			warp: "feat", weft: "feat",
			want: fabriclayout.HealthReason{
				Cause:  fabriclayout.CauseBranchMismatch,
				Detail: "fabric out of sync: on feat (want feat-weft)",
			},
		},
		{
			name: "ConfigLoadFailureIsAVerdictNotAnError",
			warp: "feat", weft: "feat-weft",
			configErr: errors.New("bad yaml"),
			names:     []string{"_lym"},
			want: fabriclayout.HealthReason{
				Cause:  fabriclayout.CauseConfigLoadFailed,
				Detail: "junction check unavailable: cannot load fabric.yaml: bad yaml",
			},
		},
		{
			name: "BranchMismatchComesBeforeConfigLoadFailure",
			warp: "feat", weft: "other",
			configErr: errors.New("bad yaml"),
			want: fabriclayout.HealthReason{
				Cause:  fabriclayout.CauseBranchMismatch,
				Detail: "fabric out of sync: on feat (want feat-weft)",
			},
		},
		{
			name: "AbsentLinkIsMissing",
			warp: "feat", weft: "feat-weft",
			names:     []string{"_lym"},
			junctions: map[string]fabriccore.JunctionFacts{"_lym": {Name: "_lym"}},
			want:      fabriclayout.HealthReason{Cause: fabriclayout.CauseJunctionMissing, Detail: "_lym junction missing"},
		},
		{
			name: "RealDirectoryIsNotAJunction",
			warp: "feat", weft: "feat-weft",
			names:     []string{"_lym"},
			junctions: map[string]fabriccore.JunctionFacts{"_lym": {Name: "_lym", LinkPresent: true}},
			want:      fabriclayout.HealthReason{Cause: fabriclayout.CauseNotAJunction, Detail: "_lym is not a junction"},
		},
		{
			name: "LinkToAnotherDirectoryPointsElsewhere",
			warp: "feat", weft: "feat-weft",
			names: []string{"_lym"},
			junctions: map[string]fabriccore.JunctionFacts{
				"_lym": {Name: "_lym", LinkPresent: true, IsLink: true, ResolvedLink: "/elsewhere", ResolvedTarget: "/weft/_lym"},
			},
			want: fabriclayout.HealthReason{
				Cause:  fabriclayout.CauseJunctionPointsElsewhere,
				Detail: "_lym junction points elsewhere",
			},
		},
		{
			name: "FirstUnhealthyJunctionIsTheVerdict",
			warp: "feat", weft: "feat-weft",
			names: []string{"_lym", "_extra", "_other"},
			junctions: map[string]fabriccore.JunctionFacts{
				"_lym":   healthyJunction("_lym"),
				"_extra": {Name: "_extra"},
				"_other": {Name: "_other", LinkPresent: true},
			},
			want:         fabriclayout.HealthReason{Cause: fabriclayout.CauseJunctionMissing, Detail: "_extra junction missing"},
			wantReadOnly: []string{"_lym", "_extra"},
		},
		{
			name: "AReadErrorBeforeAnUnhealthyJunctionIsAnError",
			warp: "feat", weft: "feat-weft",
			names:       []string{"_broken"},
			wantReadErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var read []string
			readJunction := func(name string) (fabriccore.JunctionFacts, error) {
				read = append(read, name)
				if tt.wantReadErr {
					return fabriccore.JunctionFacts{}, readErr
				}
				return tt.junctions[name], nil
			}

			got, err := fabriccore.JudgePairHealth(tt.warp, tt.weft, tt.configErr, tt.names, readJunction)
			if tt.wantReadErr {
				if !errors.Is(err, readErr) {
					t.Fatalf("JudgePairHealth error = %v; want %v", err, readErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("JudgePairHealth: %v", err)
			}
			if got != tt.want {
				t.Errorf("JudgePairHealth = %+v; want %+v", got, tt.want)
			}
			if tt.wantReadOnly != nil && !slices.Equal(read, tt.wantReadOnly) {
				t.Errorf("JudgePairHealth read junctions %v; want only %v", read, tt.wantReadOnly)
			}
		})
	}
}

func TestJudgeJunctionsHealth(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	missing := func(name string) (fabriccore.JunctionFacts, error) {
		return fabriccore.JunctionFacts{Name: name}, nil
	}
	got, err := fabriccore.JudgeJunctionsHealth(nil, []string{"_extra"}, missing)
	if err != nil {
		t.Fatalf("JudgeJunctionsHealth: %v", err)
	}
	want := fabriclayout.HealthReason{Cause: fabriclayout.CauseJunctionMissing, Detail: "_extra junction missing"}
	if got != want {
		t.Errorf("JudgeJunctionsHealth = %+v; want %+v", got, want)
	}

	got, err = fabriccore.JudgeJunctionsHealth(errors.New("bad yaml"), nil, missing)
	if err != nil {
		t.Fatalf("JudgeJunctionsHealth: %v", err)
	}
	if got.Cause != fabriclayout.CauseConfigLoadFailed {
		t.Errorf("JudgeJunctionsHealth cause = %q; want %q", got.Cause, fabriclayout.CauseConfigLoadFailed)
	}

	t.Run("WarpVerdict", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name        string
			configErr   error
			junction    fabriccore.JunctionFacts
			readErr     error
			wantHealthy bool
			wantReason  string
		}{
			{"HealthyJunctions", nil, healthyJunction("_lym"), nil, true, ""},
			{"UnhealthyJunctionIsNamedAsWarp", nil, fabriccore.JunctionFacts{Name: "_lym"}, nil, false, "warp _lym junction missing"},
			{"ConfigLoadFailureIsNamedAsWarp", errors.New("bad yaml"), healthyJunction("_lym"), nil, false, "warp junction check unavailable: cannot load fabric.yaml: bad yaml"},
			{"UnreadJunctionIsUnhealthyWithTheFailure", nil, fabriccore.JunctionFacts{}, errors.New("check warp junction: denied"), false, "check warp junction: denied"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				read := func(string) (fabriccore.JunctionFacts, error) { return tt.junction, tt.readErr }
				healthy, reason := fabriccore.JudgeWarpJunctions(tt.configErr, []string{"_lym"}, read)
				if healthy != tt.wantHealthy || reason != tt.wantReason {
					t.Errorf("JudgeWarpJunctions() = (%v, %q); want (%v, %q)", healthy, reason, tt.wantHealthy, tt.wantReason)
				}
			})
		}
	})
}

func TestJudgePairSync(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name            string
		warp, weft      string
		junctionHealthy bool
		junctionReason  string
		wantInSync      bool
		wantDrift       string
	}{
		{"PairedBranchesAndHealthyJunctionsAreInSync", "feat", "feat-weft", true, "", true, ""},
		{
			"WeftOnAnotherBranchDrifts", "feat", "other", true, "",
			false, "warp on feat, weft on other (want feat-weft)",
		},
		{
			"UnhealthyJunctionDriftsWithItsReason", "feat", "feat-weft", false, "_extra junction points elsewhere",
			false, "_extra junction points elsewhere",
		},
		{
			"BranchMismatchHidesAnUnhealthyJunction", "feat", "other", false, "_extra junction missing",
			false, "warp on feat, weft on other (want feat-weft)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			inSync, drift := fabriccore.JudgePairSync(tt.warp, tt.weft, tt.junctionHealthy, tt.junctionReason)
			if inSync != tt.wantInSync || drift != tt.wantDrift {
				t.Errorf("JudgePairSync(%s, %s, %v, %q) = (%v, %q); want (%v, %q)",
					tt.warp, tt.weft, tt.junctionHealthy, tt.junctionReason, inSync, drift, tt.wantInSync, tt.wantDrift)
			}
		})
	}
}

func TestScanFailurePollution(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	got := fabriccore.ScanFailurePollution(errors.New("index corrupt"))
	want := fabriclayout.PollutionEntry{Path: "<scan error: index corrupt>"}
	if got != want {
		t.Errorf("ScanFailurePollution = %+v; want %+v", got, want)
	}
}
