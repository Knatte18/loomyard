// tentingstate.go reads the tenting switch, which is off, on or shim.
// It resolves the tenting state the sessions of a hub start in on this machine: on, shim, off or n/a.

package shuttleengine

import (
	"fmt"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/tenting"
)

// TentingSwitch is the value of the shuttle config's tenting switch.
// The config file holds it as false, true or the word shim; the zero value reads as off.
type TentingSwitch string

const (
	// TentingSwitchOff starts every session outside tenter, with no git shim.
	TentingSwitchOff TentingSwitch = "off"
	// TentingSwitchOn starts every session inside tenter, with lym's git shim first on its PATH.
	TentingSwitchOn TentingSwitch = "on"
	// TentingSwitchShim starts every session outside tenter with lym's git shim first on its PATH.
	// A hub runs its agents on the shim's git rules this way before it takes on tenter's file and network confinement.
	TentingSwitchShim TentingSwitch = "shim"
)

// UnmarshalYAML reads the switch as the config file holds it: false is off, true is on and the word shim is shim.
// Every spelling yaml decodes into a bool, such as off, on, no and yes, counts as that bool.
// Any other value is an error naming the three.
func (s *TentingSwitch) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		if node.Value == string(TentingSwitchShim) {
			*s = TentingSwitchShim
			return nil
		}
		var on bool
		if err := node.Decode(&on); err == nil {
			*s = TentingSwitchOff
			if on {
				*s = TentingSwitchOn
			}
			return nil
		}
	}
	return fmt.Errorf("%s must be true, false or %s, got %q; way forward: set it with lym config shuttle --layer default --set %s=<value>",
		keyName(TentingKey), TentingSwitchShim, node.Value, TentingKey)
}

// ConfigValue returns the switch as the config file holds it: false, true or shim.
func (s TentingSwitch) ConfigValue() string {
	switch s {
	case TentingSwitchOn:
		return "true"
	case TentingSwitchShim:
		return string(TentingSwitchShim)
	}
	return "false"
}

// TentingState is whether sessions start inside tenter, with the git shim alone or with neither, on this machine.
type TentingState string

const (
	// TentingOn is the tenting switch on, on a kernel that enforces tenter's file grants: sessions start inside tenter.
	TentingOn TentingState = "on"
	// TentingShim is the tenting switch at shim, on a kernel that enforces tenter's file grants.
	// Sessions start outside tenter with lym's git shim first on their PATH, and the code lym runs for them outside it.
	// The host's git that the shim's forwarded writes run through runs inside tenter, so this state needs that kernel too.
	TentingShim TentingState = "shim"
	// TentingOff is the tenting switch off, on a kernel that could enforce it: sessions start outside tenter.
	TentingOff TentingState = "off"
	// TentingNotApplicable is a kernel that cannot enforce tenter's file grants, or a host tenter does not run on.
	// Sessions and the code lym runs for them start outside tenter, with no git shim, whatever the switch says.
	// No check start, guard or refusal of tenter's applies.
	TentingNotApplicable TentingState = "n/a"
)

// TentingState answers the state the config's tenting switch resolves to on this machine.
func (c Config) TentingState() TentingState {
	return tenterSeams{}.state(c.Tenting)
}

// state answers the tenting state the switch's value resolves to under the kernel check of s.
// The kernel check is kernel, or tenting.KernelEnforces while it is nil.
func (s tenterSeams) state(value TentingSwitch) TentingState {
	enforces := s.kernel
	if enforces == nil {
		enforces = tenting.KernelEnforces
	}
	switch {
	case !enforces():
		return TentingNotApplicable
	case value == TentingSwitchOn:
		return TentingOn
	case value == TentingSwitchShim:
		return TentingShim
	}
	return TentingOff
}
