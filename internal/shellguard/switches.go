// switches.go holds the rule of each switch: which runs install the rows hanging on it and which announce them.
// It also holds the output by which a hook denies a call.

package shellguard

import "fmt"

// SwitchInputs are the inputs of one run that its switches read.
// The zero value is an autonomous run whose config allows Python and whose launch spec sets nothing.
type SwitchInputs struct {
	// Interactive is set for a session an operator types into.
	Interactive bool
	// DenyPython is the shuttle config's `deny_python` as it stands at launch.
	DenyPython bool
	// DenyPublish is the launch spec's `DenyPublish`.
	DenyPublish bool
	// ReadOnly is the launch spec's `ReadOnly`.
	ReadOnly bool
	// AllowRawTmux is the launch spec's `AllowRawTmux`.
	AllowRawTmux bool
	// AllowPush is the launch spec's `AllowPush`.
	AllowPush bool
	// ForkTarget is set when the launch spec's `ForkTargetDir` names a worktree.
	// An engine whose hook payload does not mark the call of a fork leaves it unset.
	ForkTarget bool
}

// Installed reports whether a run with the given inputs installs the rows hanging on sw.
// Every run installs the python row, since its hook asks for the config on each matching call.
func (sw Switch) Installed(in SwitchInputs) bool {
	return sw == SwitchDenyPython || sw.Announced(in)
}

// Announced reports whether the system prompt of a run with the given inputs announces the rows hanging on sw.
func (sw Switch) Announced(in SwitchInputs) bool {
	switch sw {
	case SwitchNone:
		return true
	case SwitchDenyPython:
		return in.DenyPython
	case SwitchDenyPublish:
		return in.DenyPublish
	case SwitchDenyPush:
		return !in.AllowPush
	case SwitchReadOnly:
		return in.ReadOnly
	case SwitchDenyRawTmux:
		return !in.AllowRawTmux
	case SwitchDenyForeignScripts:
		return !in.Interactive
	case SwitchForkTarget:
		return in.ForkTarget
	}
	panic(fmt.Sprintf("shellguard: switch %q has no rule, so its rows would stay uninstalled and unannounced", string(sw)))
}

// DenyOutput returns the PreToolUse hook output that denies a call, with steer as the reason shown to the agent.
// steer must hold no quote, backslash or line break, since the output is a shell-quoted JSON constant.
func DenyOutput(steer string) string {
	return `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"` + steer + `"}}`
}
