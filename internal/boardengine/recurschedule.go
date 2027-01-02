// recurschedule.go decides when a chore files a task or sends its mail.
// It reads the day and clock time a chore names, and gives what it owes, when it next acts and its line.

package boardengine

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// recurAtForms names the forms recur_at takes, for a refusal.
const recurAtForms = `"HH:MM" for daily, "<weekday> HH:MM" for weekly, such as "Monday 06:00", and "<day of the month> HH:MM" for monthly, such as "15 06:00"`

// The layouts a chore's line writes a date and a clock time in.
const (
	recurDateLayout  = "2006-01-02"
	recurClockLayout = "15:04"
)

// recurTime is the day and local clock time a chore acts at within its period.
// Weekday counts for a weekly chore alone, and day, a day of the month, for a monthly one alone.
type recurTime struct {
	weekday      time.Weekday
	day          int
	hour, minute int
}

// parseRecurAt reads text as the filing time of a chore of period, and reports whether it takes that period's form.
// A weekday is an English name in any case.
func parseRecurAt(period, text string) (recurTime, bool) {
	words := strings.Fields(text)
	dayWords := 1
	if period == RecurDaily {
		dayWords = 0
	}
	if len(words) != dayWords+1 {
		return recurTime{}, false
	}
	clock, err := time.Parse(recurClockLayout, words[dayWords])
	if err != nil {
		return recurTime{}, false
	}
	at := recurTime{hour: clock.Hour(), minute: clock.Minute()}
	switch period {
	case RecurDaily:
		return at, true
	case RecurWeekly:
		for weekday := time.Sunday; weekday <= time.Saturday; weekday++ {
			if strings.EqualFold(weekday.String(), words[0]) {
				at.weekday = weekday
				return at, true
			}
		}
	case RecurMonthly:
		at.day, err = strconv.Atoi(words[0])
		return at, err == nil && at.day >= 1 && at.day <= 31
	}
	return recurTime{}, false
}

// text returns at in the form recur_at stores for period.
func (at recurTime) text(period string) string {
	clock := fmt.Sprintf("%02d:%02d", at.hour, at.minute)
	switch period {
	case RecurWeekly:
		return at.weekday.String() + " " + clock
	case RecurMonthly:
		return strconv.Itoa(at.day) + " " + clock
	}
	return clock
}

// in returns the time at names, in location, in the period named period that begins on start's date.
// A day the month lacks is its last day.
func (at recurTime) in(period string, start time.Time, location *time.Location) time.Time {
	year, month, day := start.Date()
	switch period {
	case RecurWeekly:
		day += daysSinceMonday(at.weekday)
	case RecurMonthly:
		lastDay := time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
		day = min(at.day, lastDay)
	}
	return time.Date(year, month, day, at.hour, at.minute, 0, 0, location)
}

// daysSinceMonday returns how many days weekday lies after the Monday that begins its ISO week.
func daysSinceMonday(weekday time.Weekday) int {
	return (int(weekday) + 6) % 7
}

// recurPeriodStart returns the first date of the period named period that holds the date of at in at's location.
// The date is returned as midnight UTC, so that every date has one.
// A period this build does not know returns the zero time.
func recurPeriodStart(period string, at time.Time) time.Time {
	year, month, day := at.Date()
	switch period {
	case RecurDaily:
	case RecurWeekly:
		day -= daysSinceMonday(at.Weekday())
	case RecurMonthly:
		day = 1
	default:
		return time.Time{}
	}
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// nextRecurPeriodStart returns the start of the period after the one that begins at start.
func nextRecurPeriodStart(period string, start time.Time) time.Time {
	switch period {
	case RecurWeekly:
		return start.AddDate(0, 0, 7)
	case RecurMonthly:
		return start.AddDate(0, 1, 0)
	}
	return start.AddDate(0, 0, 1)
}

// recurKeyStart returns the period name of key, a period's key, and the first date of that period as midnight UTC.
// It reports false for a text that is no period's key.
func recurKeyStart(key string) (string, time.Time, bool) {
	if yearText, weekText, weekly := strings.Cut(key, "w"); weekly {
		year, yearErr := strconv.Atoi(yearText)
		week, weekErr := strconv.Atoi(weekText)
		if yearErr != nil || weekErr != nil {
			return "", time.Time{}, false
		}
		// The fourth of January always lies in the first ISO week.
		first := recurPeriodStart(RecurWeekly, time.Date(year, time.January, 4, 0, 0, 0, 0, time.UTC))
		return RecurWeekly, first.AddDate(0, 0, 7*(week-1)), true
	}
	for period, layout := range map[string]string{RecurDaily: recurDailyKeyLayout, RecurMonthly: recurMonthlyKeyLayout} {
		if start, err := time.Parse(layout, key); err == nil {
			return period, start, true
		}
	}
	return "", time.Time{}, false
}

// lastRecurPeriodStart returns the first date, as midnight UTC, of the last period of chore's recur that has its task.
// It reports false when none has.
// A filing under another recur counts for the period its time falls in, read in location.
func lastRecurPeriodStart(chore Task, location *time.Location) (time.Time, bool) {
	period, start, known := recurKeyStart(chore.RecurFiled)
	if period == chore.Recur || (!known && chore.RecurFiledAt.IsZero()) {
		return start, known
	}
	if !chore.RecurFiledAt.IsZero() {
		start = chore.RecurFiledAt.In(location)
	}
	return recurPeriodStart(chore.Recur, start), true
}

// recurClock returns now as chore reads it.
// That is in now's own location when chore names a filing time or an interval, and in UTC otherwise.
func recurClock(chore Task, now time.Time) time.Time {
	if _, interval := parseRecurInterval(chore.Recur); interval || chore.RecurAt != "" {
		return now
	}
	return now.UTC()
}

// recurOwed returns the key of the task or mail chore owes at now, and whether it owes one.
// A chore with an interval owes one once the interval has passed since its last filing, and before its first.
// A chore with no filing time owes the period that holds now.
// One with a filing time owes the period of the last such time that is not after now.
// A time from before that filing time was set owes nothing, and neither does a period up to the last one with a task.
func recurOwed(chore Task, now time.Time) (string, bool) {
	if interval, reads := parseRecurInterval(chore.Recur); reads {
		owed := chore.RecurFiledAt.IsZero() || !now.Before(chore.RecurFiledAt.Add(interval))
		return recurIntervalKey(now), owed
	}
	now = recurClock(chore, now)
	start := recurPeriodStart(chore.Recur, now)
	if start.IsZero() {
		return "", false
	}
	if chore.RecurAt != "" {
		at, reads := parseRecurAt(chore.Recur, chore.RecurAt)
		if !reads {
			return "", false
		}
		if at.in(chore.Recur, start, now.Location()).After(now) {
			start = recurPeriodStart(chore.Recur, start.AddDate(0, 0, -1))
		}
		if at.in(chore.Recur, start, now.Location()).Before(chore.RecurSet) {
			return "", false
		}
	}
	if last, filed := lastRecurPeriodStart(chore, now.Location()); filed && !start.After(last) {
		return "", false
	}
	return recurPeriodKey(chore.Recur, start), true
}

// nextRecurFiling returns when chore files its next task or sends its next mail, now when it owes one already.
// It returns the zero time for a recur or a filing time this build cannot read.
func nextRecurFiling(chore Task, now time.Time) time.Time {
	now = recurClock(chore, now)
	if _, owed := recurOwed(chore, now); owed {
		return now
	}
	if interval, reads := parseRecurInterval(chore.Recur); reads {
		return chore.RecurFiledAt.Add(interval).In(now.Location())
	}
	start := recurPeriodStart(chore.Recur, now)
	at, reads := parseRecurAt(chore.Recur, chore.RecurAt)
	if start.IsZero() || (chore.RecurAt != "" && !reads) {
		return time.Time{}
	}
	last, filed := lastRecurPeriodStart(chore, now.Location())
	for ; ; start = nextRecurPeriodStart(chore.Recur, start) {
		// With no filing time, at is midnight of the wrong day for a week or a month, so the start itself is the time.
		filing := start
		if chore.RecurAt != "" {
			filing = at.in(chore.Recur, start, now.Location())
		}
		if filing.After(now) && (!filed || start.After(last)) {
			return filing
		}
	}
}

// Recurrence is when a chore files its tasks or sends its mail, as a reader of the board sees it.
type Recurrence struct {
	// Text is the chore's line: whether it files a task or mails whom, its period or interval, its last time and its next.
	// An example is `task, weekly on Monday 06:00, last 2026-12-26, next 2026-12-28 06:00`.
	Text string
	// NextText is the part of Text after `next`: a date, none and why, or unknown.
	// The date has a clock time for a chore that names one and for one with an interval.
	NextText string
	// Next is when it next acts.
	// It is zero while something keeps it from that, and for a recur or filing time this build cannot read.
	Next time.Time
}

// recurPeriodText returns how often chore acts as its line says it, with the filing time it names.
func recurPeriodText(chore Task) string {
	_, interval := parseRecurInterval(chore.Recur)
	switch {
	case interval:
		return "every " + chore.Recur
	case chore.RecurAt == "":
		return chore.Recur
	case chore.Recur == RecurDaily:
		return chore.Recur + " at " + chore.RecurAt
	case chore.Recur == RecurMonthly:
		return chore.Recur + " on day " + chore.RecurAt
	}
	return chore.Recur + " on " + chore.RecurAt
}

// recurLastText returns the last time chore acted as its line says it, in location.
// A time the board never stored is named by its key.
func recurLastText(chore Task, location *time.Location) string {
	switch {
	case !chore.RecurFiledAt.IsZero():
		layout := recurDateLayout
		if _, interval := parseRecurInterval(chore.Recur); interval {
			layout += " " + recurClockLayout
		}
		return "last " + chore.RecurFiledAt.In(location).Format(layout)
	case chore.RecurFiled != "":
		return "last " + chore.RecurFiled
	case chore.RecurKind == RecurMail:
		return "never sent"
	}
	return "never filed"
}

// recurrenceOf returns the recurrence of chore at now, the zero value for an entry with no recur.
func recurrenceOf(chore Task, parks Parks, goals Goals, now time.Time) Recurrence {
	if chore.Recur == "" {
		return Recurrence{}
	}
	now = recurClock(chore, now)
	text := recurKindText(chore) + ", " + recurPeriodText(chore) + ", " + recurLastText(chore, now.Location())
	var next time.Time
	nextText := "unknown"
	if held := recurHeld(chore, parks, goals); held != "" {
		nextText = "none " + held
	} else if next = nextRecurFiling(chore, now); !next.IsZero() {
		layout := recurDateLayout
		if _, interval := parseRecurInterval(chore.Recur); interval || chore.RecurAt != "" {
			layout += " " + recurClockLayout
		}
		nextText = next.Format(layout)
	}
	return Recurrence{Text: text + ", next " + nextText, NextText: nextText, Next: next}
}

// Recurrence returns when the chore slug files its tasks or sends its mail, as of now.
// It returns the zero value for an entry that is absent or has no recur.
func (b *Board) Recurrence(slug string) (Recurrence, error) {
	store, err := b.loadStore()
	if err != nil {
		return Recurrence{}, err
	}
	entry, _ := store.GetTask(slug)
	return recurrenceOf(entry, NewParks(store.tasks), store.goals(), b.now()), nil
}

// stampRecurSet stamps now as RecurSet on every entry of after whose recur or recur_at differs from loaded's.
// An entry with no filing time carries no such stamp.
func stampRecurSet(loaded, after []Task, now time.Time) {
	loadedBySlug := make(map[string]Task, len(loaded))
	for _, task := range loaded {
		loadedBySlug[task.Slug] = task
	}
	for i := range after {
		before := loadedBySlug[after[i].Slug]
		switch {
		case after[i].RecurAt == "":
			after[i].RecurSet = time.Time{}
		case after[i].Recur != before.Recur || after[i].RecurAt != before.RecurAt:
			after[i].RecurSet = entryTime(now)
		}
	}
}

// checkRecurAt refuses a filing time beside an interval, and one that does not take the form t's period calls for.
func checkRecurAt(t Task) error {
	if t.RecurAt == "" {
		return nil
	}
	if _, interval := parseRecurInterval(t.Recur); interval {
		return fmt.Errorf("note %q has %s %q with recur %q, and an interval counts from the last filing, at no set time; way forward: set %s to \"\" in the same write, or set recur to daily, weekly or monthly",
			t.Slug, recurAtKey, t.RecurAt, t.Recur, recurAtKey)
	}
	if _, reads := parseRecurAt(t.Recur, t.RecurAt); !reads {
		return fmt.Errorf("note %q has %s %q with recur %q, and %s is %s; way forward: set one of those, or \"\" to file at the first check of each period",
			t.Slug, recurAtKey, t.RecurAt, t.Recur, recurAtKey, recurAtForms)
	}
	return nil
}
