// replayremoval.go replays a commit's entry removals onto origin's board.
// It also settles what a removal leaves behind: the removed entry's handles and the references to it.

package boardengine

import (
	"fmt"
	"slices"
)

// replayRemoval is an entry a replay removed: before as the commit's parent held it, and origin as origin held it.
type replayRemoval struct {
	before, origin Task
}

// removeEntry removes before's entry from origin's board when origin still holds it unchanged.
// An entry origin changed is kept and reported lost.
// A removal that a dependent entry, an open member of the removed project or the run lock refuses returns the reason.
// So does the removal of a task whose landing an action holds.
// A project removed before it landed leaves its dependents waiting on it.
func (r *replayRun) removeEntry(before Task) error {
	origin, index, held := r.originEntry(before.Slug)
	if !held {
		return nil
	}
	if !replayFields.Same(origin, before) {
		r.lost(before.Slug, "", "origin changed the entry this commit removes", "")
		return nil
	}
	unlanded := endsUnlanded(r.store.tasks, origin)
	for _, task := range r.store.tasks {
		if !unlanded && slices.Contains(task.DependsOn, before.Slug) {
			return fmt.Errorf("dangling dependency: %q depends on the entry", task.Slug)
		}
		if slices.Contains(task.Holds, before.Slug) {
			return fmt.Errorf("dangling hold: %q holds the entry's landing", task.Slug)
		}
	}
	after := slices.Delete(cloneTasks(r.store.tasks), index, index+1)
	if err := checkRemovedProject(before.Slug, after); err != nil {
		return err
	}
	// The run lock judges the board without the references the removal drops.
	dropReferences(after, []string{before.Slug})
	if err := checkRunLocks(r.origin, after, *r.store.vocab, replayCorrectsBody, r.ownWait); err != nil {
		return err
	}
	r.store.tasks = slices.Delete(r.store.tasks, index, index+1)
	r.removals = append(r.removals, replayRemoval{before: before, origin: origin})
	r.applied = true
	return nil
}

// keepRemovedHandles gives the handles origin held each removed entry under to the entry that took its place:
// the one the commit merged it into, which gains them as former handles,
// or the one the commit renamed it to, which also keeps the handle itself.
func (r *replayRun) keepRemovedHandles() {
	for _, removal := range r.removals {
		local := removal.before.Handle
		if local == "" {
			continue
		}
		heirAt := slices.IndexFunc(r.commit, func(t Task) bool { return t.Handle == local || slices.Contains(t.FormerHandles, local) })
		if heirAt < 0 || r.lostAdds[r.commit[heirAt].Slug] {
			continue
		}
		_, index, held := r.originEntry(r.commit[heirAt].Slug)
		if !held {
			continue
		}
		heir := &r.store.tasks[index]
		gained := removal.origin.FormerHandles
		if r.commit[heirAt].Handle == local && heir.Handle == "" {
			heir.Handle = removal.origin.Handle
		} else {
			gained = append([]string{removal.origin.Handle}, gained...)
		}
		for _, handle := range gained {
			if handle != "" && !slices.Contains(heir.FormerHandles, handle) {
				heir.FormerHandles = append(slices.Clone(heir.FormerHandles), handle)
			}
		}
	}
}

// dropRemovedReferences drops each removed slug from every remaining entry's ahead_of and order.
// Call it only once every removal is settled,
// so that an entry the commit also removes or changes still compares equal to the one the commit was made against.
func (r *replayRun) dropRemovedReferences() {
	slugs := make([]string, len(r.removals))
	for i, removal := range r.removals {
		slugs[i] = removal.before.Slug
	}
	dropReferences(r.store.tasks, slugs)
}

// dropReferences drops each of slugs from the ahead_of and order of every entry in tasks.
func dropReferences(tasks []Task, slugs []string) {
	removed := func(slug string) bool { return slices.Contains(slugs, slug) }
	for i := range tasks {
		tasks[i].AheadOf = slices.DeleteFunc(tasks[i].AheadOf, removed)
		tasks[i].Order = slices.DeleteFunc(tasks[i].Order, removed)
	}
}
