// refusal.go declares the refusal mark: the kind a producer boundary attaches to an error it raises as a refusal,
// so a reader of the status can tell which outside condition stopped the run without matching its message text.
// The mark imports only the standard library (Shed Producer-Seam Invariant).

package shedengine

import "errors"

// RefusalKind names the outside condition a producer refused to go on under.
// The set is closed at the constants below, and the empty kind means the failure is no marked refusal.
type RefusalKind string

const (
	// RefusalPause is a step refused because a live pause covered the run: a stop the pause caused.
	RefusalPause RefusalKind = "pause"
	// RefusalOperatorApproval is a start refused for want of an approval only the operator gives, from a terminal.
	// No re-step, newer build or agent clears it.
	RefusalOperatorApproval RefusalKind = "operator-approval"
)

// refusalError carries a refusal kind beside the error it wraps.
// Error and Unwrap pass the wrapped error through untouched,
// so the status file's error text and every errors.Is match come from the wrapped error alone.
type refusalError struct {
	kind RefusalKind
	err  error
}

func (e *refusalError) Error() string { return e.err.Error() }

func (e *refusalError) Unwrap() error { return e.err }

// MarkRefusal returns err marked with kind.
// An empty kind or a nil err returns err unchanged.
func MarkRefusal(kind RefusalKind, err error) error {
	if kind == "" || err == nil {
		return err
	}
	return &refusalError{kind: kind, err: err}
}

// RefusalOf returns the kind of the mark found anywhere in err's chain, or the empty kind when there is none.
func RefusalOf(err error) RefusalKind {
	var re *refusalError
	if errors.As(err, &re) {
		return re.kind
	}
	return ""
}
