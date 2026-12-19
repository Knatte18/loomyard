// limitrule_test.go tables the usage-limit choice: whether the account switch is asked and what the run does then.

package shuttleengine

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLimitRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	asked := limitFacts{switcher: true, limited: true}
	answered := func(edit func(*limitFacts)) limitFacts {
		f := asked
		edit(&f)
		return f
	}
	tests := []struct {
		name     string
		facts    limitFacts
		wantAsks bool
		// wantAction is checked only for a turn end the switch is asked about.
		wantAction limitAction
	}{
		{name: "NoSwitcher", facts: limitFacts{limited: true}},
		{name: "NoReaderWhereNeeded", facts: answered(func(f *limitFacts) { f.needsReader = true })},
		{name: "NoReaderWhereNotNeeded", facts: asked, wantAsks: true, wantAction: limitWaits},
		{name: "Covered", facts: answered(func(f *limitFacts) { f.covered = true })},
		{name: "NoLimit", facts: limitFacts{switcher: true}},
		{name: "FailedSwitch", facts: answered(func(f *limitFacts) { f.switchFailed, f.relaunch = true, true }), wantAsks: true, wantAction: limitUnhandled},
		{name: "Relaunch", facts: answered(func(f *limitFacts) { f.relaunch = true }), wantAsks: true, wantAction: limitSwitched},
		{name: "RelaunchDeclined", facts: answered(func(f *limitFacts) { f.relaunch, f.declined = true, true }), wantAsks: true, wantAction: limitUnhandled},
		{name: "SwitchMovedNothing", facts: answered(func(f *limitFacts) { f.needsReader, f.reader = true, true }), wantAsks: true, wantAction: limitWaits},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			asks := limitAsksSwitch(tt.facts)
			if asks != tt.wantAsks {
				t.Fatalf("limitAsksSwitch(%+v) = %t; want %t", tt.facts, asks, tt.wantAsks)
			}
			if !asks {
				return
			}
			if got := limitActionOf(tt.facts); got != tt.wantAction {
				t.Errorf("limitActionOf(%+v) = %d; want %d", tt.facts, got, tt.wantAction)
			}
		})
	}
}
