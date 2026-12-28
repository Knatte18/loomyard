// bugfirst.go decides which of two overlapping entries waits on the other, so that a bug never waits on an enhancement.

package boardengine

import "slices"

// YieldsTo reports whether other is to wait on task where the two overlap:
// other is an enhancement no run holds, and task a bug.
// An entry carrying both labels counts as a bug.
func YieldsTo(other, task Task) bool {
	return slices.Contains(task.Labels, LabelBug) &&
		slices.Contains(other.Labels, LabelEnhancement) && !slices.Contains(other.Labels, LabelBug) &&
		!IsRunStatus(other.Status)
}

// SplitOverlaps splits the tasks that overlap task into the slugs task waits on and the slugs that wait on task.
// Each keeps the order given.
// edges holds the slugs each entry waits on, and none of overlapping may reach task over it.
// A task that yields to task still counts as one to wait on when task already waits on it.
// So does one that another task to wait on already waits on.
func SplitOverlaps(edges map[string][]string, task Task, overlapping []Task) (waits, yielding []string) {
	isWait := make(map[string]bool, len(overlapping))
	for _, other := range overlapping {
		isWait[other.Slug] = !YieldsTo(other, task) || Reaches(edges, task.Slug, other.Slug)
	}
	for moved := true; moved; {
		moved = false
		for _, other := range overlapping {
			if isWait[other.Slug] {
				continue
			}
			if slices.ContainsFunc(overlapping, func(waited Task) bool {
				return isWait[waited.Slug] && Reaches(edges, waited.Slug, other.Slug)
			}) {
				isWait[other.Slug], moved = true, true
			}
		}
	}
	for _, other := range overlapping {
		if isWait[other.Slug] {
			waits = append(waits, other.Slug)
		} else {
			yielding = append(yielding, other.Slug)
		}
	}
	return waits, yielding
}
