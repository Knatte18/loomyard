// health_test.go tests the pair health verdict, the sync status line and the scan-failure entry.

package fabriccore_test

import (
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestJudgePairHealth(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	readErr := errors.New("read failed")
	healthy := fabriccore.JunctionFacts{LinkPresent: true, IsLink: true, ResolvedLink: "/weft/_lym", ResolvedTarget: "/weft/_lym"}
	elsewhere := healthy
	elsewhere.ResolvedLink = "/elsewhere"
	tests := []struct {
		name       string
		warp, weft string
		configErr  error
		junction   fabriccore.JunctionFacts
		readErr    error
		want       fabriclayout.HealthCause
		wantBranch string
	}{
		{"InSync", "feat", "feat-weft", nil, healthy, nil, "", ""},
		{"WeftOnAnotherBranch", "feat", "other", nil, healthy, nil, fabriclayout.CauseBranchMismatch, ""},
		{"WarpDetached", "HEAD", "feat-weft", nil, healthy, nil, fabriclayout.CauseCodeDetached, "feat"},
		{"BothDetached", "HEAD", "HEAD", nil, healthy, nil, fabriclayout.CauseCodeDetached, ""},
		{"ConfigLoadFailure", "feat", "feat-weft", errors.New("bad yaml"), healthy, nil, fabriclayout.CauseConfigLoadFailed, ""},
		{"AbsentLink", "feat", "feat-weft", nil, fabriccore.JunctionFacts{}, nil, fabriclayout.CauseJunctionMissing, ""},
		{"RealDirectory", "feat", "feat-weft", nil, fabriccore.JunctionFacts{LinkPresent: true}, nil, fabriclayout.CauseNotAJunction, ""},
		{"LinkToAnotherDirectory", "feat", "feat-weft", nil, elsewhere, nil, fabriclayout.CauseJunctionPointsElsewhere, ""},
		{"UnreadJunctionIsAnError", "feat", "feat-weft", nil, healthy, readErr, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			readJunction := func(string) (fabriccore.JunctionFacts, error) { return tt.junction, tt.readErr }
			got, err := fabriccore.JudgePairHealth(tt.warp, tt.weft, tt.configErr, []string{"_lym"}, readJunction)
			if !errors.Is(err, tt.readErr) || got.Cause != tt.want || got.CodeBranch != tt.wantBranch {
				t.Errorf("JudgePairHealth() = %+v, %v; want cause %q, code branch %q, error %v", got, err, tt.want, tt.wantBranch, tt.readErr)
			}
		})
	}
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
