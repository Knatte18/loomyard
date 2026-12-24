// prune.go removes the done entries from the store.

package boardengine

import (
	"slices"
	"time"
)

// settledActionKept is how long a prune keeps a done action after it settled, so its row can still be read.
const settledActionKept = 7 * 24 * time.Hour

// Prune removes every done entry except the survivors described here, and returns the removed slugs in store order.
// It strips the removed slugs from the depends_on, holds, ahead_of and order of the surviving entries.
// An abandoned entry survives, and so does a done project that a surviving entry names as its project.
// A done action survives for a week after it settled, counted back from now.
func (s *Store) Prune(now time.Time) []string {
	gone := make(map[string]bool)
	for _, t := range s.tasks {
		if isDone(t) && !(t.Kind == KindAction && now.Before(t.ActionSettled.Add(settledActionKept))) {
			gone[t.Slug] = true
		}
	}
	// A done project stays while a surviving entry names it,
	// and a kept project can in turn keep the done project it is a member of.
	for changed := true; changed; {
		changed = false
		for _, t := range s.tasks {
			if !gone[t.Slug] && t.Project != "" && gone[t.Project] {
				delete(gone, t.Project)
				changed = true
			}
		}
	}

	removed := []string{}
	kept := make([]Task, 0, len(s.tasks))
	for _, t := range s.tasks {
		if gone[t.Slug] {
			removed = append(removed, t.Slug)
			continue
		}
		kept = append(kept, t)
	}

	isGone := func(slug string) bool { return gone[slug] }
	stripReferences(kept, isGone)
	for i := range kept {
		kept[i].Order = slices.DeleteFunc(slices.Clone(kept[i].Order), isGone)
	}

	s.tasks = kept
	return removed
}
