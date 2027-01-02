// recurinterval.go reads the interval a chore's recur field may hold in place of a period's name.
// It names the filings of such a chore and finds the open task one waits for.

package boardengine

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// RecurCheckInterval is the shortest gap between two checks of what the board's chores owe.
const RecurCheckInterval = time.Minute

// recurForms names every value recur takes, for a refusal.
const recurForms = `daily, weekly, monthly or an interval such as "30m", "2h" or "36h"`

// recurIntervalKeyPrefix begins the key of every filing of an interval, which keeps it apart from every period's key.
const recurIntervalKeyPrefix = "t"

// recurIntervalKeyLength is the length of the longest key of an interval's filing.
// The key of every time up to the year 4453 fits it.
const recurIntervalKeyLength = len(recurIntervalKeyPrefix) + 7

// parseRecurInterval reads a recur value as an interval above zero, and reports whether it is one.
func parseRecurInterval(recur string) (time.Duration, bool) {
	interval, err := time.ParseDuration(recur)
	return interval, err == nil && interval > 0
}

// recurIntervalText returns interval in the form recur stores, such as `1h30m` or `36h`.
func recurIntervalText(interval time.Duration) string {
	text := interval.String()
	if strings.HasSuffix(text, "m0s") {
		text = strings.TrimSuffix(text, "0s")
	}
	if strings.HasSuffix(text, "h0m") {
		text = strings.TrimSuffix(text, "0m")
	}
	return text
}

// recurIntervalKey returns the key of an interval's filing at the time at, in slug characters.
// Two filings a second or more apart have keys of their own.
func recurIntervalKey(at time.Time) string {
	return recurIntervalKeyPrefix + strconv.FormatInt(at.Unix(), 36)
}

// openTaskOf returns the slug of the newest entry the chore named chore filed, and reports whether it is still open.
func (g Goals) openTaskOf(chore string) (string, bool) {
	var newest Task
	for _, entry := range g.bySlug {
		if entry.Chore == chore && entry.ID > newest.ID {
			newest = entry
		}
	}
	return newest.Slug, newest.Slug != "" && !isClosed(newest)
}

// ShortIntervalNotice says how often a chore really acts when its interval is shorter than the gap between two checks.
// fields is the payload that writes the entry, and one that sets no such interval returns "".
func ShortIntervalNotice(fields map[string]any) string {
	recur, _ := fields[recurKey].(string)
	interval, reads := parseRecurInterval(recur)
	if !reads || interval >= RecurCheckInterval {
		return ""
	}
	return fmt.Sprintf("the %s %s of %v is shorter than the gap between two of the dobby's checks, so the chore acts at most once every %s",
		recurKey, recurIntervalText(interval), fields["slug"], recurIntervalText(RecurCheckInterval))
}
