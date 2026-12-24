// runstamp.go hands out the stamps that name the run records one process writes, so no two of them share a name.

package gatecli

import (
	"sync"
	"time"
)

// stampSequence hands out run record stamps, each at least a second past the one before,
// since a record's name has whole-second resolution.
type stampSequence struct {
	mu   sync.Mutex
	last time.Time
}

// runRecordStamps stamps every run record this process writes, across all its calls.
var runRecordStamps stampSequence

// next returns now, or a second past the previous stamp when now is not later than that.
func (s *stampSequence) next(now time.Time) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !now.After(s.last.Add(time.Second)) {
		now = s.last.Add(time.Second)
	}
	s.last = now
	return now
}
