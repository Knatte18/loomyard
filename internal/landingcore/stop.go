// stop.go declares the ending a rule returns where the caller's call ends.

package landingcore

// StopKind is how a Stop ends the caller's call.
type StopKind int

// The kinds of a Stop.
const (
	// StopNone ends nothing: the caller goes on.
	StopNone StopKind = iota
	// StopHalt blocks the run at the calling row.
	StopHalt
	// StopStuck gives the Stuck verdict.
	StopStuck
	// StopTransient is an error a driver waits out.
	StopTransient
	// StopFail is an error.
	StopFail
)

// Stop is a rule's answer on whether the caller's call ends.
// The zero value ends nothing and names no next step.
type Stop struct {
	// Kind is how the call ends.
	Kind StopKind
	// Reason is the refusal or error text, with its way forward.
	Reason string
	// HaltKind is the name of the halt kind a StopHalt records, empty for none.
	HaltKind string
	// Next is what the caller does next when Kind is StopNone, such as the read that is due.
	Next PassStep
}
