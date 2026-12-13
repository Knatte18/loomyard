// release.go holds the module's offer of the releasable draft tasks under its worktree to the orch:
// the plan of which drafts could go and what each would wait on, and the offers that mail it.

package autonomyengine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// offerFingerprintLength is the count of hex digits of an offer's fingerprint the relay record keeps.
const offerFingerprintLength = 16

// offerQuietWindow is how long no waiting offer's entries may change before the module mails the waiting offers together.
// The orch often writes a fresh draft several times and releases it within minutes,
// and an offer mailed at the first write is stale by the time the orch reads it.
const offerQuietWindow = 10 * time.Minute

// offerWaitCap is the longest one offer waits for every waiting offer to stand unchanged for offerQuietWindow.
// It stops a draft edited without end from holding back the rest.
const offerWaitCap = 3 * offerQuietWindow

// pendingOffer is an offer the module has not yet mailed for its entries as they stand, and the start of its wait.
type pendingOffer struct {
	// Fingerprint is the digest of the offer's entries as last read.
	Fingerprint string `json:"fingerprint"`
	// Since is the tick that first read the entries as Fingerprint holds them.
	Since time.Time `json:"since"`
}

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

// planOffers returns the releases of the draft tasks of tasks that beam drives that the orch is offered, in store order.
// The empty beam is the prime, and a beam drives the tasks under it and under each root-driven beam it drives.
// A draft task qualifies when it stands under no park, raddleFiled answers false for it and offered answers true for it.
// A task in no project, in a done project, in a beam project or in a project the reading lacks is offered on its own.
// So is a task in the project bundledFixes names.
// A task in any other project is offered only through its project:
// once the project carries no status, stands under no park, offered answers true for the project itself,
// and every draft member task qualifies.
// Each offered task's waits name every task that shares a module label with it and runs or stands released.
// A task that waits on it already is left out, since the board refuses a cycle.
// It waits directly or through other entries, a project waiting on its member tasks and projects.
func planOffers(tasks []boardengine.Task, vocabulary boardengine.Vocabulary, bundledFixes, beam string, raddleFiled, offered func(slug string) bool) []offerUnit {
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
		return boardengine.DrivingBeam(tasks, task.Slug) == beam && unparked(task.Slug) && !raddleFiled(task.Slug) && offered(task.Slug)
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

// offerDrafts mails the orch, at now, one draft offer listing every due releasable draft under the module's worktree.
// A task qualifies where the release-draft row gives the orch the release at the task's level.
// A draft task labelled feature also needs the feature-note row to give the orch that release.
// A draft task the raddle store lists as filed is not offered:
// a raddle filing releases its own tasks, and the board releases one it holds draft under a park once that park lifts.
// A beam-shape part whose park lifts while its project is no beam stays draft, as does a filed task set back to draft.
// None is the orch's to release on an offer.
// The module writes no release: the orch judges each offer.
// Every waiting offer falls due together once none has changed for offerQuietWindow, as the module's ticks read them.
// A write within the window starts its offer's wait again and mails nothing,
// so a draft the orch edits or releases soon after writing it is offered once, or not at all.
// Once one offer has waited offerWaitCap, every waiting offer whose own wait has reached the window goes out,
// so a draft edited without end holds back no other.
// An offer the relay record holds for the entries as they stand now goes out once;
// an entry that changes is offered again, once the window has passed over the change.
// An offer, offered or waiting, leaves the record once its slug names no draft task or project with draft members.
// One that stops qualifying for a while, such as on a failed level read, is thus not mailed again unchanged,
// and its wait is not started again.
// A park drops the wait of a draft it holds, itself or a project member, so an unpark starts the wait afresh.
// An offer naming a task released while the plan was made is left out as the offer is mailed, and not recorded,
// so the next tick plans what is left of it.
// A board or raddle store that does not open or read fails the step, and the next tick tries again.
// An offer that does not reach the orch is not recorded, so the next tick makes it again with no new wait.
func (m *Module) offerDrafts(now time.Time) error {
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
	store, err := boardengine.ReadRaddleStore(config.Path)
	if err != nil {
		return err
	}
	raddleFiled := func(slug string) bool {
		entry, held := store.Holds(slug)
		return held && slices.Contains(entry.Filed, slug)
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
		level := m.deps.Level(slug)
		entry := bySlug[slug]
		// A project's label names no release of its own: its draft feature members hold it.
		if entry.Kind == boardengine.KindTask && slices.Contains(entry.Labels, boardengine.LabelFeature) &&
			stopclass.Decide(stopclass.ActionFeatureNote, level) != stopclass.VerdictOrch {
			return false
		}
		return stopclass.Decide(stopclass.ActionReleaseDraft, level) == stopclass.VerdictOrch
	}

	standing := map[string]string{}
	waiting := map[string]pendingOffer{}
	planned := map[string]bool{}
	var unoffered []offerUnit
	var failures []error
	for _, unit := range planOffers(tasks, config.Vocabulary(), config.BundledFixesProject, m.deps.Beam, raddleFiled, offered) {
		planned[unit.Slug] = true
		fingerprint, err := offerFingerprint(unit, bySlug)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if record.Offered[unit.Slug] == fingerprint {
			standing[unit.Slug] = fingerprint
			continue
		}
		pending, found := record.Pending[unit.Slug]
		if !found || pending.Fingerprint != fingerprint {
			pending = pendingOffer{Fingerprint: fingerprint, Since: now}
		}
		waiting[unit.Slug] = pending
		unoffered = append(unoffered, unit)
	}
	if due := dueOffers(unoffered, waiting, now); len(due) > 0 {
		mailed, err := m.offer(due, bySlug)
		failures = append(failures, err)
		for _, unit := range mailed {
			standing[unit.Slug] = waiting[unit.Slug].Fingerprint
			delete(waiting, unit.Slug)
		}
	}
	for slug, fingerprint := range record.Offered {
		if _, set := standing[slug]; !set && namesDraft(tasks, slug) {
			standing[slug] = fingerprint
		}
	}
	parks := boardengine.NewParks(tasks)
	underPark := func(slug string) bool {
		return slices.ContainsFunc(tasks, func(task boardengine.Task) bool {
			_, parkedBy := parks.Of(task.Slug)
			return isDraftTask(task) && (task.Slug == slug || task.Project == slug) && parkedBy != ""
		})
	}
	for slug, pending := range record.Pending {
		if !planned[slug] && namesDraft(tasks, slug) && !underPark(slug) {
			waiting[slug] = pending
		}
	}
	samePending := func(a, b pendingOffer) bool { return a.Fingerprint == b.Fingerprint && a.Since.Equal(b.Since) }
	if !maps.Equal(record.Offered, standing) || !maps.EqualFunc(record.Pending, waiting, samePending) {
		failures = append(failures, m.updateRecord(func(record *relayRecord) {
			record.Offered = standing
			record.Pending = waiting
		}))
	}
	return errors.Join(failures...)
}

// dueOffers returns the units of waiting that fall due at now, each waiting since the Since pending maps its slug to.
// Every unit is due once each has waited offerQuietWindow, so offers written minutes apart go out together.
// Once one has waited offerWaitCap, each that has waited offerQuietWindow is due.
func dueOffers(waiting []offerUnit, pending map[string]pendingOffer, now time.Time) []offerUnit {
	quiet, capped := true, false
	for _, unit := range waiting {
		wait := now.Sub(pending[unit.Slug].Since)
		quiet = quiet && wait >= offerQuietWindow
		capped = capped || wait >= offerWaitCap
	}
	if !quiet && !capped {
		return nil
	}
	var due []offerUnit
	for _, unit := range waiting {
		if now.Sub(pending[unit.Slug].Since) >= offerQuietWindow {
			due = append(due, unit)
		}
	}
	return due
}

// offer mails the orch one draft offer listing the units of due.
// bySlug holds their entries as the board read for the plan.
// It reads the board again first, since the orch may have released a draft while the plan was made.
// It leaves out each unit naming a task that is no longer a draft.
// An offer of one unit names its slug; an offer of several names none, and its line holds one line per unit.
// It returns the units it mailed, none when it left out every unit.
// It returns dobbyengine.ErrNoOrchStrand when no orch strand is recorded.
func (m *Module) offer(due []offerUnit, bySlug map[string]boardengine.Task) ([]offerUnit, error) {
	orch, recorded := m.deps.Orch()
	if !recorded {
		return nil, fmt.Errorf("offer the release of the drafts due: %w", dobbyengine.ErrNoOrchStrand)
	}
	board, _, err := m.deps.Board()
	if err != nil {
		return nil, fmt.Errorf("open the board to check the offer of the drafts due: %w", err)
	}
	tasks, err := board.ListTasksFull()
	if err != nil {
		return nil, fmt.Errorf("read the board to check the offer of the drafts due: %w", err)
	}
	released := func(slug string) bool {
		return !slices.ContainsFunc(tasks, func(task boardengine.Task) bool { return task.Slug == slug && isDraftTask(task) })
	}
	var kept []offerUnit
	var lines []string
	for _, unit := range due {
		if slices.ContainsFunc(unit.Tasks, released) {
			m.record(unit.Slug, fmt.Sprintf("dropped the draft offer of %s", unit.Slug),
				"a task it names is no longer a draft on the board")
			continue
		}
		kept = append(kept, unit)
		lines = append(lines, offerLine(unit, bySlug))
	}
	if len(kept) == 0 {
		return nil, nil
	}
	item := Item{Kind: KindDraftOffer, Line: strings.Join(lines, "\n"), Sender: m.deps.Sender}
	if len(kept) == 1 {
		item.Slug = kept[0].Slug
	}
	// The plan offered each unit only where the release-draft row gives the orch the release at its own level,
	// so the offer carries the orch instruction whatever level the item's slug, empty for several, would read.
	if err := m.send(item, orch, instructionOf(KindDraftOffer, stopclass.VerdictOrch, true)); err != nil {
		return nil, err
	}
	if len(kept) > 1 {
		for _, unit := range kept {
			m.record(unit.Slug, fmt.Sprintf("offered the draft offer of %s in one batched draft-offer item", unit.Slug),
				"its entries stood unchanged for the quiet window")
		}
	}
	return kept, nil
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
