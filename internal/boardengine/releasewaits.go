// releasewaits.go plans what each offered draft task is to wait on:
// the tasks that run or stand released, and the other drafts offered with it.

package boardengine

import "slices"

// waitPlanner plans the waits of the drafts of a release plan.
type waitPlanner struct {
	// tasks are the board's entries in store order, and bySlug the same entries by slug.
	tasks  []Task
	bySlug map[string]Task
	// overlap judges two tasks by the chaining rule.
	overlap func(a, b Task) Overlap
	// waitsOn holds the slugs each entry waits on, the waits planned so far included.
	waitsOn map[string][]string
}

// planReleased fills the waits and the yielding enhancements of task, a draft of unit.
// They come from the tasks that run or stand released and overlap it.
// A task that already waits on it is left out, since the board refuses a cycle.
func (p *waitPlanner) planReleased(unit *ReleaseOffer, task Task) {
	var overlapping []Task
	for _, other := range p.tasks {
		if other.Slug == task.Slug || other.Kind != KindTask || !isStartable(other) || slices.Contains(task.DependsOn, other.Slug) {
			continue
		}
		overlap := p.overlap(task, other)
		if !overlap.Found() || Reaches(p.waitsOn, other.Slug, task.Slug) {
			continue
		}
		overlapping = append(overlapping, other)
		if overlap.ByDirectory {
			addSlugs(&unit.DirectoryWaits, task.Slug, other.Slug)
		}
	}
	waits, yielding := SplitOverlaps(p.waitsOn, task, overlapping)
	p.waitsOn[task.Slug] = append(p.waitsOn[task.Slug], waits...)
	for _, other := range yielding {
		p.waitsOn[other] = append(p.waitsOn[other], task.Slug)
	}
	addSlugs(&unit.Waits, task.Slug, waits...)
	addSlugs(&unit.Yielding, task.Slug, yielding...)
}

// planDrafts fills the draft waits of units, whose waits on released tasks are planned.
// Of two drafts that share a path the later one waits, unless the earlier is an enhancement and the later a bug.
// Two drafts that share only a module label get no wait, since one of them records no paths.
// A pair that other entries already order still gets its own wait, since those may be left a draft.
func (p *waitPlanner) planDrafts(units []ReleaseOffer) {
	unitOf := map[string]*ReleaseOffer{}
	var earlier []Task
	addWait := func(waiting, dependency string, guess bool) {
		p.waitsOn[waiting] = append(p.waitsOn[waiting], dependency)
		addSlugs(&unitOf[waiting].DraftWaits, waiting, dependency)
		if guess {
			addSlugs(&unitOf[waiting].DirectoryWaits, waiting, dependency)
		}
	}
	for i := range units {
		for _, slug := range units[i].Tasks {
			unitOf[slug] = &units[i]
			task := p.bySlug[slug]
			var overlapping []Task
			byDirectory := map[string]bool{}
			for _, other := range earlier {
				overlap := p.overlap(task, other)
				if len(overlap.Paths) == 0 || slices.Contains(task.DependsOn, other.Slug) {
					continue
				}
				if Reaches(p.waitsOn, other.Slug, slug) {
					// The earlier draft already reaches this one, so the wait closes no cycle.
					if !slices.Contains(other.DependsOn, slug) {
						addWait(other.Slug, slug, overlap.ByDirectory)
					}
					continue
				}
				overlapping = append(overlapping, other)
				byDirectory[other.Slug] = overlap.ByDirectory
			}
			waits, yielding := SplitOverlaps(p.waitsOn, task, overlapping)
			for _, other := range waits {
				addWait(slug, other, byDirectory[other])
			}
			for _, other := range yielding {
				addWait(other, slug, byDirectory[other])
			}
			earlier = append(earlier, task)
		}
	}
}

// addSlugs appends slugs to the entry of key in lists, making the map when it is nil; no slugs add no entry.
func addSlugs(lists *map[string][]string, key string, slugs ...string) {
	if len(slugs) == 0 {
		return
	}
	if *lists == nil {
		*lists = map[string][]string{}
	}
	(*lists)[key] = append((*lists)[key], slugs...)
}
