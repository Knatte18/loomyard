// releaseplan.go plans which draft tasks and projects could be released,
// and what each would wait on.

package boardengine

import (
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/stopclass"
)

// ReleaseOffer is one release the plan offers the orch.
// It is a draft task on its own, or a project with every draft member task.
type ReleaseOffer struct {
	// Slug is the entry the release would name: the task, or the project.
	Slug string `json:"slug"`
	// Project reports that Slug is a project, whose release releases Tasks with it.
	Project bool `json:"project,omitempty"`
	// Tasks are the draft tasks the release would release, in store order.
	Tasks []string `json:"tasks"`
	// DependsOn maps a task of Tasks to its depends_on,
	// and a task with none is absent.
	DependsOn map[string][]string `json:"depends_on,omitempty"`
	// Waits maps a task of Tasks to the tasks that run or stand released and are expected to overlap it by `ExpectedOverlap`.
	// It leaves out those its depends_on names, those that already wait on it and those Yielding names,
	// and a task with none is absent.
	Waits map[string][]string `json:"waits,omitempty"`
	// Yielding maps a bug of Tasks to the released enhancements that overlap it and are to wait on it,
	// and a task with none is absent.
	Yielding map[string][]string `json:"yielding,omitempty"`
	// DraftWaits maps a task of Tasks to the drafts of the plan's offers that share a path with it and that it is to wait on.
	// It leaves out those its depends_on names, and a task with none is absent.
	// The waits of all offers together close no cycle.
	DraftWaits map[string][]string `json:"draft_waits,omitempty"`
	// DirectoryWaits maps a task of Tasks to those of its Waits, Yielding and DraftWaits that rest on a directory alone,
	// and a task with none is absent.
	DirectoryWaits map[string][]string `json:"directory_waits,omitempty"`
	// Revised maps Slug and each task of Tasks to its revised time, the change that offers the release again.
	Revised map[string]time.Time `json:"revised"`
}

// ReleasePlan is the plan of the releases the orch is offered.
type ReleasePlan struct {
	// Offers are the releases the orch is offered, in store order.
	Offers []ReleaseOffer `json:"offers"`
	// Drafts holds every slug on the board that names a draft task, or a project with a draft member task.
	Drafts []string `json:"drafts"`
	// Parked holds each slug of Drafts that a park holds, the draft itself or a draft member.
	Parked []string `json:"parked"`
}

// PlanReleases reads board and plans the releases of the draft tasks beam drives that the orch is offered.
// config, the board's config, names the label vocabulary and the project bundled fixes go to,
// and locates the raddle store.
// level gives the autonomy reading of an entry's slug.
// A task qualifies when the reading of its slug gives the orch a draft release.
// A draft task labelled feature also needs the feature-note row to give the orch that release.
// The row does so for a task under an approved goal.
// A draft task under a park, or one the raddle store lists as filed, is not offered.
// A raddle filing releases its own tasks, and the board releases one it holds draft under a park once that park lifts.
func PlanReleases(board *Board, config Config, beam string, level func(slug string) stopclass.Reading) (ReleasePlan, error) {
	tasks, err := board.ListTasksFull()
	if err != nil {
		return ReleasePlan{}, fmt.Errorf("read the board: %w", err)
	}
	store, err := ReadRaddleStore(config.Path)
	if err != nil {
		return ReleasePlan{}, err
	}
	raddleFiled := func(slug string) bool {
		entry, held := store.Holds(slug)
		return held && slices.Contains(entry.Filed, slug)
	}
	bySlug := make(map[string]Task, len(tasks))
	for _, task := range tasks {
		bySlug[task.Slug] = task
	}
	goals := newGoals(tasks)
	offered := func(slug string) bool {
		reading := level(slug)
		reading.GoalApproved = goals.Approved(slug)
		entry := bySlug[slug]
		// A project's label names no release of its own: its draft feature members hold it.
		if entry.Kind == KindTask && slices.Contains(entry.Labels, LabelFeature) &&
			stopclass.Decide(stopclass.ActionFeatureNote, reading) != stopclass.VerdictOrch {
			return false
		}
		return stopclass.Decide(stopclass.ActionReleaseDraft, reading) == stopclass.VerdictOrch
	}
	plan := ReleasePlan{Offers: planOffers(tasks, config.Vocabulary(), board.expectedPaths(), board.isFile, config.BundledFixesProject, beam, raddleFiled, offered)}
	parks := NewParks(tasks)
	for _, task := range tasks {
		if !isDraftTask(task) {
			continue
		}
		_, parkedBy := parks.Of(task.Slug)
		for _, slug := range []string{task.Slug, task.Project} {
			if slug == "" {
				continue
			}
			if !slices.Contains(plan.Drafts, slug) {
				plan.Drafts = append(plan.Drafts, slug)
			}
			if parkedBy != "" && !slices.Contains(plan.Parked, slug) {
				plan.Parked = append(plan.Parked, slug)
			}
		}
	}
	return plan, nil
}

// planOffers returns the releases of the draft tasks of tasks that beam drives that the orch is offered, in store order.
// The empty beam is the prime, and a beam drives the tasks under it and under each root-driven beam it drives.
// raddleFiled and offered decide which draft tasks qualify, and bundledFixes names the project whose tasks go alone.
// Each offered task's waits name every task that runs or stands released and overlaps it by ExpectedOverlap,
// and its draft waits the other offered drafts it is to wait on.
// The enhancements that are to wait on it by SplitOverlaps stand in its yielding instead.
// The overlap reads the paths pathsOf gives and the module labels vocabulary leaves.
// isFile judges whether a path both list is a file, so that the wait rests on no directory alone.
// A task that waits on it already is left out, since the board refuses a cycle.
// It waits directly or through other entries, a project waiting on its member tasks and projects.
func planOffers(tasks []Task, vocabulary Vocabulary, pathsOf func(Task) []string, isFile func(string) bool, bundledFixes, beam string, raddleFiled, offered func(slug string) bool) []ReleaseOffer {
	bySlug := tasksBySlug(tasks)
	units := releasableUnits(tasks, bySlug, bundledFixes, beam, raddleFiled, offered)
	planner := waitPlanner{
		tasks: tasks, bySlug: bySlug, waitsOn: newDependencies(tasks).WaitEdges(),
		overlap: func(a, b Task) Overlap {
			return overlapSeeingFiles(pathsOf(a), pathsOf(b), ModuleLabels(a, vocabulary), ModuleLabels(b, vocabulary), isFile)
		},
	}
	for i := range units {
		unit := &units[i]
		unit.Revised = map[string]time.Time{unit.Slug: bySlug[unit.Slug].Revised}
		for _, slug := range unit.Tasks {
			task := bySlug[slug]
			unit.Revised[slug] = task.Revised
			addSlugs(&unit.DependsOn, slug, task.DependsOn...)
			planner.planReleased(unit, task)
		}
	}
	planner.planDrafts(units)
	return units
}

// releasableUnits returns the releases of the draft tasks of tasks that beam drives, in store order, with no wait filled.
// bySlug holds tasks by slug.
// A draft task qualifies when it stands under no park, raddleFiled answers false for it and offered answers true for it.
// A task in no project, in a done project, in a beam project or in a project the reading lacks is offered on its own.
// So is a task in the project bundledFixes names.
// A task in any other project is offered only through its project:
// once the project carries no status, stands under no park, offered answers true for the project itself,
// and every draft member task qualifies.
func releasableUnits(tasks []Task, bySlug map[string]Task, bundledFixes, beam string, raddleFiled, offered func(slug string) bool) []ReleaseOffer {
	parks := NewParks(tasks)
	unparked := func(slug string) bool {
		_, parkedBy := parks.Of(slug)
		return parkedBy == ""
	}
	qualifies := func(task Task) bool {
		return DrivingBeam(tasks, task.Slug) == beam && unparked(task.Slug) && !raddleFiled(task.Slug) && offered(task.Slug)
	}

	var units []ReleaseOffer
	planned := map[string]bool{}
	for _, task := range tasks {
		if !isDraftTask(task) {
			continue
		}
		project, found := bySlug[task.Project]
		onItsOwn := task.Project == "" || task.Project == bundledFixes || !found || project.Kind != KindProject ||
			IsDoneStatus(project.Status) || project.Beam
		if onItsOwn {
			if qualifies(task) {
				units = append(units, ReleaseOffer{Slug: task.Slug, Tasks: []string{task.Slug}})
			}
			continue
		}
		if planned[project.Slug] {
			continue
		}
		planned[project.Slug] = true
		if !IsEmptyStatus(project.Status) || !unparked(project.Slug) || !offered(project.Slug) {
			continue
		}
		var members []string
		allQualify := true
		for _, member := range tasks {
			if member.Project == project.Slug && isDraftTask(member) {
				members = append(members, member.Slug)
				allQualify = allQualify && qualifies(member)
			}
		}
		if allQualify {
			units = append(units, ReleaseOffer{Slug: project.Slug, Project: true, Tasks: members})
		}
	}
	return units
}

// isStartable reports whether task runs or stands released.
func isStartable(task Task) bool {
	return IsRunStatus(task.Status) || IsEmptyStatus(task.Status)
}

// isDraftTask reports whether task is a task in draft.
func isDraftTask(task Task) bool {
	return task.Kind == KindTask && task.Status != nil && *task.Status == StatusDraft
}
