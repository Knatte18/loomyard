// usagehistory.go declares a hub's session history: the span of each agent session its runs finished.
// Each span is keyed by the run's recipe and profile and the session's row and role.
// It holds the history's writer and the one reader, which tells how long such a session is expected to run.

package shedrun

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/state"
)

// UsageHistoryFileName is the name of a hub's session history file.
const UsageHistoryFileName = "session-history.json"

// usageHistoryLockSuffix ends the name of the history's lock, which sits beside the never-tracked history.
const usageHistoryLockSuffix = ".lock"

// usageHistoryPerKey is how many of the newest spans the history keeps for one recipe, profile, row and role.
const usageHistoryPerKey = 10

// usageHistoryMinimum is the fewest spans of one recipe, profile, row and role that give an expected session time.
const usageHistoryMinimum = 3

// SessionSpan is one finished agent session of a run:
// the run's recipe and profile, the row that spawned the session, the session's role, and its start and end.
type SessionSpan struct {
	Recipe  string    `json:"recipe"`
	Profile string    `json:"profile"`
	Row     string    `json:"row"`
	Role    string    `json:"role"`
	Started time.Time `json:"started"`
	Ended   time.Time `json:"ended"`
}

// SessionKey names the sessions whose spans tell one another's expected time: one recipe, profile, row and role.
type SessionKey struct {
	Recipe  string
	Profile string
	Row     string
	Role    string
}

// key returns the span's SessionKey.
func (s SessionSpan) key() SessionKey {
	return SessionKey{Recipe: s.Recipe, Profile: s.Profile, Row: s.Row, Role: s.Role}
}

// usageHistory is the session history file.
type usageHistory struct {
	Sessions []SessionSpan `json:"sessions"`
}

// AppendSessionSpan adds span to the session history at path, under the history's lock.
// The history keeps only the usageHistoryPerKey newest spans of each key, by end, newest first.
// A history that does not decode is removed and the append starts a new one.
// The history is a cache a fresh machine starts without.
func AppendSessionSpan(path string, span SessionSpan) error {
	appendSpan := func() error {
		return state.UpdateJSON(path, path+usageHistoryLockSuffix, func(history usageHistory, _ bool) (usageHistory, error) {
			history.Sessions = append(history.Sessions, span)
			slices.SortStableFunc(history.Sessions, func(a, b SessionSpan) int { return cmp.Compare(b.Ended.UnixNano(), a.Ended.UnixNano()) })
			kept := map[SessionKey]int{}
			history.Sessions = slices.DeleteFunc(history.Sessions, func(held SessionSpan) bool {
				kept[held.key()]++
				return kept[held.key()] > usageHistoryPerKey
			})
			return history, nil
		})
	}
	err := appendSpan()
	if errors.Is(err, state.ErrDecode) {
		if removeErr := os.Remove(path); removeErr != nil && !os.IsNotExist(removeErr) {
			return fmt.Errorf("shedrun: remove the undecodable session history %s: %w", path, removeErr)
		}
		err = appendSpan()
	}
	if err != nil {
		return fmt.Errorf("shedrun: add a session span to the session history %s: %w", path, err)
	}
	return nil
}

// ExpectedSessionTime returns how long a session of key is expected to run.
// That is the median span of key's sessions in the history at path.
// It reports false while the history holds fewer than usageHistoryMinimum spans of key; an absent history holds none.
// A history that does not decode is an error naming it.
func ExpectedSessionTime(path string, key SessionKey) (time.Duration, bool, error) {
	history, _, err := state.ReadJSON[usageHistory](path, path+usageHistoryLockSuffix)
	if err != nil {
		return 0, false, fmt.Errorf("shedrun: read the session history %s: %w", path, err)
	}
	var spans []time.Duration
	for _, held := range history.Sessions {
		if held.key() == key {
			spans = append(spans, held.Ended.Sub(held.Started))
		}
	}
	if len(spans) < usageHistoryMinimum {
		return 0, false, nil
	}
	slices.Sort(spans)
	middle := len(spans) / 2
	if len(spans)%2 == 1 {
		return spans[middle], true, nil
	}
	return (spans[middle-1] + spans[middle]) / 2, true, nil
}
