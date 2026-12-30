// release.go holds the module's offer of the releasable draft tasks under its worktree to the orch,
// from the plan `lym board release-offers` prints, and the module's cache, which records what it offered.

package autonomyengine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// offerQuietWindow is how long no waiting offer's entries may change before the module mails the waiting offers together.
// The orch often writes a fresh draft several times and releases it within minutes,
// and an offer mailed at the first write is stale by the time the orch reads it.
const offerQuietWindow = 10 * time.Minute

// offerWaitCap is the longest one offer waits for every waiting offer to stand unchanged for the quiet window.
// It stops a draft edited without end from holding back the rest.
const offerWaitCap = 3 * offerQuietWindow

// planInterval is the least time between two reads of the release offers by the module's timers, each a lym child.
const planInterval = time.Minute

// draftOfferKind is the kind of the item that offers the orch releasable drafts, one line each.
const draftOfferKind = "draft-offer"

// statusDraft, kindTask and kindNote are the board's draft status and two of its kinds, as `lym board get` prints them.
const (
	statusDraft = "draft"
	kindTask    = "task"
	kindNote    = "note"
)

// cache is the module's tolerant record under its directory: the offers it made, its intake memory and its tidy removals.
type cache struct {
	// Offered maps the slug of each draft offer the orch was mailed to the revised key of its entries then,
	// so an offer goes out again only once one of its entries is revised.
	Offered map[string]string `json:"offered,omitempty"`
	// Pending maps the slug of each draft offer that waits to be mailed to its revised key and the start of its wait.
	Pending map[string]pendingOffer `json:"pending_offers,omitempty"`
	// Settled maps the slug of each draft a triage agent made to when the agent settled its line.
	Settled map[string]time.Time `json:"settled_drafts,omitempty"`
	// Intake is the intake timer's memory.
	Intake intakeMemory `json:"intake,omitzero"`
	// Tidy maps the path of each board-tidy report the module settled, or took removals of, to what it did with it.
	// A settled report's entry stays until its file is gone.
	Tidy map[string]tidyMemory `json:"tidy,omitempty"`
}

// pendingOffer is an offer the module has not yet mailed for its entries as they stand, and the start of its wait.
type pendingOffer struct {
	// Revised is the revised key of the offer's entries as last read.
	// Its JSON key keeps the name an older build wrote it under.
	Revised string `json:"fingerprint"`
	// Since is the tick that first read the entries as Revised holds them.
	Since time.Time `json:"since"`
}

// releaseOffer is one release the plan offers the orch: a draft task on its own, or a project with every draft member.
type releaseOffer struct {
	// Slug is the entry the release would name: the task, or the project.
	Slug string `json:"slug"`
	// Project reports that Slug is a project, whose release releases Tasks with it.
	Project bool `json:"project,omitempty"`
	// Tasks are the draft tasks the release would release, in store order.
	Tasks []string `json:"tasks"`
	// DependsOn maps a task of Tasks to its depends_on, and a task with none is absent.
	DependsOn map[string][]string `json:"depends_on,omitempty"`
	// Waits maps a task of Tasks to the tasks that run or stand released and overlap it by paths.
	// A task sharing a module label with it stands in where either records no paths.
	Waits map[string][]string `json:"waits,omitempty"`
	// Yielding maps a bug of Tasks to the released enhancements that overlap it and are to wait on it.
	Yielding map[string][]string `json:"yielding,omitempty"`
	// DraftWaits maps a task of Tasks to the drafts of the plan's offers on its paths that it is to wait on.
	DraftWaits map[string][]string `json:"draft_waits,omitempty"`
	// DirectoryWaits maps a task of Tasks to those of its Waits, Yielding and DraftWaits that rest on a directory alone.
	DirectoryWaits map[string][]string `json:"directory_waits,omitempty"`
	// Revised maps Slug and each task of Tasks to its revised time, the change that offers the release again.
	Revised map[string]time.Time `json:"revised"`
}

// releasePlan is the plan `lym board release-offers` prints.
type releasePlan struct {
	// Offers are the releases the orch is offered, in store order.
	Offers []releaseOffer `json:"offers"`
	// Drafts holds every slug on the board that names a draft task, or a project with a draft member task.
	Drafts []string `json:"drafts"`
	// Parked holds each slug of Drafts that a park holds, the draft itself or a draft member.
	Parked []string `json:"parked"`
}

// TriageSettled tells the module that a triage agent settled its line at at, having made the draft tasks of slugs.
// It returns those of slugs that the release plan offers as it reads now.
// The next tick reads the release plan afresh and offers those drafts without the quiet window.
// A draft revised after at waits for the window like any other.
// It is safe for concurrent use.
func (m *Module) TriageSettled(ctx context.Context, slugs []string, at time.Time) (offered []string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.plannedAt = time.Time{}
	err = m.updateCache(func(c *cache) {
		if c.Settled == nil {
			c.Settled = map[string]time.Time{}
		}
		for _, slug := range slugs {
			c.Settled[slug] = at
		}
	})
	if err != nil {
		return nil, err
	}
	plan, err := m.readPlan(ctx)
	if err != nil {
		return nil, err
	}
	for _, slug := range slugs {
		if slices.ContainsFunc(plan.Offers, func(offer releaseOffer) bool { return slices.Contains(offer.Tasks, slug) }) {
			offered = append(offered, slug)
		}
	}
	return offered, nil
}

// offerDrafts mails the orch, at now, one draft offer listing every due releasable draft under the module's worktree.
// A call soon after the last read of the plan does nothing.
// It writes no release: the orch judges each offer.
// An offer of drafts a triage agent settled is due at once and holds back no other.
// The other waiting offers fall due together once none has changed for the quiet window, as the module's ticks read them.
// A write within the window starts its offer's wait again and mails nothing,
// so a draft the orch edits or releases soon after writing it is offered once, or not at all.
// Once one offer has waited the wait cap, every waiting offer whose own wait has reached the window goes out,
// so a draft edited without end holds back no other.
// An offer the cache holds for the entries as they stand now goes out once;
// an entry whose revised time changes is offered again, once the window has passed over the change.
// An offer, offered or waiting, leaves the cache once its slug names no draft task or project with draft members.
// One that stops qualifying for a while, such as on a failed level read, is thus not mailed again unchanged,
// and its wait is not started again.
// A park drops the wait of a draft it holds, itself or a project member, so an unpark starts the wait afresh.
// An offer naming a task released while the plan was made is left out as the offer is mailed, and not recorded,
// so the next tick plans what is left of it.
// A failed read of the plan is tried again at the next read.
// An offer that does not reach the orch is not recorded, so the next read makes it again with no new wait.
func (m *Module) offerDrafts(ctx context.Context, now time.Time) error {
	if !m.plannedAt.IsZero() && now.Sub(m.plannedAt) < planInterval {
		return nil
	}
	m.plannedAt = now
	plan, err := m.readPlan(ctx)
	if err != nil {
		return err
	}
	stored, _, err := state.ReadJSON[cache](m.deps.Paths.CachePath, m.deps.Paths.CacheLockPath)
	if err != nil {
		return fmt.Errorf("read the offers' cache: %w", err)
	}

	standing := map[string]string{}
	waiting := map[string]pendingOffer{}
	planned := map[string]bool{}
	var unoffered []releaseOffer
	var failures []error
	for _, offer := range plan.Offers {
		planned[offer.Slug] = true
		revised := revisedKey(offer)
		if key, held := stored.Offered[offer.Slug]; held && key == revised {
			standing[offer.Slug] = revised
			continue
		}
		pending, found := stored.Pending[offer.Slug]
		if !found || pending.Revised != revised {
			pending = pendingOffer{Revised: revised, Since: now}
		}
		waiting[offer.Slug] = pending
		unoffered = append(unoffered, offer)
	}
	if due := dueOffers(unoffered, waiting, stored.Settled, now); len(due) > 0 {
		mailed, err := m.offer(ctx, due)
		failures = append(failures, err)
		for _, offer := range mailed {
			standing[offer.Slug] = waiting[offer.Slug].Revised
			delete(waiting, offer.Slug)
		}
	}
	for slug, revised := range stored.Offered {
		if _, set := standing[slug]; !set && slices.Contains(plan.Drafts, slug) {
			standing[slug] = revised
		}
	}
	for slug, pending := range stored.Pending {
		if !planned[slug] && slices.Contains(plan.Drafts, slug) && !slices.Contains(plan.Parked, slug) {
			waiting[slug] = pending
		}
	}
	settled := maps.Clone(stored.Settled)
	maps.DeleteFunc(settled, func(slug string, _ time.Time) bool { return !slices.Contains(plan.Drafts, slug) })
	samePending := func(a, b pendingOffer) bool { return a.Revised == b.Revised && a.Since.Equal(b.Since) }
	if !maps.Equal(stored.Offered, standing) || !maps.EqualFunc(stored.Pending, waiting, samePending) || len(settled) != len(stored.Settled) {
		failures = append(failures, m.updateCache(func(c *cache) { c.Offered, c.Pending, c.Settled = standing, waiting, settled }))
	}
	return errors.Join(failures...)
}

// readPlan runs `lym board release-offers` and returns the plan it prints.
// A changed board or setting reaches the next read.
func (m *Module) readPlan(ctx context.Context) (releasePlan, error) {
	var envelope struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		releasePlan
	}
	if err := m.deps.Verb(ctx, &envelope, "board", "release-offers"); err != nil {
		return releasePlan{}, fmt.Errorf("read the release offers: %w", err)
	}
	if !envelope.OK {
		return releasePlan{}, fmt.Errorf("read the release offers: %s", envelope.Error)
	}
	return envelope.releasePlan, nil
}

// isDraftTask runs `lym board get` on slug and reports whether it names a task in draft.
func (m *Module) isDraftTask(ctx context.Context, slug string) (bool, error) {
	var envelope struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Task  *struct {
			Kind   string  `json:"kind"`
			Status *string `json:"status"`
		} `json:"task"`
	}
	if err := m.deps.Verb(ctx, &envelope, "board", "get", slug); err != nil {
		return false, fmt.Errorf("read the draft %s: %w", slug, err)
	}
	if !envelope.OK {
		return false, fmt.Errorf("read the draft %s: %s", slug, envelope.Error)
	}
	task := envelope.Task
	return task != nil && task.Kind == kindTask && task.Status != nil && *task.Status == statusDraft, nil
}

// dueOffers returns the offers of waiting that fall due at now, each waiting since the Since pending maps its slug to.
// An offer triage settled, by the settle times settled maps its drafts to, is due at once.
// The others are due once each of them has waited the quiet window, so offers written minutes apart go out together.
// Once one has waited the wait cap, each that has waited the quiet window is due.
func dueOffers(waiting []releaseOffer, pending map[string]pendingOffer, settled map[string]time.Time, now time.Time) []releaseOffer {
	quiet, capped := true, false
	for _, offer := range waiting {
		if triageSettled(offer, settled, now) {
			continue
		}
		wait := now.Sub(pending[offer.Slug].Since)
		quiet = quiet && wait >= offerQuietWindow
		capped = capped || wait >= offerWaitCap
	}
	var due []releaseOffer
	for _, offer := range waiting {
		waited := (quiet || capped) && now.Sub(pending[offer.Slug].Since) >= offerQuietWindow
		if waited || triageSettled(offer, settled, now) {
			due = append(due, offer)
		}
	}
	return due
}

// triageSettled reports whether offer holds a draft triage settled and nothing another session may still be writing.
// settled maps each draft triage made to the time it settled.
// Each draft triage made must stand unrevised since its settle time.
// Every other entry must stand unrevised for the quiet window before now.
func triageSettled(offer releaseOffer, settled map[string]time.Time, now time.Time) bool {
	holdsSettled := false
	for slug, revised := range offer.Revised {
		at, made := settled[slug]
		switch {
		case made && !revised.After(at):
			holdsSettled = true
		case now.Sub(revised) < offerQuietWindow:
			return false
		}
	}
	return holdsSettled
}

// offer mails the orch one draft offer listing the offers of due.
// It leaves out each offer naming a task that is no longer a draft, since the orch may have released it meanwhile.
// An offer of one release names its slug; an offer of several names none, and its line holds one line per release.
// It returns the offers it mailed, none when it left out every one.
func (m *Module) offer(ctx context.Context, due []releaseOffer) ([]releaseOffer, error) {
	orch, recorded := m.deps.Orch()
	if !recorded {
		return nil, errors.New("offer the release of the drafts due: no orch strand is recorded")
	}
	var kept []releaseOffer
	var drafts []string
	for _, offer := range due {
		released := ""
		for _, slug := range offer.Tasks {
			draft, err := m.isDraftTask(ctx, slug)
			if err != nil {
				return nil, err
			}
			if !draft {
				released = slug
				break
			}
		}
		if released != "" {
			m.record(offer.Slug, fmt.Sprintf("dropped the draft offer of %s", offer.Slug),
				fmt.Sprintf("its task %s is no longer a draft on the board", released))
			continue
		}
		kept = append(kept, offer)
		drafts = append(drafts, offer.Tasks...)
	}
	if len(kept) == 0 {
		return nil, nil
	}
	lines := make([]string, len(kept))
	for i, offer := range kept {
		lines[i] = offerLine(offer, drafts)
	}
	it := item{kind: draftOfferKind, line: strings.Join(lines, "\n")}
	if len(kept) == 1 {
		it.slug = kept[0].Slug
	}
	// The plan offered each release only where the release-draft row gives the orch the release at its own level,
	// so the offer carries the orch instruction.
	if err := m.mail(it, orch, stopclass.VerdictOrch); err != nil {
		return nil, err
	}
	if len(kept) > 1 {
		for _, offer := range kept {
			m.record(offer.Slug, fmt.Sprintf("offered the draft offer of %s in one batched draft-offer item", offer.Slug),
				"triage settled its drafts, or its entries stood unchanged for the quiet window")
		}
	}
	return kept, nil
}

// revisedKey answers the revised times of the entries offer names, as one key: the project, if any, and each task.
// A change that revises one of them changes the key.
func revisedKey(offer releaseOffer) string {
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

// offerLine returns the line of offer, which names the task or project that can be released.
// For each task it then names what its depends_on holds and the tasks overlapping it that it lacks.
// It also names the enhancements that are to wait on it, and the drafts it is to wait on.
// drafts holds the draft tasks of the whole mail, and a wait on any other draft is left out.
// Each name whose overlap rests on a directory alone is marked so.
func offerLine(offer releaseOffer, drafts []string) string {
	parts := []string{fmt.Sprintf("draft task %s can be released", offer.Slug)}
	if offer.Project {
		parts[0] = fmt.Sprintf("project %s can be released with its draft member tasks %s", offer.Slug, strings.Join(offer.Tasks, ", "))
	}
	for _, slug := range offer.Tasks {
		marked := func(names []string) string {
			words := make([]string, len(names))
			for i, name := range names {
				words[i] = name
				if slices.Contains(offer.DirectoryWaits[slug], name) {
					words[i] += " (by a directory alone)"
				}
			}
			return strings.Join(words, ", ")
		}
		if deps := offer.DependsOn[slug]; len(deps) > 0 {
			parts = append(parts, fmt.Sprintf("%s depends on %s", slug, strings.Join(deps, ", ")))
		}
		if waits, found := offer.Waits[slug]; found {
			parts = append(parts, fmt.Sprintf("%s overlaps %s, which run or stand released", slug, marked(waits)))
		}
		if yielding, found := offer.Yielding[slug]; found {
			parts = append(parts, fmt.Sprintf("%s is to be waited on by the overlapping enhancements %s", slug, marked(yielding)))
		}
		offered := slices.DeleteFunc(slices.Clone(offer.DraftWaits[slug]), func(name string) bool { return !slices.Contains(drafts, name) })
		if len(offered) > 0 {
			parts = append(parts, fmt.Sprintf("%s is to wait on the drafts of this offer %s", slug, marked(offered)))
		}
	}
	return strings.Join(parts, "; ")
}
