// untilflag.go reads the value of an --until flag, which names when something ends.

package clihelp

import (
	"fmt"
	"time"
)

// ParseUntil reads text, the value of an --until flag, as an RFC 3339 time or as a duration from now.
// The time it returns is after now.
func ParseUntil(text string, now time.Time) (time.Time, error) {
	until, err := time.Parse(time.RFC3339, text)
	if err != nil {
		wait, durationErr := time.ParseDuration(text)
		if durationErr != nil {
			return time.Time{}, fmt.Errorf("--until %q is neither an RFC 3339 time nor a duration; "+
				"way forward: pass a time such as 2026-12-16T21:00:00Z or a duration such as 90m", text)
		}
		until = now.Add(wait)
	}
	if !until.After(now) {
		return time.Time{}, fmt.Errorf("--until %s is not after now; way forward: pass a later time", until.UTC().Format(time.RFC3339))
	}
	return until, nil
}
