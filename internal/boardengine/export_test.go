// export_test.go exposes internal parts of the board to the external tests.
// It exposes the run-lock check, the start places, the promote entry points that take no recipe and the hold setters' before-push hook.

package boardengine

import "time"

// SetHoldSetterBeforePush stores hook to run once, on the next FixHold or ClearHold over the board at boardDir,
// before that change is published.
func SetHoldSetterBeforePush(boardDir string, hook func()) {
	holdSetterBeforePushHooks.Store(boardDir, hook)
}

// CheckRunLocks judges the net change from loaded to after.
var CheckRunLocks = checkRunLocks

// StartPlaces returns the start place of each task the board files number, by slug, under the adopt holds given.
// The tasks must have a render order.
func StartPlaces(tasks []Task, holds []Hold) map[string]int {
	ordered, err := RenderOrder(tasks, ForeignRecord{})
	if err != nil {
		panic(err)
	}
	return newBoardView(ordered, "", Outputs{}, time.Time{}).startOrder(tasks, holds)
}

// Promote makes the entry identified by idOrSlug a task, with no recipe and no depends_on.
// An entry that is already a task is returned unchanged without a write.
func (b *Board) Promote(idOrSlug any) (Task, error) {
	result, err := b.PromoteTo(idOrSlug, "", "", nil)
	return result.Task, err
}

// Promote makes the entry identified by idOrSlug a task and clears its priority, which only a note carries.
// An entry that is already a task is returned unchanged, with changed false and no write.
// A project is refused, since only a task is claimable bar a beam's landing.
// The entry must also carry a type label.
func (s *Store) Promote(idOrSlug any) (task Task, changed bool, err error) {
	return s.promoteTo(idOrSlug, "", "", nil, nil)
}

// PromoteWithAccount makes the entry identified by idOrSlug a task,
// and a non-empty account sets the task's account in the same write.
func (s *Store) PromoteWithAccount(idOrSlug any, account string) (task Task, changed bool, err error) {
	return s.promoteTo(idOrSlug, "", account, nil, nil)
}

// PromoteWithDeps makes the entry identified by idOrSlug a task,
// and a non-nil dependsOn replaces the entry's depends_on in the same write.
func (s *Store) PromoteWithDeps(idOrSlug any, dependsOn []string) (task Task, changed bool, err error) {
	return s.promoteTo(idOrSlug, "", "", dependsOn, nil)
}
