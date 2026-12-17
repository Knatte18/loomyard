// recur.go files the tasks the board's recurring notes owe, one per period, and judges the recur field a write sets.

package boardengine

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/shedrun"
)

// The periods a recurring note's recur field names.
const (
	RecurDaily   = "daily"
	RecurWeekly  = "weekly"
	RecurMonthly = "monthly"
)

// recurKey is the board.json and upsert payload key of Task.Recur.
const recurKey = "recur"

// recurFiledKey is the board.json key of Task.RecurFiled.
const recurFiledKey = "recur_filed"

// recurPeriods lists every period a recurring note may name, in the order a refusal names them.
var recurPeriods = []string{RecurDaily, RecurWeekly, RecurMonthly}

// recurSuffixLength is the most characters a filed task's slug appends to its note's: a dash and the longest period key.
var recurSuffixLength = 1 + len(recurPeriodKey(RecurDaily, time.Time{}))

// recurPeriodKey returns the key of the period named period that holds at, read in UTC, in slug characters:
// the date for daily, the ISO week-numbering year and week for weekly, and the year and month for monthly.
// A period this build does not know returns "".
func recurPeriodKey(period string, at time.Time) string {
	at = at.UTC()
	switch period {
	case RecurDaily:
		return at.Format("20060102")
	case RecurWeekly:
		year, week := at.ISOWeek()
		return fmt.Sprintf("%dw%02d", year, week)
	case RecurMonthly:
		return at.Format("200601")
	}
	return ""
}

// recurGuardedFields names the board.json fields that decide how often a recurring note files a task and what it holds.
var recurGuardedFields = []string{recurKey, "title", "brief", "body", "labels", "recipe", MotifReasonKey, "run_settings", "profile", "account", "project"}

// checkRecurChanges judges a write from the session strandName against the recurring notes it leaves.
// It refuses one that makes a note recur, takes such a note out of done, or changes its period or a filed field.
// Such a note files a released task with no further act, so only the operator, who writes with no strand name,
// and an orch thread pass.
// Clearing recur passes for every session.
// It returns the first refusal in after's order.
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
		return fmt.Errorf("the session %s cannot set recur on note %q, reopen it or change what it files: "+
			"only the operator, or an orch on the operator's word, does that, since the note files a released task each period; "+
			"way forward: leave the note as it stands, and name the change to the operator", strandName, task.Slug)
	}
	return nil
}

// checkRecur refuses a recurring entry that is no note or names a period this build does not know.
// It also refuses a recurring Sketch,
// and a recurring note whose slug leaves no room within MaxSlugLength for the slug of a task it files.
func checkRecur(t Task) error {
	if t.Recur == "" {
		return nil
	}
	if t.Kind != KindNote {
		return fmt.Errorf("%s %q has recur %q, and only a note recurs, filing a task each period; way forward: set \"recur\": \"\" to clear it, or file a note that recurs",
			t.Kind, t.Slug, t.Recur)
	}
	if !slices.Contains(recurPeriods, t.Recur) {
		return fmt.Errorf("note %q has recur %q, and a period is one of %s; way forward: set one of those, or \"\" to clear it",
			t.Slug, t.Recur, strings.Join(recurPeriods, ", "))
	}
	if IsSketch(t.Kind, t.Labels) {
		return fmt.Errorf("note %q is a Sketch and has recur %q, and only a raddle run's entry is a Sketch made a task; way forward: replace its %s label with another type label, or set \"recur\": \"\" to clear it",
			t.Slug, t.Recur, SketchType)
	}
	if limit := MaxSlugLength - recurSuffixLength; len(t.Slug) > limit {
		return fmt.Errorf("note %q recurs, and its slug leaves no room for the period a task it files appends: a recurring note's slug holds at most %d characters; way forward: rename it with `lym board rename`",
			t.Slug, limit)
	}
	return nil
}

// recurDue returns the key of the period at now that note owes a task, and whether it owes one.
// It owes one when it is a note, not done, naming a period this build knows and standing under no park in parks.
// Its stamp must also name another period.
func recurDue(note Task, parks Parks, now time.Time) (string, bool) {
	if note.Kind != KindNote || isDone(note) {
		return "", false
	}
	key := recurPeriodKey(note.Recur, now)
	if key == "" || key == note.RecurFiled {
		return "", false
	}
	if _, parkedBy := parks.Of(note.Slug); parkedBy != "" {
		return "", false
	}
	return key, true
}

// FileRecurring files the task each recurring note owes the period that holds at now, one write per note.
// It returns the slugs of the tasks it filed.
// A period no call fell in gets no task.
// A note whose write is refused stays owed, and the refusals are returned joined once every other note's write ran.
func (b *Board) FileRecurring(now time.Time) ([]string, error) {
	tasks, err := b.ListTasksFull()
	if err != nil {
		return nil, err
	}
	parks := NewParks(tasks)
	var filed []string
	var refusals []error
	for _, note := range tasks {
		if _, due := recurDue(note, parks, now); !due {
			continue
		}
		slug, err := b.fileRecurringTask(note.Slug, now)
		switch {
		case err != nil:
			refusals = append(refusals, fmt.Errorf("recurring note %q: %w", note.Slug, err))
		case slug != "":
			filed = append(filed, slug)
		}
	}
	return filed, errors.Join(refusals...)
}

// fileRecurringTask files the task the recurring note noteSlug owes the period at now, in one write.
// It returns the task's slug, or "" when it filed none.
// The write judges the note due again under the board lock and writes nothing when it no longer is.
// It stamps the period on the note, and it files and releases the task unless the board already holds its slug.
// The task carries the note's outsider mark.
func (b *Board) fileRecurringTask(noteSlug string, now time.Time) (string, error) {
	filed := ""
	why := fmt.Sprintf("recurring note %s owes a task for the period at %s", noteSlug, now.UTC().Format(time.RFC3339))
	_, _, err := b.WithWhy(why).boardCriticalSection(func(store *Store) (any, error) {
		index, found := store.index(noteSlug)
		if !found {
			return noWrite{}, nil
		}
		note := store.tasks[index]
		key, due := recurDue(note, NewParks(store.tasks), now)
		if !due {
			return noWrite{}, nil
		}
		store.tasks[index].RecurFiled = key
		slug := note.Slug + "-" + key
		if _, taken := store.GetTask(slug); taken {
			return nil, nil
		}
		// The write's own check would name the task's slug, which the refused write never stores.
		filing := note
		filing.Kind = KindTask
		if lacksMotifReason(filing, b.out.recipeOf) {
			return nil, fmt.Errorf("it carries the %s or %s label and runs the %s recipe with no %s, so the task it owes cannot be filed; "+
				"way forward: give the note recipe %s, or state the reason with `lym board upsert '{\"slug\":\"%s\",\"%s\":\"<reason>\"}'`",
				LabelBug, LabelEnhancement, shedrun.RecipeMotif, MotifReasonKey, shedrun.RecipeDarn, note.Slug, MotifReasonKey)
		}
		if _, err := store.UpsertTask(recurringTaskFields(note, slug)); err != nil {
			return nil, err
		}
		// The mark is no upsert payload key, so it is set on the stored entry.
		created, _ := store.index(slug)
		store.tasks[created].OutsiderText = note.OutsiderText
		filed = slug
		return releasedFiling{released: []string{slug}}, nil
	}, nil)
	if err != nil {
		return "", err
	}
	return filed, nil
}

// recurringTaskFields returns the upsert fields of the task slug that note files:
// a task with the note's title, brief, body, labels, recipe, motif_reason, run_settings, profile, account and project.
func recurringTaskFields(note Task, slug string) map[string]any {
	fields := map[string]any{
		"slug": slug, "kind": KindTask, "title": note.Title, "brief": note.Brief, "body": note.Body, "labels": slices.Clone(note.Labels),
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
	return fields
}
