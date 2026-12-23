// userstep.go holds the operator step: the built-in user note type, one step only the operator can take.

package boardengine

import (
	"fmt"
	"slices"
)

// UserType is the built-in type label of an operator step:
// a note naming one step only the operator can take, such as joining a machine as a peer or running a trial by hand.
// It never runs and is never made a task; an entry waits on it through depends_on, and closing it done ends the wait.
// Every board's vocabulary carries it, whatever board.yaml lists, and its handle letter is U.
const UserType = "user"

// userTypeDescription is the description of the built-in user type label when board.yaml does not list it.
const userTypeDescription = "a step only the operator can take, such as joining a machine as a peer or running a trial by hand; closing it done ends every wait on it"

// withUserType returns types followed by the built-in user type label, unless board.yaml already lists it.
func withUserType(types []Label) []Label {
	if slices.ContainsFunc(types, func(l Label) bool { return l.Name == UserType }) {
		return types
	}
	return append(slices.Clone(types), Label{Name: UserType, Description: userTypeDescription})
}

// isUserStep reports whether entry is an operator step: a note carrying the user type label.
func isUserStep(entry Task) bool {
	return entry.Kind == KindNote && slices.Contains(entry.Labels, UserType)
}

// checkUserLabel refuses a task or a project that carries the user type label.
// An operator step never runs, so it stays a note until it is closed.
func checkUserLabel(t Task) error {
	if t.Kind == KindNote || !slices.Contains(t.Labels, UserType) {
		return nil
	}
	return fmt.Errorf("%s %q carries the %s type label, and an operator step never runs, so it stays a note: drop the label, or close the note done with `lym board set-status` once the step is taken", t.Kind, t.Slug, UserType)
}
