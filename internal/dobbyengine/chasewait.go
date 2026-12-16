// chasewait.go keeps the waits the orch sets on chases, each keeping one stall of a run quiet until a stated time.
// The orch's verb writes them into the run's entry of the dobby's state record, and the stall chase reads them.

package dobbyengine

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

// ChaseWait is the orch's answer to a chase: a wait that keeps one stall of the run quiet until a stated time.
type ChaseWait struct {
	// Key is the key of the stall the wait keeps quiet, as its chase line names it.
	Key string `json:"key"`
	// Until is when the wait ends; a stall that still stands then is chased again on the next probe tick.
	Until time.Time `json:"until"`
}

// ErrNoChasedStall matches a wait refused because the state record keeps no chased stall of the run by that key.
var ErrNoChasedStall = errors.New("no chased stall of the run by that key")

// RecordChaseWait records in the state record at path an orch's wait on the chased stall key of the run slug.
// The wait lasts until until.
// It replaces a wait already recorded on that stall, and drops each wait of the run that ended by now.
// It writes nothing and returns an error matching ErrNoChasedStall when the record keeps no chased stall key of slug.
// The waits are a field of their own in the run's entry,
// so the dobby's writes of its knock-off memory leave them standing.
func RecordChaseWait(path, slug, key string, until, now time.Time) error {
	return UpdateState(path, func(s *State) error {
		run, found := s.Runs[slug]
		chased := func(stall StallState) bool { return stall.Key == key && !stall.ChasedAt.IsZero() }
		if !found || !slices.ContainsFunc(run.KnockOff.Stalls, chased) {
			return fmt.Errorf("%w: %s %s", ErrNoChasedStall, slug, key)
		}
		run.ChaseWaits = slices.DeleteFunc(run.ChaseWaits, func(wait ChaseWait) bool { return wait.Key == key || !wait.Until.After(now) })
		run.ChaseWaits = append(run.ChaseWaits, ChaseWait{Key: key, Until: until})
		s.Runs[slug] = run
		return nil
	})
}

// chaseWaitStands reports whether a wait of waits keeps the stall key quiet at now.
func chaseWaitStands(waits []ChaseWait, key string, now time.Time) bool {
	return slices.ContainsFunc(waits, func(wait ChaseWait) bool { return wait.Key == key && wait.Until.After(now) })
}
