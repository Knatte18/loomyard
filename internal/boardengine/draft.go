// `draft.go` holds the draft status, and the rule that gives it to new tasks inside the write critical section.

package boardengine

import "slices"

// StatusDraft is the status of a task or an action that is not released.
// Every new one takes it, bar a task a write releases.
// A draft entry holds no run lock.
const StatusDraft = "draft"

// StatusAbandoned is the status of a task given up for good.
const StatusAbandoned = "abandoned"

// IsEmptyStatus reports whether status is nil or the empty string, the two forms of an empty status.
func IsEmptyStatus(status *string) bool {
	return status == nil || *status == ""
}

// isDraft reports whether t carries the draft status.
func isDraft(t Task) bool {
	return t.Status != nil && *t.Status == StatusDraft
}

// applyDraftRule sets the draft status on each task and action in after whose status is empty.
// An entry that was of the same kind in loaded keeps an empty status if the write leaves it unchanged.
// So a new task, a note or project made a task,
// and a task whose status the write changed from a non-empty one to the empty string all read draft.
// On an entry of the same kind in loaded, a nil status is the release, which the rule never drafts.
// released lists the slugs of the tasks the write leaves with an empty status, which the rule skips:
// a released task is startable in the write that makes it.
func applyDraftRule(loaded, after []Task, released []string) {
	loadedBySlug := make(map[string]Task, len(loaded))
	for _, task := range loaded {
		loadedBySlug[task.Slug] = task
	}
	for i := range after {
		if (after[i].Kind != KindTask && after[i].Kind != KindAction) || !IsEmptyStatus(after[i].Status) || slices.Contains(released, after[i].Slug) {
			continue
		}
		if before, existed := loadedBySlug[after[i].Slug]; existed && before.Kind == after[i].Kind {
			untouched := (before.Status == nil && after[i].Status == nil) ||
				(before.Status != nil && after[i].Status != nil && *before.Status == *after[i].Status)
			if untouched || after[i].Status == nil {
				continue
			}
		}
		draft := StatusDraft
		after[i].Status = &draft
	}
}
