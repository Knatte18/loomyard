// release.go holds the module's offer of the releasable draft tasks under its worktree to the orch.
// It holds the plan of which drafts could go and what each would wait on, which `lym board release-offers` prints.
// It also holds the offers that mail it.

package autonomyengine

import (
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

// offerQuietWindow is how long no waiting offer's entries may change before the module mails the waiting offers together.
// The orch often writes a fresh draft several times and releases it within minutes,
// and an offer mailed at the first write is stale by the time the orch reads it.
const offerQuietWindow = 10 * time.Minute

// offerWaitCap is the longest one offer waits for every waiting offer to stand unchanged for offerQuietWindow.
// It stops a draft edited without end from holding back the rest.
const offerWaitCap = 3 * offerQuietWindow

// pendingOffer is an offer the module has not yet mailed for its entries as they stand, and the start of its wait.
type pendingOffer struct {
	// Revised is the revised key of the offer's entries as last read.
	// Its JSON key keeps the name of the digest an older build stored there, which the next read converts.
	Revised string `json:"fingerprint"`
	// Since is the tick that first read the entries as Revised holds them.
	Since time.Time `json:"since"`
}

// ReleaseOffer is one release the plan offers the orch.
// It is a draft task on its own, or a project with every draft member task.
type ReleaseOffer struct {
	// Slug is the entry the release would name: the task, or the project.
	Slug string `json:"slug"`
	// Project reports that Slug is a project, whose release releases Tasks with it.
	Project bool `json:"project,omitempty"`
	// Tasks are the draft tasks the release would release, in store order.
	Tasks []string `json:"tasks"`
	// DependsOn maps a task of Tasks to its depends_on, and a task with none is absent.
	DependsOn map[string][]string `json:"depends_on,omitempty"`
	// Waits maps a task of Tasks to the tasks sharing a module label with it that run or stand released.
	// It holds only those its depends_on lacks, and a task with none is absent.
	Waits map[string][]string `json:"waits,omitempty"`
	// Revised maps Slug and each task of Tasks to its revised time, the change that offers the release again.
	Revised map[string]time.Time `json:"revised"`
}

// ReleasePlan is what the module plans to offer, as `lym board release-offers` prints it.
type ReleasePlan struct {
	// Offers are the releases the orch is offered, in store order.
	Offers []ReleaseOffer `json:"offers"`
	// Drafts holds every slug on the board that names a draft task, or a project with a draft member task.
	Drafts []string `json:"drafts"`
	// Parked holds each slug of Drafts that a park holds, the draft itself or a draft member.
	Parked []string `json:"parked"`
}

// PlanReleases reads board and plans the releases of the draft tasks beam drives that the orch is offered.
// config is the board's config: its path holds the raddle store, and it names the label vocabulary.
// It also names the project bundled fixes go to.
// level reads the autonomy reading of an entry's slug.
// A task qualifies where the release-draft row gives the orch the release at the task's level.
// A draft task labelled feature also needs the feature-note row to give the orch that release.
// A draft task the raddle store lists as filed is not offered:
// a raddle filing releases its own tasks, and the board releases one it holds draft under a park once that park lifts.
// A board or raddle store that does not read is an error.
func PlanReleases(board *boardengine.Board, config boardengine.Config, beam string, level func(slug string) stopclass.Reading) (ReleasePlan, error) {
	tasks, err := board.ListTasksFull()
	if err != nil {
		return ReleasePlan{}, fmt.Errorf("read the board: %w", err)
	}
	store, err := boardengine.ReadRaddleStore(config.Path)
	if err != nil {
		return ReleasePlan{}, err
	}
	raddleFiled := func(slug string) bool {
		entry, held := store.Holds(slug)
		return held && slices.Contains(entry.Filed, slug)
	}
	bySlug := make(map[string]boardengine.Task, len(tasks))
	for _, task := range tasks {
		bySlug[task.Slug] = task
	}
	offered := func(slug string) bool {
		reading := level(slug)
		entry := bySlug[slug]
		// A project's label names no release of its own: its draft feature members hold it.
		if entry.Kind == boardengine.KindTask && slices.Contains(entry.Labels, boardengine.LabelFeature) &&
			stopclass.Decide(stopclass.ActionFeatureNote, reading) != stopclass.VerdictOrch {
			return false
		}
		return stopclass.Decide(stopclass.ActionReleaseDraft, reading) == stopclass.VerdictOrch
	}
	plan := ReleasePlan{Offers: planOffers(tasks, config.Vocabulary(), config.BundledFixesProject, beam, raddleFiled, offered)}
	parks := boardengine.NewParks(tasks)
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
// A draft task qualifies when it stands under no park, raddleFiled answers false for it and offered answers true for it.
// A task in no project, in a done project, in a beam project or in a project the reading lacks is offered on its own.
// So is a task in the project bundledFixes names.
// A task in any other project is offered only through its project:
// once the project carries no status, stands under no park, offered answers true for the project itself,
// and every draft member task qualifies.
// Each offered task's waits name every task that shares a module label with it and runs or stands released.
// A task that waits on it already is left out, since the board refuses a cycle.
// It waits directly or through other entries, a project waiting on its member tasks and projects.
func planOffers(tasks []boardengine.Task, vocabulary boardengine.Vocabulary, bundledFixes, beam string, raddleFiled, offered func(slug string) bool) []ReleaseOffer {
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

	var units []ReleaseOffer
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
				units = append(units, ReleaseOffer{Slug: task.Slug, Tasks: []string{task.Slug}})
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
			units = append(units, ReleaseOffer{Slug: project.Slug, Project: true, Tasks: members})
		}
	}

	waitsOn := boardengine.NewDependencies(tasks).WaitEdges()
	for i := range units {
		units[i].Revised = map[string]time.Time{units[i].Slug: bySlug[units[i].Slug].Revised}
		for _, slug := range units[i].Tasks {
			task := bySlug[slug]
			units[i].Revised[slug] = task.Revised
			if len(task.DependsOn) > 0 {
				if units[i].DependsOn == nil {
					units[i].DependsOn = map[string][]string{}
				}
				units[i].DependsOn[slug] = slices.Clone(task.DependsOn)
			}
			var waits []string
			for _, other := range tasks {
				if other.Slug == slug || other.Kind != boardengine.KindTask || !isStartable(other) || slices.Contains(task.DependsOn, other.Slug) ||
					len(boardengine.SharedModuleLabels(task, other, vocabulary)) == 0 || boardengine.Reaches(waitsOn, other.Slug, slug) {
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

// offerDrafts mails the orch, at now, one draft offer listing every due releasable draft under the module's worktree.
// It reads the plan from Deps.ReleaseOffers, and writes no release: the orch judges each offer.
// Every waiting offer falls due together once none has changed for offerQuietWindow, as the module's ticks read them.
// A write within the window starts its offer's wait again and mails nothing,
// so a draft the orch edits or releases soon after writing it is offered once, or not at all.
// Once one offer has waited offerWaitCap, every waiting offer whose own wait has reached the window goes out,
// so a draft edited without end holds back no other.
// An offer the relay record holds for the entries as they stand now goes out once;
// an entry whose revised time changes is offered again, once the window has passed over the change.
// A digest an older build stored for an offer is converted to the revised key the first read gives,
// so no standing draft is offered again.
// An offer, offered or waiting, leaves the record once its slug names no draft task or project with draft members.
// One that stops qualifying for a while, such as on a failed level read, is thus not mailed again unchanged,
// and its wait is not started again.
// A park drops the wait of a draft it holds, itself or a project member, so an unpark starts the wait afresh.
// An offer naming a task released while the plan was made is left out as the offer is mailed, and not recorded,
// so the next tick plans what is left of it.
// A plan that does not read fails the step, and the next tick tries again.
// An offer that does not reach the orch is not recorded, so the next tick makes it again with no new wait.
func (m *Module) offerDrafts(now time.Time) error {
	if m.deps.ReleaseOffers == nil {
		return nil
	}
	plan, err := m.deps.ReleaseOffers()
	if err != nil {
		return fmt.Errorf("read the release offers: %w", err)
	}
	record, err := m.readRecord()
	if err != nil {
		return err
	}

	standing := map[string]string{}
	waiting := map[string]pendingOffer{}
	planned := map[string]bool{}
	var unoffered []ReleaseOffer
	var failures []error
	for _, offer := range plan.Offers {
		planned[offer.Slug] = true
		revised := revisedKey(offer)
		if stored, held := record.Offered[offer.Slug]; held && (stored == revised || isDigest(stored)) {
			standing[offer.Slug] = revised
			continue
		}
		pending, found := record.Pending[offer.Slug]
		if found && isDigest(pending.Revised) {
			pending.Revised = revised
		}
		if !found || pending.Revised != revised {
			pending = pendingOffer{Revised: revised, Since: now}
		}
		waiting[offer.Slug] = pending
		unoffered = append(unoffered, offer)
	}
	if due := dueOffers(unoffered, waiting, now); len(due) > 0 {
		mailed, err := m.offer(due)
		failures = append(failures, err)
		for _, offer := range mailed {
			standing[offer.Slug] = waiting[offer.Slug].Revised
			delete(waiting, offer.Slug)
		}
	}
	for slug, revised := range record.Offered {
		if _, set := standing[slug]; !set && slices.Contains(plan.Drafts, slug) {
			standing[slug] = revised
		}
	}
	for slug, pending := range record.Pending {
		if !planned[slug] && slices.Contains(plan.Drafts, slug) && !slices.Contains(plan.Parked, slug) {
			waiting[slug] = pending
		}
	}
	samePending := func(a, b pendingOffer) bool { return a.Revised == b.Revised && a.Since.Equal(b.Since) }
	if !maps.Equal(record.Offered, standing) || !maps.EqualFunc(record.Pending, waiting, samePending) {
		failures = append(failures, m.updateRecord(func(record *relayRecord) {
			record.Offered = standing
			record.Pending = waiting
		}))
	}
	return errors.Join(failures...)
}

// dueOffers returns the offers of waiting that fall due at now, each waiting since the Since pending maps its slug to.
// Every offer is due once each has waited offerQuietWindow, so offers written minutes apart go out together.
// Once one has waited offerWaitCap, each that has waited offerQuietWindow is due.
func dueOffers(waiting []ReleaseOffer, pending map[string]pendingOffer, now time.Time) []ReleaseOffer {
	quiet, capped := true, false
	for _, offer := range waiting {
		wait := now.Sub(pending[offer.Slug].Since)
		quiet = quiet && wait >= offerQuietWindow
		capped = capped || wait >= offerWaitCap
	}
	if !quiet && !capped {
		return nil
	}
	var due []ReleaseOffer
	for _, offer := range waiting {
		if now.Sub(pending[offer.Slug].Since) >= offerQuietWindow {
			due = append(due, offer)
		}
	}
	return due
}

// offer mails the orch one draft offer listing the offers of due.
// It reads the plan again first, since the orch may have released a draft while the plan was made.
// It leaves out each offer naming a task that is no longer a draft.
// An offer of one release names its slug; an offer of several names none, and its line holds one line per release.
// It returns the offers it mailed, none when it left out every one.
// It returns dobbyengine.ErrNoOrchStrand when no orch strand is recorded.
func (m *Module) offer(due []ReleaseOffer) ([]ReleaseOffer, error) {
	orch, recorded := m.deps.Orch()
	if !recorded {
		return nil, fmt.Errorf("offer the release of the drafts due: %w", dobbyengine.ErrNoOrchStrand)
	}
	plan, err := m.deps.ReleaseOffers()
	if err != nil {
		return nil, fmt.Errorf("read the release offers again to check the offer of the drafts due: %w", err)
	}
	released := func(slug string) bool { return !slices.Contains(plan.Drafts, slug) }
	var kept []ReleaseOffer
	var lines []string
	for _, offer := range due {
		if slices.ContainsFunc(offer.Tasks, released) {
			m.record(offer.Slug, fmt.Sprintf("dropped the draft offer of %s", offer.Slug),
				"a task it names is no longer a draft on the board")
			continue
		}
		kept = append(kept, offer)
		lines = append(lines, offerLine(offer))
	}
	if len(kept) == 0 {
		return nil, nil
	}
	item := Item{Kind: KindDraftOffer, Line: strings.Join(lines, "\n"), Sender: m.deps.Sender}
	if len(kept) == 1 {
		item.Slug = kept[0].Slug
	}
	// The plan offered each release only where the release-draft row gives the orch the release at its own level,
	// so the offer carries the orch instruction whatever level the item's slug, empty for several, would read.
	if err := m.send(item, orch, instructionOf(KindDraftOffer, stopclass.VerdictOrch, true)); err != nil {
		return nil, err
	}
	if len(kept) > 1 {
		for _, offer := range kept {
			m.record(offer.Slug, fmt.Sprintf("offered the draft offer of %s in one batched draft-offer item", offer.Slug),
				"its entries stood unchanged for the quiet window")
		}
	}
	return kept, nil
}

// revisedKey answers the revised times of the entries offer names, as one key: the project, if any, and each task.
// A change that revises one of them changes the key.
func revisedKey(offer ReleaseOffer) string {
	slugs := offer.Tasks
	if offer.Project {
		slugs = append([]string{offer.Slug}, slugs...)
	}
	parts := make([]string, len(slugs))
	for i, slug := range slugs {
		parts[i] = slug + "@" + offer.Revised[slug].UTC().Format(time.RFC3339Nano)
	}
	return strings.Join(parts, " ")
}

// isDigest reports whether value is a digest an older build stored for an offer, which names no slug's revised time.
func isDigest(value string) bool {
	return value != "" && !strings.Contains(value, "@")
}

// offerLine is the line of offer: the task or project that can be released.
// For each task it then names what its depends_on holds and the tasks sharing a module label with it that it lacks.
func offerLine(offer ReleaseOffer) string {
	parts := []string{fmt.Sprintf("draft task %s can be released", offer.Slug)}
	if offer.Project {
		parts[0] = fmt.Sprintf("project %s can be released with its draft member tasks %s", offer.Slug, strings.Join(offer.Tasks, ", "))
	}
	for _, slug := range offer.Tasks {
		if deps := offer.DependsOn[slug]; len(deps) > 0 {
			parts = append(parts, fmt.Sprintf("%s depends on %s", slug, strings.Join(deps, ", ")))
		}
		if waits, found := offer.Waits[slug]; found {
			parts = append(parts, fmt.Sprintf("%s shares a module label with %s, which run or stand released", slug, strings.Join(waits, ", ")))
		}
	}
	return strings.Join(parts, "; ")
}
