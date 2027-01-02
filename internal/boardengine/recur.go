// recur.go files the tasks the board's recurring notes owe, one per period or interval.
// It also judges the recur field a write sets.

package boardengine

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// The periods a recurring note's recur field names.
const (
	RecurDaily   = "daily"
	RecurWeekly  = "weekly"
	RecurMonthly = "monthly"
)

// recurKey is the key of `Task.Recur` in `board.json` and in task writes.
const recurKey = "recur"

// recurFiledKey is the board.json key of Task.RecurFiled.
const recurFiledKey = "recur_filed"

// The board.json keys of Task.RecurAt, Task.RecurSet and Task.RecurFiledAt.
const (
	recurAtKey      = "recur_at"
	recurSetKey     = "recur_set"
	recurFiledAtKey = "recur_filed_at"
)

// The layouts of a day's and a month's period key.
const (
	recurDailyKeyLayout   = "20060102"
	recurMonthlyKeyLayout = "200601"
)

// recurNoteHashDigits is the count of hex digits of a note slug's SHA-256 in the slug of a task it files.
// Only a note slug that is no valid new slug is hashed.
const recurNoteHashDigits = 6

// recurPeriods lists every period a recurring note may name.
var recurPeriods = []string{RecurDaily, RecurWeekly, RecurMonthly}

// recurSuffixLength is the most characters a filed task's slug appends to its note's: a dash and the longest key.
const recurSuffixLength = 1 + max(len(recurDailyKeyLayout), recurIntervalKeyLength)

// recurPeriodKey returns the key of the period named period that holds at, read in at's location, in slug characters:
// the date for daily, the ISO week-numbering year and week for weekly, and the year and month for monthly.
// A period this build does not know returns "".
func recurPeriodKey(period string, at time.Time) string {
	switch period {
	case RecurDaily:
		return at.Format(recurDailyKeyLayout)
	case RecurWeekly:
		year, week := at.ISOWeek()
		return fmt.Sprintf("%dw%02d", year, week)
	case RecurMonthly:
		return at.Format(recurMonthlyKeyLayout)
	}
	return ""
}

// recurringTaskSlug returns the slug of the task the recurring note noteSlug files under key.
// A note slug that is no valid new slug stands in it in a form that is one, followed by a hash of the note slug,
// so that two such notes file two slugs.
// The form is cut to leave room for what follows it.
func recurringTaskSlug(noteSlug, key string) string {
	head := BranchSlug(noteSlug)
	tail := "-" + key
	if head != noteSlug {
		sum := sha256.Sum256([]byte(noteSlug))
		tail = "-" + hex.EncodeToString(sum[:])[:recurNoteHashDigits] + tail
	}
	room := MaxSlugLength - len(tail)
	return strings.TrimRight(head[:min(len(head), room)], "-") + tail
}

// recurGuardedFields names the board.json fields that decide when a recurring note acts and what it then files or sends.
var recurGuardedFields = []string{recurKey, recurAtKey, recurKindKey, recurToKey, recurTypeKey, "title", "brief", "body", "labels", "recipe", MotifReasonKey, "run_settings", "profile", LeanQuotesKey, "account", "project", DossiersKey, followupOffKey}

// checkRecurChanges returns nil when the session strandName may make every change in after,
// else an error for the first note in after it may not change.
// A session may not set or change when a note recurs, its kind of chore or its receiver.
// Nor may it take a recurring note out of done, or change a field that the task it files or the mail it sends copies.
// Such a note acts each time it is due with no further word.
// The operator, who writes with no strand name, and an orch thread may make any change.
// Clearing recur passes for every session.
func checkRecurChanges(strandName string, loaded, after []Task) error {
	if isOperatorOrOrchSession(strandName) {
		return nil
	}
	loadedBySlug := make(map[string]Task, len(loaded))
	for _, task := range loaded {
		loadedBySlug[task.Slug] = task
	}
	guarded := func(field string) bool { return slices.Contains(recurGuardedFields, field) }
	for _, task := range after {
		if task.Recur == "" {
			continue
		}
		before, existed := loadedBySlug[task.Slug]
		reopened := isDone(before) && !isDone(task)
		if existed && !reopened && !slices.ContainsFunc(changedFields(before, task), guarded) {
			continue
		}
		return fmt.Errorf("the session %s cannot set recur on note %q, reopen it or change what it files or sends: "+
			"only the operator, or an orch on the operator's word, does that, since the note files a released task or sends its mail each time it is due; "+
			"way forward: leave the note as it stands, and name the change to the operator", strandName, task.Slug)
	}
	return nil
}

// checkRecur returns nil for a task with no recur, and for a note whose recur is a known period or an interval.
// Such a note is neither a Sketch nor a dossier, its recur_at takes the form of its period, its kind and receiver fit,
// and its slug leaves room within the slug length limit for the slug of a task it files.
func checkRecur(t Task) error {
	if t.Recur == "" {
		return nil
	}
	if t.Kind != KindNote {
		return fmt.Errorf("%s %q has recur %q, and only a note recurs; way forward: set \"recur\": \"\" to clear it, or file a note that recurs",
			t.Kind, t.Slug, t.Recur)
	}
	if _, interval := parseRecurInterval(t.Recur); !interval && !slices.Contains(recurPeriods, t.Recur) {
		return fmt.Errorf("note %q has recur %q, and recur is %s; way forward: set one of those, or \"\" to clear it",
			t.Slug, t.Recur, recurForms)
	}
	if err := checkRecurAt(t); err != nil {
		return err
	}
	if err := checkRecurKind(t); err != nil {
		return err
	}
	if IsSketch(t.Kind, t.Labels) {
		return fmt.Errorf("note %q is a Sketch and has recur %q, and only a raddle run's entry is a Sketch made a task; way forward: replace its %s label with another type label, or set \"recur\": \"\" to clear it",
			t.Slug, t.Recur, SketchType)
	}
	if IsDossier(t.Kind, t.Labels) {
		return fmt.Errorf("note %q is a dossier and has recur %q, and a dossier is never made a task; way forward: set \"recur\": \"\" to clear it",
			t.Slug, t.Recur)
	}
	if limit := MaxSlugLength - recurSuffixLength; len(t.Slug) > limit {
		return fmt.Errorf("note %q recurs, and its slug leaves no room for what the slug of a task it files appends: a recurring note's slug holds at most %d characters; way forward: rename it with `lym board rename`",
			t.Slug, limit)
	}
	return nil
}

// recurDue returns the key of the task or mail note owes at now, and whether it owes one.
// It owes none while something holds the note.
func recurDue(note Task, parks Parks, goals Goals, now time.Time) (string, bool) {
	if note.Kind != KindNote || recurHeld(note, parks, goals) != "" {
		return "", false
	}
	return recurOwed(note, now)
}

// recurHeld says what keeps note from filing tasks or sending mail, "" for nothing.
// A done note does neither, and nor does one under a park in parks.
// A note that goals reads as one that can wait does neither until the goal above it is reached.
// A note that files tasks by an interval files none while the last one it filed is open.
func recurHeld(note Task, parks Parks, goals Goals) string {
	if isDone(note) {
		return "once it is done"
	}
	if _, parkedBy := parks.Of(note.Slug); parkedBy != "" {
		return "while it is parked"
	}
	if goals.waitsForUnreachedGoal(note) {
		return "until its goal is reached"
	}
	if _, interval := parseRecurInterval(note.Recur); interval && note.RecurKind != RecurMail {
		if task, open := goals.openTaskOf(note.Slug); open {
			return "until " + task + " is done"
		}
	}
	return ""
}

// waitsForUnreachedGoal reports whether the entry note can wait and the approved goal it stands under is not reached.
func (g Goals) waitsForUnreachedGoal(note Task) bool {
	if !g.WaitsForGoal(note) {
		return false
	}
	project, _ := g.Of(note.Slug)
	standing, err := StandingOf(project)
	return err != nil || !standing.Reached
}

// RefusedFiling is a task a recurring note owes that could not be filed.
type RefusedFiling struct {
	// Note is the slug of the recurring note.
	Note string
	// Task is the slug of the task that was not filed.
	Task string
	// Err is why the write failed.
	Err error
}

// temporaryFileName matches the name of the temporary file of a write, which differs at every write.
var temporaryFileName = regexp.MustCompile(regexp.QuoteMeta(fsx.TempPrefix) + `\d+`)

// Reason returns the text of Err in words that stay the same while the cause does:
// the task's slug reads as the note's, and a temporary file's name as its prefix alone.
func (r RefusedFiling) Reason() string {
	return temporaryFileName.ReplaceAllString(strings.ReplaceAll(r.Err.Error(), r.Task, r.Note), fsx.TempPrefix)
}

// FileRecurring files the task each recurring note owes at now, and passes over a note that sends mail.
// It returns the slugs of the tasks it filed and the filings that failed; the error is that of reading the board.
// A note that names a filing time reads it in now's location, and one that names none reads its period in UTC.
// A note with an interval owes one task once the interval has passed since its last filing.
// A period that no call falls in gets no task, unless its note's filing time in it is the last one before now.
// A note whose write is refused stays owed for the next call.
func (b *Board) FileRecurring(now time.Time) (filed []string, refused []RefusedFiling, err error) {
	tasks, err := b.ListTasksFull()
	if err != nil {
		return nil, nil, err
	}
	parks, goals := NewParks(tasks), newGoals(tasks)
	for _, note := range tasks {
		key, due := recurDue(note, parks, goals, now)
		if !due || note.RecurKind == RecurMail {
			continue
		}
		slug, err := b.fileRecurringTask(note.Slug, now)
		switch {
		case err != nil:
			refused = append(refused, RefusedFiling{Note: note.Slug, Task: recurringTaskSlug(note.Slug, key), Err: err})
		case slug != "":
			filed = append(filed, slug)
		}
	}
	return filed, refused, nil
}

// fileRecurringTask files the task the recurring note noteSlug owes at now.
// It returns the task's slug, or "" when it filed none.
// Nothing is written when the note is no longer due.
// It stamps the period on the note, and it files and releases the task unless the board already holds its slug.
// A filed task's time is stamped on the note too.
// The task names the note as its chore and carries the note's outsider mark.
// It stands in the note's project, or in none when that project is done.
func (b *Board) fileRecurringTask(noteSlug string, now time.Time) (string, error) {
	filed := ""
	why := fmt.Sprintf("recurring note %s owes a task at %s", noteSlug, now.UTC().Format(time.RFC3339))
	_, _, err := b.WithWhy(why).boardCriticalSection(func(store *Store) (any, error) {
		index, found := store.index(noteSlug)
		if !found {
			return noWrite{}, nil
		}
		note := store.tasks[index]
		key, due := recurDue(note, NewParks(store.tasks), store.goals(), now)
		if !due || note.RecurKind == RecurMail {
			return noWrite{}, nil
		}
		store.tasks[index].RecurFiled = key
		slug := recurringTaskSlug(note.Slug, key)
		if _, taken := store.GetTask(slug); taken {
			return nil, nil
		}
		// The write's own check would name the task's slug, which the refused write never stores.
		filing := note
		filing.Kind, filing.Labels = KindTask, choreTaskLabels(note)
		if lacksMotifReason(filing, b.out.recipeOf) {
			return nil, fmt.Errorf("it carries the %s or %s label and runs the %s recipe with no %s, so the task it owes cannot be filed; "+
				"way forward: give the note recipe %s, or state the reason with `lym board upsert '{\"slug\":\"%s\",\"%s\":\"<reason>\"}'`",
				LabelBug, LabelEnhancement, shedrun.RecipeMotif, MotifReasonKey, shedrun.RecipeDarn, note.Slug, MotifReasonKey)
		}
		fields := recurringTaskFields(note, slug)
		if project, _ := store.GetTask(note.Project); isDone(project) {
			delete(fields, "project")
		}
		if _, err := store.UpsertTask(fields); err != nil {
			return nil, err
		}
		store.tasks[index].RecurFiledAt = entryTime(now)
		// Neither field is an upsert payload key, so both are set on the stored entry.
		created, _ := store.index(slug)
		store.tasks[created].OutsiderText, store.tasks[created].Chore = note.OutsiderText, note.Slug
		filed = slug
		return releasedFiling{released: []string{slug}}, nil
	}, nil)
	if err != nil {
		return "", err
	}
	return filed, nil
}

// recurringTaskFields returns the fields of the task named slug that note files.
// They are taken from the note's content, recipe, motif reason, settings, dossiers and followup_off.
// A note with lean quotes gives the task its touches too, which the profile lean asks for.
func recurringTaskFields(note Task, slug string) map[string]any {
	fields := map[string]any{
		"slug": slug, "kind": KindTask, "title": note.Title, "brief": note.Brief, "body": note.Body, "labels": choreTaskLabels(note),
	}
	for key, value := range map[string]string{
		"recipe": note.Recipe, MotifReasonKey: note.MotifReason, "profile": note.Profile, "account": note.Account, "project": note.Project,
	} {
		if value != "" {
			fields[key] = value
		}
	}
	if len(note.RunSettings) > 0 {
		fields["run_settings"] = cloneSettings(note.RunSettings)
	}
	if len(note.LeanQuotes) > 0 {
		fields[LeanQuotesKey], fields[TouchesKey] = note.LeanQuotes, note.Touches
	}
	if len(note.Dossiers) > 0 {
		fields[DossiersKey] = note.Dossiers
	}
	if note.FollowupOff {
		fields[followupOffKey] = true
	}
	return fields
}
