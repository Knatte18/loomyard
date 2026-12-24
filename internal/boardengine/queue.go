// queue.go — the release queue, which is the order a worktree's released tasks start in.
// It holds the stamp a release writes and MoveInQueue, the write that moves a task in its queue.

package boardengine

import (
	"fmt"
	"slices"
	"time"
)

// Queued reports whether t stands in its parent's release queue: a task entry with an empty status.
// A task a dependency, an owner or a hold keeps from starting is queued too, so it keeps its place while it waits.
func Queued(t Task) bool {
	return t.Kind == KindTask && IsEmptyStatus(t.Status)
}

// queueTime is the time t's place in its queue is judged by: its release stamp, else its creation date.
// An entry released before the board stamped releases has the creation date alone.
func queueTime(t Task) time.Time {
	if !t.Released.IsZero() {
		return t.Released
	}
	return t.Created
}

// compareQueued orders two queued tasks: a front task first, then the older queue time, a task with no queue time last.
func compareQueued(a, b Task) int {
	if a.Front != b.Front {
		if a.Front {
			return -1
		}
		return 1
	}
	timeA, timeB := queueTime(a), queueTime(b)
	if timeA.IsZero() != timeB.IsZero() {
		if timeA.IsZero() {
			return 1
		}
		return -1
	}
	return timeA.Compare(timeB)
}

// QueueOrder returns the queued tasks of tasks in release-queue order, then every other entry in store order.
// The queue runs a front task first, then the oldest release first, then the tasks with neither stamp nor creation date.
// Tasks that tie keep store order.
// The order spans every parent, so the queued tasks of one parent, taken in it, are that parent's queue.
func QueueOrder(tasks []Task) []Task {
	var queued, rest []Task
	for _, t := range tasks {
		if Queued(t) {
			queued = append(queued, t)
		} else {
			rest = append(rest, t)
		}
	}
	slices.SortStableFunc(queued, compareQueued)
	return append(queued, rest...)
}

// QueuePositions returns the 1-based place of each queued task in its parent's release queue, by slug.
// A task's parent is the beam ParentBeam names over tasks, the prime for none.
func QueuePositions(tasks []Task) map[string]int {
	positions := map[string]int{}
	counted := map[string]int{}
	for _, t := range QueueOrder(tasks) {
		if !Queued(t) {
			break
		}
		parent := ParentBeam(tasks, t.Slug)
		counted[parent]++
		positions[t.Slug] = counted[parent]
	}
	return positions
}

// stampReleases sets now as the release stamp of each task and action in after that the write releases.
// A write releases a task it leaves with an empty status that loaded held as a draft, as done, as no task or not at all.
// It releases an action it clears the status of.
// A task back at an empty status from any other status, such as a cancelled run's, keeps its stamp and so its place.
func stampReleases(loaded, after []Task, now time.Time) {
	now = entryTime(now)
	loadedBySlug := make(map[string]Task, len(loaded))
	for _, task := range loaded {
		loadedBySlug[task.Slug] = task
	}
	for i := range after {
		before, existed := loadedBySlug[after[i].Slug]
		if releases(before, existed, after[i]) {
			after[i].Released = now
		}
	}
}

// releases reports whether a write that leaves the entry task releases it.
// before is the entry loaded held under its slug, and existed reports whether loaded held one.
// It releases a task it leaves queued from a draft, from done, from no task or from no entry,
// and an action whose status it clears.
func releases(before Task, existed bool, task Task) bool {
	if task.Kind == KindAction {
		return existed && !IsEmptyStatus(before.Status) && task.Status == nil
	}
	return Queued(task) && (!existed || before.Kind != KindTask || isDraft(before) || isDone(before))
}

// QueuePlace says where MoveInQueue puts a task in its parent's release queue.
type QueuePlace struct {
	// Anchor selects the queued task the moved one goes next to: a slug, a numeric id or a Handle.
	// A nil Anchor moves the task to an end of its queue.
	Anchor any
	// After puts the task after Anchor, or last when Anchor is nil; false puts it before Anchor, or first.
	After bool
}

// QueueSlot is one task's place in a release queue.
type QueueSlot struct {
	Position int    `json:"position"`
	Handle   string `json:"handle,omitempty"`
	Slug     string `json:"slug"`
}

// MoveInQueue moves the queued task selector names to place in its parent's release queue, under the write lock.
// It returns that queue as the move leaves it, its front task included.
// It writes release stamps alone, so no entry's scope or dates change:
// the moved task's, that of each later task the move would otherwise leave tied with or ahead of the one before it,
// and that of each task ahead of the moved one that has neither stamp nor creation date.
// It refuses every agent session but the orch's, an entry that is not queued and a front task.
// It also refuses an anchor that is the task itself, a front task or a task outside the same queue.
// A move that leaves the order as it was writes nothing.
// It also returns the warning of a render that failed after the save, which names the cause and `lym board rerender`,
// and it is empty when the render wrote the files.
func (b *Board) MoveInQueue(selector any, place QueuePlace) ([]QueueSlot, string, error) {
	result, renderWarning, err := b.boardCriticalSection(func(store *Store) (any, error) {
		if !isOperatorOrOrchSession(b.strandName) {
			return nil, fmt.Errorf("the agent session %s cannot move a task in the release queue: only the operator orders the queue, or the orch: on the operator's word, or where the autonomy table gives it the move; "+
				"way forward: name the move to the orch", b.strandName)
		}
		moved, found := store.GetTask(selector)
		if !found {
			return nil, fmt.Errorf("no entry %v: check the slug, id or handle with lym board list", selector)
		}
		if err := checkMovable(moved); err != nil {
			return nil, err
		}
		parent := ParentBeam(store.tasks, moved.Slug)
		queue := parentQueue(store.tasks, parent)
		from := slices.IndexFunc(queue, func(t Task) bool { return t.Slug == moved.Slug })
		rest := slices.Delete(slices.Clone(queue), from, from+1)

		at, err := moveTarget(store, rest, moved, place)
		if err != nil {
			return nil, err
		}
		if at == from {
			return noWrite{result: queueSlots(store.tasks, parent)}, nil
		}
		for slug, stamp := range queueStamps(slices.Insert(rest, at, moved), at, entryTime(b.now())) {
			i, _ := store.index(slug)
			store.tasks[i].Released = stamp
		}
		return queueSlots(store.tasks, parent), nil
	}, nil)
	if err != nil {
		return nil, "", err
	}
	return result.([]QueueSlot), renderWarning, nil
}

// checkMovable refuses a task MoveInQueue cannot move: one that is not queued, or a front task.
func checkMovable(t Task) error {
	if !Queued(t) {
		var held, wayForward string
		switch {
		case t.Kind == KindProject:
			held, wayForward = "no task", "move one of its member tasks instead"
		case t.Kind == KindAction:
			held, wayForward = "no task", "leave it out of the queue, since an action waits only on its depends_on and on the open front tasks of the prime"
		case t.Kind != KindTask:
			held, wayForward = "no task", fmt.Sprintf("make it a task with `lym board promote '{\"slug\":\"%s\"}'`, then release it if the promote leaves it a draft", t.Slug)
		case isDraft(t):
			held, wayForward = fmt.Sprintf("status %q", statusText(t.Status)),
				fmt.Sprintf("release the draft task with `lym board set-status '{\"slug\":\"%s\",\"status\":null}'` first", t.Slug)
		default:
			held, wayForward = fmt.Sprintf("status %q", statusText(t.Status)),
				"it takes a queue place again once a release leaves it with no status"
		}
		return fmt.Errorf("entry %q is not in a release queue, since it has %s, and only a released task, a task with no status, stands in one; "+
			"way forward: %s", t.Slug, held, wayForward)
	}
	if t.Front {
		return fmt.Errorf("entry %q is a front task, which starts ahead of every other task of its worktree and takes no place among them; "+
			"way forward: move the tasks behind it instead", t.Slug)
	}
	return nil
}

// parentQueue returns the queued tasks of parent's release queue in order, its front task left out.
func parentQueue(tasks []Task, parent string) []Task {
	var queue []Task
	for _, t := range QueueOrder(tasks) {
		if !Queued(t) {
			break
		}
		if !t.Front && ParentBeam(tasks, t.Slug) == parent {
			queue = append(queue, t)
		}
	}
	return queue
}

// moveTarget returns the index in rest, the moved task's queue without it, where place puts the moved task.
// It refuses an anchor the store does not hold, the moved task itself, and one that does not stand in rest.
func moveTarget(store *Store, rest []Task, moved Task, place QueuePlace) (int, error) {
	if place.Anchor == nil {
		if place.After {
			return len(rest), nil
		}
		return 0, nil
	}
	anchor, found := store.GetTask(place.Anchor)
	if !found {
		return 0, fmt.Errorf("no anchor entry %v: check the slug, id or handle with lym board list", place.Anchor)
	}
	if anchor.Slug == moved.Slug {
		return 0, fmt.Errorf("entry %q cannot be moved next to itself: name another task of its queue, or \"to\" first or last", moved.Slug)
	}
	index := slices.IndexFunc(rest, func(t Task) bool { return t.Slug == anchor.Slug })
	if index < 0 {
		return 0, fmt.Errorf("anchor %q does not stand in the release queue of %q, which holds its parent's released tasks that are not front tasks; "+
			"way forward: name a task of that queue, as `lym board list` shows them with a queue place and the same parent_beam", anchor.Slug, moved.Slug)
	}
	if place.After {
		index++
	}
	return index, nil
}

// queueStamps returns the release stamps, by slug, that keep order sorted with the task at index at moved there.
// order is the queue after the move, in whole seconds as stored.
// The moved task takes the second halfway between its neighbours' times.
// When no whole second lies between them, it takes one second past the one before it.
// First, it takes one second before the next; last, one second past the one before it, or now when that is later.
// A move to last may therefore stamp past now, when the task before it is stamped at now or later.
// Each later task whose time is no longer past the one before it then takes one second past that one.
// A task with no queue time is placed as if it had now.
// One ahead of the moved task is stamped so, since unstamped it would sort behind the moved task.
func queueStamps(order []Task, at int, now time.Time) map[string]time.Time {
	times := make([]time.Time, len(order))
	stamps := map[string]time.Time{}
	for i, t := range order {
		times[i] = queueTime(t)
		if !times[i].IsZero() {
			continue
		}
		times[i] = now
		if i < at {
			if i > 0 {
				times[i] = later(times[i-1].Add(time.Second), now)
			}
			stamps[t.Slug] = times[i]
		}
	}
	switch {
	case at == 0:
		times[0] = times[1].Add(-time.Second)
	case at == len(order)-1:
		times[at] = later(times[at-1].Add(time.Second), now)
	default:
		gap := times[at+1].Sub(times[at-1])
		times[at] = times[at-1].Add(max((gap / 2).Truncate(time.Second), time.Second))
	}
	stamps[order[at].Slug] = times[at]
	for j := at + 1; j < len(order) && !times[j].After(times[j-1]); j++ {
		times[j] = times[j-1].Add(time.Second)
		stamps[order[j].Slug] = times[j]
	}
	return stamps
}

// later returns the later of a and b.
func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// queueSlots returns parent's release queue in tasks as slots, its front task first.
func queueSlots(tasks []Task, parent string) []QueueSlot {
	slots := []QueueSlot{}
	for _, t := range QueueOrder(tasks) {
		if !Queued(t) {
			break
		}
		if ParentBeam(tasks, t.Slug) == parent {
			slots = append(slots, QueueSlot{Position: len(slots) + 1, Handle: t.Handle, Slug: t.Slug})
		}
	}
	return slots
}
