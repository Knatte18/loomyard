// release.go holds the module's release of the draft tasks under its worktree:
// the plan of which drafts go and the depends_on each takes, and the board writes that carry it out.

package autonomyengine

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// releaseWhy is the why every write of a release carries, after the entry it names.
const releaseWhy = "the release-draft row gives lym the release of a draft task; " +
	"its depends_on names each running or released task, and each task released ahead of it, that shares a module label with it"

// releaseUnit is one release the plan makes: a draft task on its own, or a project with every draft member task.
type releaseUnit struct {
	// Slug is the entry the release write names: the task, or the project.
	Slug string
	// Project reports that Slug is a project, whose release releases Tasks with it.
	Project bool
	// Tasks are the draft tasks the write releases, in store order.
	Tasks []string
	// Deps maps a task of Tasks to what its depends_on gains before the release; a task that gains nothing is absent.
	Deps map[string][]string
}

// planReleases returns the releases of the draft tasks of tasks under beam, in store order.
// The empty beam is the prime.
// A draft task qualifies when it stands under no park and releases answers true for it.
// A task in no project, in a done project, in a beam project or in a project the reading lacks is released on its own.
// So is a task in the project bundledFixes names.
// A task in any other project is released only through its project:
// once the project carries no status, stands under no park, and every draft member task qualifies.
// Each released task's depends_on gains every task that shares a module label with it and runs or stands released.
// It also gains each such task this plan releases ahead of it.
// A task that waits on it already is left out, since the board refuses a cycle.
// It waits directly or through other entries, a project waiting on its member tasks and projects.
func planReleases(tasks []boardengine.Task, vocabulary boardengine.Vocabulary, bundledFixes, beam string, releases func(slug string) bool) []releaseUnit {
	bySlug := make(map[string]boardengine.Task, len(tasks))
	for _, task := range tasks {
		bySlug[task.Slug] = task
	}
	parks := boardengine.NewParks(tasks)
	unparked := func(slug string) bool {
		_, parkedBy := parks.Of(slug)
		return parkedBy == ""
	}
	qualifies := func(task boardengine.Task) bool {
		return boardengine.ParentBeam(tasks, task.Slug) == beam && unparked(task.Slug) && releases(task.Slug)
	}

	var units []releaseUnit
	planned := map[string]bool{}
	for _, task := range tasks {
		if !isDraftTask(task) {
			continue
		}
		project, found := bySlug[task.Project]
		onItsOwn := task.Project == "" || task.Project == bundledFixes || !found || project.Kind != boardengine.KindProject ||
			boardengine.IsDoneStatus(project.Status) || project.Beam
		if onItsOwn {
			if qualifies(task) {
				units = append(units, releaseUnit{Slug: task.Slug, Tasks: []string{task.Slug}})
			}
			continue
		}
		if planned[project.Slug] {
			continue
		}
		planned[project.Slug] = true
		if !boardengine.IsEmptyStatus(project.Status) || !unparked(project.Slug) {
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
			units = append(units, releaseUnit{Slug: project.Slug, Project: true, Tasks: members})
		}
	}

	waitsOn := map[string][]string{}
	for _, task := range tasks {
		if task.Kind != boardengine.KindProject {
			waitsOn[task.Slug] = append(waitsOn[task.Slug], task.DependsOn...)
		}
		member := task.Kind == boardengine.KindTask || task.Kind == boardengine.KindProject
		if project, found := bySlug[task.Project]; member && found && project.Kind == boardengine.KindProject {
			waitsOn[project.Slug] = append(waitsOn[project.Slug], task.Slug)
		}
	}
	releasedAhead := map[string]bool{}
	for i := range units {
		for _, slug := range units[i].Tasks {
			task := bySlug[slug]
			var added []string
			for _, other := range tasks {
				if other.Slug == slug || other.Kind != boardengine.KindTask || !(releasedAhead[other.Slug] || isStartable(other)) || slices.Contains(task.DependsOn, other.Slug) ||
					len(boardengine.SharedModuleLabels(task, other, vocabulary)) == 0 || reaches(waitsOn, other.Slug, slug) {
					continue
				}
				added = append(added, other.Slug)
				waitsOn[slug] = append(waitsOn[slug], other.Slug)
			}
			if len(added) > 0 {
				if units[i].Deps == nil {
					units[i].Deps = map[string][]string{}
				}
				units[i].Deps[slug] = added
			}
			releasedAhead[slug] = true
		}
	}
	return units
}

// isStartable reports whether task runs or stands released.
func isStartable(task boardengine.Task) bool {
	return boardengine.IsRunStatus(task.Status) || boardengine.IsEmptyStatus(task.Status)
}

// isDraftTask reports whether task is a task in draft.
func isDraftTask(task boardengine.Task) bool {
	return task.Kind == boardengine.KindTask && task.Status != nil && *task.Status == boardengine.StatusDraft
}

// reaches reports whether from waits on to, directly or through other entries, over the edges in waitsOn.
func reaches(waitsOn map[string][]string, from, to string) bool {
	seen := map[string]bool{}
	pending := []string{from}
	for len(pending) > 0 {
		current := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if current == to {
			return true
		}
		if seen[current] {
			continue
		}
		seen[current] = true
		pending = append(pending, waitsOn[current]...)
	}
	return false
}

// releaseDrafts releases the draft tasks under the module's worktree that the release-draft row gives lym at their level.
// A board that does not open or read fails the step, and the next tick tries again.
// Each release is carried out by release.
func (m *Module) releaseDrafts(ctx context.Context) error {
	if m.deps.Board == nil {
		return nil
	}
	board, config, err := m.deps.Board()
	if err != nil {
		return fmt.Errorf("open the board: %w", err)
	}
	tasks, err := board.ListTasksFull()
	if err != nil {
		return fmt.Errorf("read the board: %w", err)
	}
	releases := func(slug string) bool {
		level, read := m.deps.Level(slug)
		return stopclass.Decide(stopclass.ActionReleaseDraft, level, read) == stopclass.VerdictLym
	}
	for _, unit := range planReleases(tasks, config.Vocabulary(), config.BundledFixesProject, m.deps.Beam, releases) {
		m.release(ctx, board, unit)
	}
	return nil
}

// release carries out unit.
// It reads the board again, adds to each task's depends_on what the plan gave it, and releases the unit.
// A slug that by then neither runs nor stands released, such as one whose own release was dropped, is left out;
// a member of unit itself stays.
// A task no longer in draft or now parked, or a write the board refuses, drops the release for this tick;
// a refusal is recorded once until the release passes or refuses otherwise.
// Each release records a hub event and mails the orch one `released <slug>:` line for information.
func (m *Module) release(ctx context.Context, board *boardengine.Board, unit releaseUnit) {
	tasks, err := board.ListTasksFull()
	if err != nil {
		logger.Info("autonomyengine: the board does not read again, so the release waits", "slug", unit.Slug, "error", err)
		return
	}
	bySlug := make(map[string]boardengine.Task, len(tasks))
	for _, task := range tasks {
		bySlug[task.Slug] = task
	}
	parks := boardengine.NewParks(tasks)
	for _, slug := range unit.Tasks {
		if _, parkedBy := parks.Of(slug); parkedBy != "" || !isDraftTask(bySlug[slug]) {
			logger.Info("autonomyengine: a draft task is parked or no longer in draft, so its release waits", "slug", slug)
			return
		}
	}

	depsWriter := board.WithWhy(fmt.Sprintf("depends_on for the release of %s: %s", unit.Slug, releaseWhy))
	added := map[string][]string{}
	for _, slug := range unit.Tasks {
		deps := slices.Clone(bySlug[slug].DependsOn)
		for _, dep := range unit.Deps[slug] {
			if !(isStartable(bySlug[dep]) || slices.Contains(unit.Tasks, dep)) || slices.Contains(deps, dep) {
				continue
			}
			deps = append(deps, dep)
			added[slug] = append(added[slug], dep)
		}
		if len(added[slug]) == 0 {
			continue
		}
		if _, err := depsWriter.SetDeps(slug, deps); err != nil {
			m.dropRelease(unit, err)
			return
		}
	}
	if _, err := board.WithWhy(fmt.Sprintf("released %s: %s", unit.Slug, releaseWhy)).SetStatusReleasingProject(unit.Slug, nil); err != nil {
		m.dropRelease(unit, err)
		return
	}
	delete(m.refusedReleases, unit.Slug)

	line := releasedLine(unit, added)
	m.record(unit.Slug, line, releaseWhy)
	orch, recorded := m.deps.Orch()
	if !recorded {
		logger.Info("autonomyengine: no orch strand is recorded, so the release line goes nowhere", "slug", unit.Slug)
		return
	}
	if err := m.dispatch(ctx, Item{Kind: KindNotice, Slug: unit.Slug, Line: line, Sender: m.deps.Sender}, orch); err != nil {
		logger.Warn("autonomyengine: the release line did not reach the orch", "slug", unit.Slug, "error", err)
	}
}

// dropRelease records once that the board refused unit's release with err, and leaves it for a later tick.
func (m *Module) dropRelease(unit releaseUnit, err error) {
	if m.refusedReleases[unit.Slug] == err.Error() {
		return
	}
	m.refusedReleases[unit.Slug] = err.Error()
	logger.Info("autonomyengine: the board refused a release, so it is dropped this tick", "slug", unit.Slug, "error", err)
	m.record(unit.Slug, fmt.Sprintf("dropped the release of %s", unit.Slug), fmt.Sprintf("the board refused it: %v", err))
}

// releasedLine is the status line of unit's release: the task or project released,
// and the slugs the release added to each task's depends_on, as added holds them.
func releasedLine(unit releaseUnit, added map[string][]string) string {
	var waits []string
	for _, slug := range unit.Tasks {
		if deps, changed := added[slug]; changed {
			waits = append(waits, fmt.Sprintf("%s waits on %s", slug, strings.Join(deps, ", ")))
		}
	}
	what := "a draft task"
	if unit.Project {
		what = "the project with its draft member tasks " + strings.Join(unit.Tasks, ", ")
	}
	if len(waits) == 0 {
		return fmt.Sprintf("released %s: %s", unit.Slug, what)
	}
	return fmt.Sprintf("released %s: %s; %s", unit.Slug, what, strings.Join(waits, "; "))
}
