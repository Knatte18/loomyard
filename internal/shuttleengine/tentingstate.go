// tentingstate.go resolves the tenting state the sessions of a hub start in on this machine: on, off or n/a.

package shuttleengine

import "github.com/Knatte18/loomyard/internal/tenting"

// TentingState is whether sessions start inside tenter on this machine, as the operator sees it.
type TentingState string

const (
	// TentingOn is the tenting switch on, on a kernel that enforces tenter's file grants: sessions start inside tenter.
	TentingOn TentingState = "on"
	// TentingOff is the tenting switch off, on a kernel that could enforce it: sessions start outside tenter.
	TentingOff TentingState = "off"
	// TentingNotApplicable is a kernel that cannot enforce tenter's file grants, or a host tenter does not run on.
	// Sessions and the code lym runs for them start outside tenter whatever the switch says.
	// No check start, guard or refusal of tenter's applies.
	TentingNotApplicable TentingState = "n/a"
)

// TentingState answers the state the config's tenting switch resolves to on this machine.
func (c Config) TentingState() TentingState {
	return tenterSeams{}.state(c.Tenting)
}

// state answers the tenting state the switch, on or off, resolves to under the kernel check of s.
// The kernel check is kernel, or tenting.KernelEnforces while it is nil.
func (s tenterSeams) state(on bool) TentingState {
	enforces := s.kernel
	if enforces == nil {
		enforces = tenting.KernelEnforces
	}
	switch {
	case !enforces():
		return TentingNotApplicable
	case on:
		return TentingOn
	}
	return TentingOff
}
