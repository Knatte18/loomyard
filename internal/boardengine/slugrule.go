// slugrule.go — the write rule that judges the task and project slugs a write makes.

package boardengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// checkNewSlugs returns the refusal of the first task or project slug the write makes
// that is no valid new slug, that the validate seam refuses or that the raddle store holds, and nil when there is none.
// A write makes a slug when it adds a task or project, turns a note into one, or renames an entry to renamedTo.
// An entry the write leaves with its slug and kind, or turns from a task into a project with its slug, is never judged.
// loaded holds the entries before the write, under any rename the write made,
// and after holds the entries the write leaves.
// A nil validate skips the seam alone; the raddle store is judged as it stood before the write.
// A made slug the store holds is refused, except the Sketch of a live raddle run
// whose slug is that Sketch slug and whose created stamp is the recorded one.
// storeErr is the store's read error, which refuses a write that makes a slug and no other.
func checkNewSlugs(loaded, after []Task, renamedTo string, validate func(slug string) error, store RaddleStore, storeErr error) error {
	admits := func(slug string) error {
		if err := ValidateEntrySlug(slug); err != nil || validate == nil {
			return err
		}
		return validate(slug)
	}
	loadedBySlug := make(map[string]Task, len(loaded))
	for _, task := range loaded {
		loadedBySlug[task.Slug] = task
	}
	for _, task := range after {
		if task.Kind != KindTask && task.Kind != KindProject {
			continue
		}
		before, existed := loadedBySlug[task.Slug]
		made := !existed || before.Kind == KindNote || task.Slug == renamedTo
		if !made {
			continue
		}
		promotion := existed && before.Kind == KindNote
		if err := admits(task.Slug); err != nil {
			return newSlugError(task.Slug, err, after, admits, store, promotion)
		}
		if storeErr != nil {
			return fmt.Errorf("entry %q cannot be made while the raddle store is unreadable: %w", task.Slug, storeErr)
		}
		held, isHeld := store.Holds(task.Slug)
		if !isHeld || (held.Sketch == task.Slug && task.Created.Equal(held.Created)) {
			continue
		}
		reason := fmt.Errorf("the slug is filed by the raddle run of Sketch %q", held.Sketch)
		if held.Sketch == task.Slug {
			reason = fmt.Errorf("the slug is the Sketch of a raddle run the raddle store holds")
		}
		return newSlugError(task.Slug, reason, after, admits, store, promotion)
	}
	return nil
}

// newSlugError returns the error refusing slug under the rule or the raddle store, naming the entry and the reason.
// It suggests a slug the rule and the raddle store both admit:
// the slug without its records suffix, else the slug with -task appended.
// It suggests none when that suggestion is held by the store, fails the rule, or names an existing entry.
// An upsert under an existing slug edits that entry instead of creating one.
// promotion is true for a note made a task or project, which keeps its slug.
// The way forward is then `lym board rename` of the note.
// The pair slug rule and the raddle store do not judge a note's rename.
func newSlugError(slug string, reason error, after []Task, admits func(slug string) error, store RaddleStore, promotion bool) error {
	suggestion := slug + "-task"
	if warp, paired := fabriclayout.WeftWarpSlug(slug); paired {
		suggestion = warp
	}
	_, storeHolds := store.Holds(suggestion)
	offerable := !storeHolds && admits(suggestion) == nil
	for _, task := range after {
		offerable = offerable && task.Slug != suggestion
	}
	switch {
	case promotion && offerable:
		return fmt.Errorf("entry %q cannot take this slug: %w: rename the note with `lym board rename` to a slug that is admitted, such as %q, then promote it", slug, reason, suggestion)
	case promotion:
		return fmt.Errorf("entry %q cannot take this slug: %w: rename the note with `lym board rename` to a slug that is admitted, then promote it", slug, reason)
	case offerable:
		return fmt.Errorf("entry %q cannot take this slug: %w: use the slug %q instead", slug, reason, suggestion)
	}
	return fmt.Errorf("entry %q cannot take this slug: %w: choose another slug the rule admits", slug, reason)
}
