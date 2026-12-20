// cadencerules.go holds the pure once-per-episode and cadence rules of notices, reminders and report flushes.
// It also holds the choice of the kept pairs a start's notice lists.

package dobbyengine

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// apiErrorDue decides what a sight of the api-error episode key does.
// memory is the notice memory, and statusTime is the child status's modification time.
// notice reports whether the orch is noticed now, and revive whether the stalled session is revived.
// next is the memory to keep.
// An episode already revived is noticed.
// A new one is revived and counted, and is noticed from the apiErrorReviveStreak-th revive in a row on;
// a status written since the last revive starts the count again.
func apiErrorDue(memory RunNoticeState, key string, statusTime time.Time) (next RunNoticeState, notice, revive bool) {
	if memory.APIReviveKey == key {
		return memory, true, false
	}
	if statusTime.After(memory.APIReviveStatusTime) {
		memory.APIRevives = 0
	}
	memory.APIReviveKey, memory.APIReviveStatusTime = key, statusTime
	memory.APIRevives++
	return memory, memory.APIRevives >= apiErrorReviveStreak, true
}

// waitCheckDue reports whether the waits are checked at now, given the last check; a zero last means none was made.
func waitCheckDue(now, last time.Time) bool {
	return last.IsZero() || now.Sub(last) >= waitCheckInterval
}

// waitRemindersDue returns, sorted, the slugs whose wait gets a reminder at now.
// A wait shorter than interval gets none, and neither does one whose last reminder in last is less than interval old.
func waitRemindersDue(now time.Time, interval time.Duration, waits map[string]OperatorWaitState, last map[string]time.Time) []string {
	var due []string
	for _, slug := range slices.Sorted(maps.Keys(waits)) {
		reminded, found := last[slug]
		if now.Sub(waits[slug].Since) < interval || (found && now.Sub(reminded) < interval) {
			continue
		}
		due = append(due, slug)
	}
	return due
}

// knockOffRemindersDue returns the keys of the knock-offs in posts due a reminder at now, in slug order.
// A knock-off is not due when it, or its last reminder in last, is less than interval old.
func knockOffRemindersDue(now time.Time, interval time.Duration, posts map[string][]openKnockOff, last map[string]time.Time) []string {
	var due []string
	for _, slug := range slices.Sorted(maps.Keys(posts)) {
		for _, post := range posts[slug] {
			key := postReminderKey(slug, post)
			reminded, found := last[key]
			if now.Sub(post.at) < interval || (found && now.Sub(reminded) < interval) {
				continue
			}
			due = append(due, key)
		}
	}
	return due
}

// reportDue reports whether a report flush is due at now: minutes have passed since the mark's last flush.
func reportDue(now time.Time, mark ReportMark, minutes int) bool {
	return now.Sub(mark.Flushed) >= time.Duration(minutes)*time.Minute
}

// advanceReportMark returns mark after a flush at now that sent the events listed.
// It drops each reported id that held, the ids the event record still holds, lacks, and adds the listed ones.
func advanceReportMark(mark ReportMark, listed []string, held map[string]bool, now time.Time) ReportMark {
	mark.Reported = slices.DeleteFunc(mark.Reported, func(id string) bool { return !held[id] })
	mark.Reported = append(mark.Reported, listed...)
	mark.Flushed = now
	return mark
}

// batchedClass reports whether the comma-separated list batched names class.
func batchedClass(class, batched string) bool {
	return slices.Contains(splitCommaList(batched), class)
}

// keptPairsNotice returns worktree's dobby line naming each of runs whose cancel kept a pair that still stands.
// It returns "" when there is none.
func keptPairsNotice(worktree string, runs []RunView) string {
	var items []string
	for _, run := range runs {
		if !keptPair(run) {
			continue
		}
		item := run.Slug
		if !run.KeptSince.IsZero() {
			item += " (kept since " + run.KeptSince.UTC().Format(time.RFC3339) + ")"
		}
		items = append(items, item)
	}
	if len(items) == 0 {
		return ""
	}
	return fmt.Sprintf("%s: kept pairs stand: %s; way forward: `lym fabric remove <slug>` removes each pair no longer needed",
		worktree, strings.Join(items, ", "))
}
