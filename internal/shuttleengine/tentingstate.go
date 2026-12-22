// tentingstate.go reads the tenting switch, which is off or on.
// It resolves the tenting state the sessions of a hub start in on this machine: on, off or n/a.

package shuttleengine

import (
	"fmt"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/tenting"
)

// TentingSwitch is the value of the shuttle config's tenting switch.
// The config file holds it as false or true; the zero value reads as off.
type TentingSwitch string

const (
	// TentingSwitchOff starts every session outside tenter.
	TentingSwitchOff TentingSwitch = "off"
	// TentingSwitchOn starts every session inside tenter.
	TentingSwitchOn TentingSwitch = "on"
)

// retiredTentingValue is a value of the switch that a config file may still hold, though nothing writes it.
// Sessions started outside tenter under it, so it reads as off.
const retiredTentingValue = "shim"

// UnmarshalYAML reads the switch as the config file holds it: false is off and true is on.
// Every spelling yaml decodes into a bool, such as off, on, no and yes, counts as that bool.
// A retired value reads as off.
// Any other value is an error naming the two.
func (s *TentingSwitch) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		if node.Value == retiredTentingValue {
			*s = TentingSwitchOff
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
	return fmt.Errorf("%s must be true or false, got %q; way forward: set it with lym config shuttle --layer default --set %s=<value>",
		keyName(TentingKey), node.Value, TentingKey)
}

// ConfigValue returns the switch as the config file holds it: false or true.
func (s TentingSwitch) ConfigValue() string {
	if s == TentingSwitchOn {
		return "true"
	}
	return "false"
}

// TentingState is whether sessions start inside tenter on this machine.
type TentingState string

const (
	// TentingOn is the tenting switch on, on a kernel that enforces tenter's file grants: sessions start inside tenter.
	TentingOn TentingState = "on"
	// TentingOff is the tenting switch off, on a kernel that could enforce it: sessions start outside tenter.
	TentingOff TentingState = "off"
	// TentingNotApplicable is a kernel that cannot enforce tenter's file grants, or a host tenter does not run on.
	// Sessions start outside tenter, whatever the switch says.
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
	}
	return TentingOff
}
