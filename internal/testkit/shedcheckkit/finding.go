// finding.go declares the Finding value type and its Kind discriminator, the vocabulary Check reports its results in.

package shedcheckkit

import "fmt"

// Kind is the stable, machine-readable discriminator a caller filters or allowlists on.
type Kind string

// The finding kinds, declared in the fixed order in which Check checks and reports them.
const (
	KindBadEntry           Kind = "bad-entry"
	KindNoTerminals        Kind = "no-terminals"
	KindBadTerminal        Kind = "bad-terminal"
	KindDanglingTarget     Kind = "dangling-target"
	KindUnreachable        Kind = "unreachable"
	KindUnexpectedTerminal Kind = "unexpected-terminal"
	KindDoneCycle          Kind = "done-cycle"
	KindBlindGate          Kind = "blind-gate"
)

// Finding is one defect Check reports.
//
// Kind, Producer, and Target are the pinned contract.
// Message is human-readable prose, and its wording is not pinned.
type Finding struct {
	Kind     Kind
	Producer string
	Target   string
	Message  string
}

// String returns a single line for a test-failure message, with the Kind, Producer, Target and Message.
// Its exact format is not part of the contract.
func (f Finding) String() string {
	return fmt.Sprintf("%s: producer=%q target=%q: %s", f.Kind, f.Producer, f.Target, f.Message)
}
