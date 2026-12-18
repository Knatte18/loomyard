// release.go holds the module's offer of the releasable draft tasks under its worktree to the orch.
// It reads the plan `lym board release-offers` prints, keeps what it offered in its cache, and mails the offers.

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

// offerWaitCap is the longest one offer waits for every waiting offer to stand unchanged for offerQuietWindow.
// It stops a draft edited without end from holding back the rest.
const offerWaitCap = 3 * offerQuietWindow

// planInterval is the least time between two reads of the release offers, each a lym child.
const planInterval = time.Minute

// draftOfferKind is the kind of the item that offers the orch releasable drafts, one line each.
const draftOfferKind = "draft-offer"

// unreadKey is the key the relay's takeover stores for an offer the module has not yet read the entries of.
// Like a digest an older build stored, it names no slug's revised time, so the next read converts it.
const unreadKey = "taken-over"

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
	// Intake is the intake timer's memory.
	Intake intakeMemory `json:"intake,omitzero"`
	// Tidy maps the path of each board-tidy report the module took removals of to what it did with them.
	// A mailed report's entry stays until its file is gone.
	Tidy map[string]tidyMemory `json:"tidy,omitempty"`
}

// pendingOffer is an offer the module has not yet mailed for its entries as they stand, and the start of its wait.
type pendingOffer struct {
	// Revised is the revised key of the offer's entries as last read.
	// Its JSON key keeps the name of the digest an older build stored there, which the next read converts.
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

// TakeOverOffers records in the cache under paths the draft offers an older build's relay record held:
// each slug of offered as offered, and each slug of pending as waiting since the time it maps to.
// Each is recorded under a key the module's next read of the plan converts to the entries' revised times,
// so the module offers no standing draft again and keeps each wait's start.
// An offer the cache already holds is kept as it stands.
func TakeOverOffers(paths Paths, offered []string, pending map[string]time.Time) error {
	err := state.UpdateJSON(paths.CachePath, paths.CacheLockPath, func(current cache, _ bool) (cache, error) {
		if current.Offered == nil {
			current.Offered = map[string]string{}
		}
		for _, slug := range offered {
			if _, kept := current.Offered[slug]; !kept {
				current.Offered[slug] = unreadKey
			}
		}
		if current.Pending == nil {
			current.Pending = map[string]pendingOffer{}
		}
		for slug, since := range pending {
			if _, kept := current.Pending[slug]; !kept {
				current.Pending[slug] = pendingOffer{Revised: unreadKey, Since: since}
			}
		}
		return current, nil
	})
	if err != nil {
		return fmt.Errorf("record the taken-over draft offers: %w", err)
	}
	return nil
}

// offerDrafts mails the orch, at now, one draft offer listing every due releasable draft under the module's worktree.
// It reads the plan at most once per planInterval, and writes no release: the orch judges each offer.
// Every waiting offer falls due together once none has changed for offerQuietWindow, as the module's ticks read them.
// A write within the window starts its offer's wait again and mails nothing,
// so a draft the orch edits or releases soon after writing it is offered once, or not at all.
// Once one offer has waited offerWaitCap, every waiting offer whose own wait has reached the window goes out,
// so a draft edited without end holds back no other.
// An offer the cache holds for the entries as they stand now goes out once;
// an entry whose revised time changes is offered again, once the window has passed over the change.
// A key stored before the entries were read is converted to the revised key the first read gives,
// so no standing draft is offered again.
// An offer, offered or waiting, leaves the cache once its slug names no draft task or project with draft members.
// One that stops qualifying for a while, such as on a failed level read, is thus not mailed again unchanged,
// and its wait is not started again.
// A park drops the wait of a draft it holds, itself or a project member, so an unpark starts the wait afresh.
// An offer naming a task released while the plan was made is left out as the offer is mailed, and not recorded,
// so the next tick plans what is left of it.
// A plan that does not read fails the step, and the next read tries again.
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
		if key, held := stored.Offered[offer.Slug]; held && (key == revised || isUnread(key)) {
			standing[offer.Slug] = revised
			continue
		}
		pending, found := stored.Pending[offer.Slug]
		if found && isUnread(pending.Revised) {
			pending.Revised = revised
		}
		if !found || pending.Revised != revised {
			pending = pendingOffer{Revised: revised, Since: now}
		}
		waiting[offer.Slug] = pending
		unoffered = append(unoffered, offer)
	}
	if due := dueOffers(unoffered, waiting, now); len(due) > 0 {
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
	samePending := func(a, b pendingOffer) bool { return a.Revised == b.Revised && a.Since.Equal(b.Since) }
	if !maps.Equal(stored.Offered, standing) || !maps.EqualFunc(stored.Pending, waiting, samePending) {
		failures = append(failures, m.updateCache(func(c *cache) { c.Offered, c.Pending = standing, waiting }))
	}
	return errors.Join(failures...)
}

// readPlan runs `lym board release-offers` and returns the plan it prints.
// The verb reads the board and the levels at each run, so a changed board or setting reaches the next read.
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
// Every offer is due once each has waited offerQuietWindow, so offers written minutes apart go out together.
// Once one has waited offerWaitCap, each that has waited offerQuietWindow is due.
func dueOffers(waiting []releaseOffer, pending map[string]pendingOffer, now time.Time) []releaseOffer {
	quiet, capped := true, false
	for _, offer := range waiting {
		wait := now.Sub(pending[offer.Slug].Since)
		quiet = quiet && wait >= offerQuietWindow
		capped = capped || wait >= offerWaitCap
	}
	if !quiet && !capped {
		return nil
	}
	var due []releaseOffer
	for _, offer := range waiting {
		if now.Sub(pending[offer.Slug].Since) >= offerQuietWindow {
			due = append(due, offer)
		}
	}
	return due
}

// offer mails the orch one draft offer listing the offers of due.
// It first reads each task of each offer with `lym board get`, since the orch may have released a draft meanwhile.
// It leaves out each offer naming a task that is no longer a draft.
// An offer of one release names its slug; an offer of several names none, and its line holds one line per release.
// It returns the offers it mailed, none when it left out every one.
// A read that fails mails nothing and returns the error, so the next read offers them again.
func (m *Module) offer(ctx context.Context, due []releaseOffer) ([]releaseOffer, error) {
	orch, recorded := m.deps.Orch()
	if !recorded {
		return nil, errors.New("offer the release of the drafts due: no orch strand is recorded")
	}
	var kept []releaseOffer
	var lines []string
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
		lines = append(lines, offerLine(offer))
	}
	if len(kept) == 0 {
		return nil, nil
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
				"its entries stood unchanged for the quiet window")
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

// isUnread reports whether key was stored before the module read the offer's entries, and names no slug's revised time:
// a digest an older build stored, or the key the relay's takeover stored.
func isUnread(key string) bool {
	return key != "" && !strings.Contains(key, "@")
}

// offerLine is the line of offer: the task or project that can be released.
// For each task it then names what its depends_on holds and the tasks overlapping it that it lacks.
func offerLine(offer releaseOffer) string {
	parts := []string{fmt.Sprintf("draft task %s can be released", offer.Slug)}
	if offer.Project {
		parts[0] = fmt.Sprintf("project %s can be released with its draft member tasks %s", offer.Slug, strings.Join(offer.Tasks, ", "))
	}
	for _, slug := range offer.Tasks {
		if deps := offer.DependsOn[slug]; len(deps) > 0 {
			parts = append(parts, fmt.Sprintf("%s depends on %s", slug, strings.Join(deps, ", ")))
		}
		if waits, found := offer.Waits[slug]; found {
			parts = append(parts, fmt.Sprintf("%s overlaps %s, which run or stand released", slug, strings.Join(waits, ", ")))
		}
	}
	return strings.Join(parts, "; ")
}
