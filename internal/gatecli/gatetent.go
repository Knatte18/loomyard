// gatetent.go decides which tier runs of a gate call run in a tent, and with what environment.
// It also words the refusal of a run that got none, and of one that may get none.

package gatecli

import (
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/Knatte18/loomyard/internal/agentname"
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
	// orchs says that the call comes from inside the tent of an orch of the hub.
	orchs bool
}

// loadGateTents reads where the commands of a call at location run.
// plainRoot is the root of the plain git worktree the call runs in, empty for any other call.
// A call from inside a tent gets an error when it is in no hub or in a worktree whose code its agent may not have run.
func loadGateTents(location *lymcwd.Location, inHub bool, plainRoot string) (gateTents, error) {
	if err := hubgeom.CheckDoorWorktree(location); err != nil {
		return gateTents{}, err
	}
	if !inHub {
		return gateTents{}, doorOutsideHubRefusal()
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
	return gateTents{tent: tent, outside: switches.OutsideTiers, orchs: hubgeom.DoorOpensHub(location.HubPath)}, err
}

// doorOutsideHubRefusal returns the refusal of a call found to be in no hub, and nil unless it is from inside a tent.
// Such a call would run with no tent, giving the code of the tent's agent all the rights of the user.
func doorOutsideHubRefusal() error {
	// The path alone does not tell: a repository moved away after the hub lookup leaves the agent's own worktree.
	if os.Getenv(agentname.DoorEnv) == "" {
		return nil
	}
	return errors.New("a call from inside a tent runs in its agent's own worktree of the hub, and this one was found to be in no hub; " +
		"way forward: run the same command again in your own worktree and not in a repository inside it")
}

// of returns the tent of a run of tier number, its build included, and nil when the run is outside.
func (t gateTents) of(number int) *tentrun.Tent {
	if slices.Contains(t.outside, tierName(number)) {
		return nil
	}
	return t.tent
}

// doorRefusal returns the refusal of a call from inside a tent whose plan runs a tier outside one, or "" for any other.
// Such a run would give the code of the tent's agent all the rights of the user.
// An orch writes no code, and the runs it starts inherit its mark, so its calls may start such a tier.
// ownScope says that the call as typed computes its own scope, and the way forward then keeps the whole call.
func (t gateTents) doorRefusal(plan []tierRun, ownScope bool) string {
	at := slices.IndexFunc(plan, func(run tierRun) bool { return slices.Contains(t.outside, tierName(run.number)) })
	if at < 0 || t.orchs || os.Getenv(agentname.DoorEnv) == "" {
		return ""
	}
	refusal := fmt.Sprintf("gate test: %s runs outside a tent, and no call from inside one may start it; "+
		"way forward: name the call's other tiers with --tier, and leave this one to the landing, which runs it after the review, or ask your parent to run it", tierName(plan[at].number))
	if ownScope {
		refusal += ". A code review's approval needs this whole call, so a reviewer names no tier: " +
			"it asks its parent to run `lym gate test` with no other words in this worktree, " +
			"and once `lym gate tests-judged` answers ok it goes on from that run's result, without running the call again"
	}
	return refusal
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
