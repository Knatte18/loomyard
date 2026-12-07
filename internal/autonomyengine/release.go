// release.go holds the module's offer of the releasable draft tasks under its worktree to the orch:
// the plan of which drafts could go and what each would wait on, and the offers that mail it.

package autonomyengine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// offerFingerprintLength is the count of hex digits of an offer's fingerprint the relay record keeps.
const offerFingerprintLength = 16

// offerUnit is one release the plan offers: a draft task on its own, or a project with every draft member task.
type offerUnit struct {
	// Slug is the entry the release would name: the task, or the project.
	Slug string
	// Project reports that Slug is a project, whose release releases Tasks with it.
	Project bool
	// Tasks are the draft tasks the release would release, in store order.
	Tasks []string
	// Waits maps a task of Tasks to the tasks sharing a module label with it that run or stand released.
	// It holds only those its depends_on lacks, and a task with none is absent.
	Waits map[string][]string
}

// planOffers returns the releases of the draft tasks of tasks under beam that the orch is offered, in store order.
// The empty beam is the prime.
// A draft task qualifies when it stands under no park and offered answers true for it.
// A task in no project, in a done project, in a beam project or in a project the reading lacks is offered on its own.
// So is a task in the project bundledFixes names.
// A task in any other project is offered only through its project:
// once the project carries no status, stands under no park, offered answers true for the project itself,
// and every draft member task qualifies.
// Each offered task's waits name every task that shares a module label with it and runs or stands released.
// A task that waits on it already is left out, since the board refuses a cycle.
// It waits directly or through other entries, a project waiting on its member tasks and projects.
func planOffers(tasks []boardengine.Task, vocabulary boardengine.Vocabulary, bundledFixes, beam string, offered func(slug string) bool) []offerUnit {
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
		return boardengine.ParentBeam(tasks, task.Slug) == beam && unparked(task.Slug) && offered(task.Slug)
	}

	var units []offerUnit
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
				units = append(units, offerUnit{Slug: task.Slug, Tasks: []string{task.Slug}})
			}
			continue
		}
		if planned[project.Slug] {
			continue
		}
		planned[project.Slug] = true
		if !boardengine.IsEmptyStatus(project.Status) || !unparked(project.Slug) || !offered(project.Slug) {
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
			units = append(units, offerUnit{Slug: project.Slug, Project: true, Tasks: members})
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
	for i := range units {
		for _, slug := range units[i].Tasks {
			task := bySlug[slug]
			var waits []string
			for _, other := range tasks {
				if other.Slug == slug || other.Kind != boardengine.KindTask || !isStartable(other) || slices.Contains(task.DependsOn, other.Slug) ||
					len(boardengine.SharedModuleLabels(task, other, vocabulary)) == 0 || reaches(waitsOn, other.Slug, slug) {
					continue
				}
				waits = append(waits, other.Slug)
				waitsOn[slug] = append(waitsOn[slug], other.Slug)
			}
			if len(waits) > 0 {
				if units[i].Waits == nil {
					units[i].Waits = map[string][]string{}
				}
				units[i].Waits[slug] = waits
			}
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

// namesDraft reports whether slug is a draft task of tasks, or a project of tasks with a draft member task.
func namesDraft(tasks []boardengine.Task, slug string) bool {
	return slices.ContainsFunc(tasks, func(task boardengine.Task) bool {
		return isDraftTask(task) && (task.Slug == slug || task.Project == slug)
	})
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

// offerDrafts mails the orch one draft offer per releasable draft task under the module's worktree.
// A task qualifies where the release-draft row gives the orch the release at the task's level.
// The module writes no release: the orch judges each offer.
// An offer the relay record holds for the entries as they stand now goes out once;
// an entry that changes is offered again.
// An offer leaves the record once the board no longer holds its slug as a draft task or a project with draft members.
// One that stops qualifying for a while, such as on a failed level read, is thus not mailed again unchanged.
// An offer naming a task released while the plan was made is dropped as it is mailed, and not recorded,
// so the next tick plans what is left of it.
// A board that does not open or read fails the step, and the next tick tries again.
// An offer that does not reach the orch is not recorded, so the next tick makes it again.
func (m *Module) offerDrafts(ctx context.Context) error {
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
	record, err := m.readRecord()
	if err != nil {
		return err
	}
	bySlug := make(map[string]boardengine.Task, len(tasks))
	for _, task := range tasks {
		bySlug[task.Slug] = task
	}
	offered := func(slug string) bool {
		level, read := m.deps.Level(slug)
		return stopclass.Decide(stopclass.ActionReleaseDraft, level, read) == stopclass.VerdictOrch
	}

	standing := map[string]string{}
	var failures []error
	for _, unit := range planOffers(tasks, config.Vocabulary(), config.BundledFixesProject, m.deps.Beam, offered) {
		fingerprint, err := offerFingerprint(unit, bySlug)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if record.Offered[unit.Slug] != fingerprint {
			mailed, err := m.offer(ctx, unit, bySlug)
			if err != nil {
				failures = append(failures, err)
				continue
			}
			if !mailed {
				continue
			}
		}
		standing[unit.Slug] = fingerprint
	}
	for slug, fingerprint := range record.Offered {
		if _, set := standing[slug]; !set && namesDraft(tasks, slug) {
			standing[slug] = fingerprint
		}
	}
	if !maps.Equal(record.Offered, standing) {
		failures = append(failures, m.updateRecord(func(record *relayRecord) { record.Offered = standing }))
	}
	return errors.Join(failures...)
}

// offer mails the orch the draft offer of unit, whose entries bySlug holds as the board read for the plan.
// It reads the board again first, since the orch may have released a draft while the plan was made.
// It mails nothing when any task unit names is no longer a draft.
// It reports whether it mailed the offer.
// It returns dobbyengine.ErrNoOrchStrand when no orch strand is recorded.
func (m *Module) offer(ctx context.Context, unit offerUnit, bySlug map[string]boardengine.Task) (bool, error) {
	orch, recorded := m.deps.Orch()
	if !recorded {
		return false, fmt.Errorf("offer the release of %s: %w", unit.Slug, dobbyengine.ErrNoOrchStrand)
	}
	board, _, err := m.deps.Board()
	if err != nil {
		return false, fmt.Errorf("open the board to check the offer of %s: %w", unit.Slug, err)
	}
	tasks, err := board.ListTasksFull()
	if err != nil {
		return false, fmt.Errorf("read the board to check the offer of %s: %w", unit.Slug, err)
	}
	released := func(slug string) bool {
		return !slices.ContainsFunc(tasks, func(task boardengine.Task) bool { return task.Slug == slug && isDraftTask(task) })
	}
	if slices.ContainsFunc(unit.Tasks, released) {
		m.record(unit.Slug, fmt.Sprintf("dropped the draft offer of %s", unit.Slug),
			"a task it names is no longer a draft on the board")
		return false, nil
	}
	item := Item{Kind: KindDraftOffer, Slug: unit.Slug, Line: offerLine(unit, bySlug), Sender: m.deps.Sender}
	return true, m.dispatch(ctx, item, orch)
}

// offerFingerprint answers a digest of the entries unit names as bySlug holds them: the project, if any, and each task.
// Any change to one of them, its body, labels, depends_on or park included, changes the digest.
func offerFingerprint(unit offerUnit, bySlug map[string]boardengine.Task) (string, error) {
	var entries []boardengine.Task
	if unit.Project {
		entries = append(entries, bySlug[unit.Slug])
	}
	for _, slug := range unit.Tasks {
		entries = append(entries, bySlug[slug])
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		return "", fmt.Errorf("fingerprint the offer of %s: %w", unit.Slug, err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])[:offerFingerprintLength], nil
}

// offerLine is the line of unit's offer: the task or project that can be released.
// For each task it then names what its depends_on holds and the tasks sharing a module label with it that it lacks.
func offerLine(unit offerUnit, bySlug map[string]boardengine.Task) string {
	parts := []string{fmt.Sprintf("draft task %s can be released", unit.Slug)}
	if unit.Project {
		parts[0] = fmt.Sprintf("project %s can be released with its draft member tasks %s", unit.Slug, strings.Join(unit.Tasks, ", "))
	}
	for _, slug := range unit.Tasks {
		if deps := bySlug[slug].DependsOn; len(deps) > 0 {
			parts = append(parts, fmt.Sprintf("%s depends on %s", slug, strings.Join(deps, ", ")))
		}
		if waits, found := unit.Waits[slug]; found {
			parts = append(parts, fmt.Sprintf("%s shares a module label with %s, which run or stand released", slug, strings.Join(waits, ", ")))
		}
	}
	return strings.Join(parts, "; ")
}
