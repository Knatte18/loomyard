// confignotice_test.go covers which changed config keys the landing's notice names.

package landingshed

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestNamedConfigKeys(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const absent = configengine.AbsentValue
	tests := []struct {
		name        string
		module, key string
		// base is the value at the fork point and at the parent.
		base        string
		beamLanding bool
		want        bool
	}{
		{name: "AChangedKeyIsNamed", module: "beam", key: "max_runs", base: "3", beamLanding: true, want: true},
		{name: "ABeamKeyTheWorktreeOwnsIsLeftOut", module: "beam", key: "autonomy", base: "off"},
		{name: "AnAutonomyCellIsLeftOut", module: "beam", key: "autonomy_cells.queue-move@full", base: absent},
		{name: "AnAccountKeyIsLeftOutForABeam", module: "beam", key: "account", base: "A", beamLanding: true},
		{name: "AnAccountKeyIsNamedForATask", module: "beam", key: "account", base: "A", want: true},
		{name: "AKeyOnlyTheBeamAddedIsLeftOut", module: "shuttle", key: "model", base: absent, beamLanding: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			change := configengine.KeyChange{Key: tt.key, Base: tt.base, Tip: "new", Parent: tt.base}
			got := namedConfigKeys(tt.module, []configengine.KeyChange{change}, tt.beamLanding)
			if named := len(got) == 1 && got[0] == change; named != tt.want || len(got) > 1 {
				t.Errorf("namedConfigKeys(%q, %+v, %v) = %+v; want the key named: %v", tt.module, change, tt.beamLanding, got, tt.want)
			}
		})
	}
}
