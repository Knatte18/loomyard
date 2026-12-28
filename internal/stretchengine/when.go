// when.go reads the time flags that name a stretch.

package stretchengine

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/reportengine"
)

// ParseWhen reads text, the value of flag, as an RFC 3339 time or as a positive duration back from now.
func ParseWhen(flag, text string, now time.Time) (time.Time, error) {
	if parsed, err := time.Parse(time.RFC3339, text); err == nil {
		return parsed.UTC(), nil
	}
	if span, err := time.ParseDuration(text); err == nil && span > 0 {
		return now.Add(-span), nil
	}
	return time.Time{}, fmt.Errorf("%s %q is neither an RFC 3339 time nor a duration back from now: expected a time such as 2026-12-03T08:00:00Z or a duration such as 8h", flag, text)
}

// ParseSpan reads the --since and --until flags as a stretch that has ended, in whole seconds.
// An empty until is now.
func ParseSpan(since, until string, now time.Time) (reportengine.Interval, error) {
	if since == "" {
		return reportengine.Interval{}, fmt.Errorf("--since is needed: give the time the stretch opens, such as 2026-12-03T08:00:00Z, or a duration back from now, such as 8h")
	}
	from, err := ParseWhen("--since", since, now)
	if err != nil {
		return reportengine.Interval{}, err
	}
	to := now
	if until != "" {
		if to, err = ParseWhen("--until", until, now); err != nil {
			return reportengine.Interval{}, err
		}
	}
	span := reportengine.Interval{From: from.UTC().Truncate(time.Second), To: to.UTC().Truncate(time.Second)}
	if to.After(now) {
		return reportengine.Interval{}, fmt.Errorf("--until %s is after now: a stretch has ended, so give an earlier time or leave the flag out", span.To.Format(time.RFC3339))
	}
	if !span.From.Before(span.To) {
		return reportengine.Interval{}, fmt.Errorf("the stretch opens at %s and ends at %s: give a --since before --until", span.From.Format(time.RFC3339), span.To.Format(time.RFC3339))
	}
	return span, nil
}
