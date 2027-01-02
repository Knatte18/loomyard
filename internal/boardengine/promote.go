// promote.go implements Board's promote, which makes a note a task, and its result.

package boardengine

import "fmt"

// PromoteResult is what a promote wrote.
// It holds the task, the siblings the write created, and warnings about its decision record and its body.
type PromoteResult struct {
	Task     Task
	Siblings []Sibling
	// ClosedMentions are the dossiers the promote closed that the body of an open entry still names.
	ClosedMentions []ClosedMention
	// RecordWarning is set when the promoted entry was a Sketch whose body changed after its decision record was stored;
	// it names the upsert that brings the record up to the body.
	// It is empty otherwise, and for an entry with no record_body_sha256 stamp.
	RecordWarning string
	// StepsWarning is set when the promote made an entry a task whose body names what a run may not do:
	// a step a run's session is refused, or a gate call the hub's gate refuses a run's agents.
	// It names the ways forward for each.
	StepsWarning string
	// RenderWarning is set when the promote is saved but writing the board files failed;
	// it names the cause and `lym board rerender`.
	RenderWarning string
}

// PromoteTo makes the entry identified by idOrSlug a task under the write lock.
// It returns the task with the siblings the write created.
// It also returns a warning for a Sketch whose decision record was stored against a different body.
// The body compared is the one loaded before the write.
// It also warns when the new task's body names a step a run's session is refused, such as cloning a hub.
// A gate call the body asks of its run that the hub's gate refuses a run's agents warns too.
// It warns too when the promote is saved and writing the board files failed.
// No warning refuses the promote.
// When recipe is not empty, the same write sets the task's recipe to recipe.
// When account is not empty, the same write sets the task's account; with none the task keeps the note's.
// A non-nil dependsOn replaces the task's depends_on in the same write,
// so a task the write releases is never started ahead of its dependencies.
// An entry that is already a task is returned unchanged without a write;
// a non-nil dependsOn that differs from its depends_on, or an account other than its own, is refused.
// When recipe is empty, a discussed note takes the raddle recipe if its decision record is stored.
// The same holds for a note that carries the sketch label.
// Promoting a note whose record is stored with the raddle recipe keeps the record and the flag.
// It restores the sketch label that a note write dropped, and it releases the task in the same write.
// A Sketch becomes a task only through that promotion; a promotion of it with any other recipe is refused.
func (b *Board) PromoteTo(idOrSlug any, recipe, account string, dependsOn []string) (PromoteResult, error) {
	var warning string
	result, report, err := b.writeReporting(func(store *Store) (any, error) {
		if current, found := store.GetTask(idOrSlug); found && IsSketch(current.Kind, current.Labels) && recordBodyChanged(current) {
			warning = fmt.Sprintf("the body of Sketch %q changed after its decision record was stored, so the record may not cover it; "+
				"to bring the record up to the body before its raddle run starts, run `lym board upsert '{\"slug\":\"%s\"}' --record-file <record.md>`",
				current.Slug, current.Slug)
		}
		task, changed, err := store.promoteTo(idOrSlug, recipe, account, dependsOn, b.recordStored)
		if err != nil {
			return nil, err
		}
		if !changed {
			return noWrite{result: task}, nil
		}
		return promoted{task: task}, nil
	})
	if err != nil {
		return PromoteResult{}, err
	}
	return PromoteResult{
		Task: result.(Task), Siblings: report.Siblings, ClosedMentions: report.ClosedMentions,
		RecordWarning: warning, StepsWarning: report.StepsWarning, RenderWarning: report.RenderWarning,
	}, nil
}
