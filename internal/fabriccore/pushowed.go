// pushowed.go holds the rule of when a failed push is owed, one a caller retries until it lands.

package fabriccore

import (
	"slices"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// IsPushOwed reports whether a failed push is owed, so its caller retries it until it lands.
// A push is owed when its push lock stayed busy past the wait or a takeover pass of it is owed.
// Otherwise it is owed when it carries at least one recorded failure and every class of them is an owed class.
// classes holds the class of each recorded failure the push carries.
func IsPushOwed(lockBusy, takeoverOwed bool, classes []fabriclayout.PushFailureClass) bool {
	if lockBusy || takeoverOwed {
		return true
	}
	return len(classes) > 0 && !slices.ContainsFunc(classes, func(class fabriclayout.PushFailureClass) bool {
		return !IsOwedClass(class)
	})
}
