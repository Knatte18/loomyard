// recurschedule.go decides when a chore files its tasks.
// It reads the day and clock time a chore names, and gives the period it owes a task for, its next filing and its line.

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

// recurTime is the day and local clock time a chore files at within its period.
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
	if !known || period == chore.Recur {
		return start, known
	}
	if !chore.RecurFiledAt.IsZero() {
		start = chore.RecurFiledAt.In(location)
	}
	return recurPeriodStart(chore.Recur, start), true
}

// recurClock returns now as chore reads it: in now's own location when chore names a filing time, and in UTC otherwise.
func recurClock(chore Task, now time.Time) time.Time {
	if chore.RecurAt == "" {
		return now.UTC()
	}
	return now
}

// recurOwed returns the key of the period chore owes a task for at now, and whether it owes one.
// A chore with no filing time owes the period that holds now.
// One with a filing time owes the period of the last such time that is not after now.
// A time from before that filing time was set owes nothing, and neither does a period up to the last one with a task.
func recurOwed(chore Task, now time.Time) (string, bool) {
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

// nextRecurFiling returns when chore files its next task, now when it owes one already.
// It returns the zero time for a recur or a filing time this build cannot read.
func nextRecurFiling(chore Task, now time.Time) time.Time {
	now = recurClock(chore, now)
	if _, owed := recurOwed(chore, now); owed {
		return now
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

// Recurrence is when a chore files its tasks, as a reader of the board sees it.
type Recurrence struct {
	// Text is the chore's line, with its period, its filing time, its last filing and its next.
	// An example is `weekly on Monday 06:00, last 2026-12-26, next 2026-12-28 06:00`.
	Text string
	// NextText is the part of Text after `next`: a date, none and why, or unknown.
	// The date has a clock time for a chore that names one.
	NextText string
	// Next is when it files its next task.
	// It is zero while something keeps it from filing, and for a recur or filing time this build cannot read.
	Next time.Time
}

// recurrenceOf returns the recurrence of chore at now, the zero value for an entry with no recur.
// A last filing whose date the board never stored is named by its period's key.
// Next is zero for a recur or filing time this build cannot read.
func recurrenceOf(chore Task, parks Parks, goals Goals, now time.Time) Recurrence {
	if chore.Recur == "" {
		return Recurrence{}
	}
	now = recurClock(chore, now)
	text := chore.Recur
	switch {
	case chore.RecurAt == "":
	case chore.Recur == RecurDaily:
		text += " at " + chore.RecurAt
	case chore.Recur == RecurMonthly:
		text += " on day " + chore.RecurAt
	default:
		text += " on " + chore.RecurAt
	}
	switch {
	case !chore.RecurFiledAt.IsZero():
		text += ", last " + chore.RecurFiledAt.In(now.Location()).Format(recurDateLayout)
	case chore.RecurFiled != "":
		text += ", last " + chore.RecurFiled
	default:
		text += ", never filed"
	}
	var next time.Time
	nextText := "unknown"
	if held := recurHeld(chore, parks, goals); held != "" {
		nextText = "none " + held
	} else if next = nextRecurFiling(chore, now); !next.IsZero() {
		layout := recurDateLayout
		if chore.RecurAt != "" {
			layout += " " + recurClockLayout
		}
		nextText = next.Format(layout)
	}
	return Recurrence{Text: text + ", next " + nextText, NextText: nextText, Next: next}
}

// Recurrence returns when the chore slug files its tasks, as of now.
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

// checkRecurAt refuses a filing time that does not take the form t's recur calls for.
func checkRecurAt(t Task) error {
	if t.RecurAt == "" {
		return nil
	}
	if _, reads := parseRecurAt(t.Recur, t.RecurAt); !reads {
		return fmt.Errorf("note %q has %s %q with recur %q, and %s is %s; way forward: set one of those, or \"\" to file at the first check of each period",
			t.Slug, recurAtKey, t.RecurAt, t.Recur, recurAtKey, recurAtForms)
	}
	return nil
}
