// limitscache.go keeps loaded pool limits for as long as what they were loaded from stays the same.

package gateslot

import "sync"

// CachedLimits returns a function that gives the limits load returns.
// It calls load again only when digest gives another value than it gave before the kept load.
// digest names the present state of everything load reads.
// A digest or a load that fails keeps nothing, and a failed digest leaves the answer to load.
// The function is safe for concurrent use.
func CachedLimits(digest func() (string, error), load func() (Limits, error)) func() (Limits, error) {
	var mu sync.Mutex
	var kept *Limits
	var keptDigest string
	return func() (Limits, error) {
		mu.Lock()
		defer mu.Unlock()
		current, digestErr := digest()
		if digestErr == nil && kept != nil && current == keptDigest {
			return *kept, nil
		}
		kept = nil
		limits, err := load()
		if err != nil {
			return Limits{}, err
		}
		if digestErr == nil {
			kept, keptDigest = &limits, current
		}
		return limits, nil
	}
}
