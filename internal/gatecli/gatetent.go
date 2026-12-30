// gatetent.go decides which tier runs of a gate call run in a tent, and with what environment.
// It also words the refusal of a run that got none.

package gatecli

import (
	"fmt"
	"os"
	"slices"

	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/tentconfig"
	"github.com/Knatte18/loomyard/internal/tentrun"
)

// gateTents says where the commands of a call run on this machine; its zero value runs them all outside a tent.
type gateTents struct {
	// tent is the tent of the call's runs, nil while the hub's gate switch is off.
	tent *tentrun.Tent
	// outside names the tiers that run outside it.
	outside []string
}

// loadGateTents reads where the commands of a call at location run.
// plainRoot is the root of the plain git worktree the call runs in, empty for any other call.
func loadGateTents(location *lymcwd.Location, inHub bool, plainRoot string) (gateTents, error) {
	if !inHub {
		return gateTents{}, nil
	}
	var also []string
	if plainRoot != "" {
		also = append(also, plainRoot)
	}
	tent, err := hubgeom.GateTent(location, also...)
	if err != nil || tent == nil {
		return gateTents{}, err
	}
	switches, err := tentconfig.LoadConfig(fabricengine.ConfigDirs(location))
	return gateTents{tent: tent, outside: switches.OutsideTiers}, err
}

// of returns the tent of a run of tier number, its build included, and nil when the run is outside.
func (t gateTents) of(number int) *tentrun.Tent {
	if slices.Contains(t.outside, tierName(number)) {
		return nil
	}
	return t.tent
}

// environ returns the environment the call's runs in the tent start from, nil for a call without a tent.
// It names no provider account and no directory for temporary files, since the tent has its own.
func (t gateTents) environ(hubEnv envconfig.Config) []string {
	if t.tent == nil {
		return nil
	}
	return append(gateEnv(t.tent.Environ(), hubEnv), runMarkerEntry(os.Getpid()))
}

// envOf returns the environment run starts from on this machine.
func (e *execution) envOf(run tierRun) []string {
	if e.request.tents.of(run.number) != nil {
		return e.tentEnv
	}
	return e.env
}

// tentRefusal returns the refusal of what, such as "the command of tier0", that never ran for want of a tent.
// err names the way forward.
func tentRefusal(what string, err error) string {
	return fmt.Sprintf("gate test: %s did not run: %v", what, err)
}

// lymBuildRefusal returns the refusal of a run whose prebuilt `lym` was not built, and whether no tent started for it.
func lymBuildRefusal(run tierRun, err error) (refusal string, tentRefused bool) {
	if tentrun.IsRefusal(err) {
		return tentRefusal("the build of lym for "+tierName(run.number), err), true
	}
	return fmt.Sprintf("gate test: cannot build lym for the tier: %v; way forward: fix the build, then re-run the same command", err), false
}

// refusedTent returns the reason of a run or build that no tent started for, and none when refused is false.
func refusedTent(refused bool) []gateslot.Unjudged {
	if !refused {
		return nil
	}
	return []gateslot.Unjudged{{Cause: gateslot.CauseTentRefused}}
}
