// riskbudget_test.go covers the refusals and the hard cap's way forward of a risk level's Code-Review settings.

package loomcore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRiskBudgetRefusals(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name       string
		profile    string
		soft, hard int
		want       string
	}{
		{"AHardCapAboveTheBudgetPasses", "wide", 1, 2, ""},
		{"AHardCapEqualToTheBudgetPasses", "wide", 2, 2, ""},
		{"AnUnknownProfileIsRefusedNamingTheKnownOnes", "nosuch", 1, 2, `config key "gate.risk.high_profile" names unknown run profile "nosuch" (known: speed, wide); way forward: name a known profile in it, or set it to "", with "lym config gate" from the hub's prime worktree`},
		{"AHardCapBelowTheBudgetIsRefusedNamingTheBlockAndBothCaps", "wide", 5, 3, `config key profiles.odd.darn: leaves the Code-Review hard cap 3 below its budget 5; way forward: set both caps in that block with "lym config profiles" from the hub's prime worktree, then re-run the verb`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := loomcore.UnknownRiskProfile("gate.risk.high_profile", tt.profile, []string{"speed", "wide"})
			if err == nil {
				err = loomcore.RiskCapsRefusal("profiles.odd.darn", tt.soft, tt.hard)
			}
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != tt.want {
				t.Errorf("refusal of profile %q with budget %d and hard cap %d = %q; want %q", tt.profile, tt.soft, tt.hard, got, tt.want)
			}
		})
	}
}

func TestRiskHardCapRaise(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	if got := loomcore.RiskHardCapRaise("wide", "darn", "loom.code.hard_max_bounces", "gate.risk.high_profile", 0); got != "" {
		t.Errorf("RiskHardCapRaise() of a block setting no hard cap = %q; want none", got)
	}
	want := `run "lym config profiles --set wide.darn.loom.code.hard_max_bounces=<n>" from the hub's prime worktree, since the run profile gate.risk.high_profile names sets the cap`
	if got := loomcore.RiskHardCapRaise("wide", "darn", "loom.code.hard_max_bounces", "gate.risk.high_profile", 2); got != want {
		t.Errorf("RiskHardCapRaise() of a block setting the hard cap = %q; want %q", got, want)
	}
}
