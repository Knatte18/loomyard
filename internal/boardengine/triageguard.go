// triageguard.go bounds the board writes of the triage agent's strand to the writes its record opens.
// It holds the triage record the board reads, and the judgment of the strand's net change against it.

package boardengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	flock "github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
)

// TriageRecord is the triage agent's record, which the board judges the triage strand's writes by.
// It stands only while the agent works its listing.
type TriageRecord struct {
	// Strand is the full agent name of the triage strand the record names.
	Strand string `json:"strand"`
	// Listing holds the slugs of the notes the strand works.
	Listing []string `json:"listing"`
	// Releases opens the release write: the strand sets the depends_on of a task it made and releases it.
	Releases bool `json:"releases,omitempty"`
}

// ReadTriageRecord reads the triage record at path under its lock, reporting false when none stands.
func ReadTriageRecord(path string) (TriageRecord, bool, error) {
	return state.ReadJSON[TriageRecord](path, triageRecordLockPath(path))
}

// StartTriageRecord writes the triage record at path that start returns, holding the record's lock while start runs.
// A board write of the strand start launches reads the record under that lock, so it waits until the record stands.
// An error from start writes nothing and is returned.
func StartTriageRecord(path string, start func() (TriageRecord, error)) error {
	return state.UpdateJSON(path, triageRecordLockPath(path), func(TriageRecord, bool) (TriageRecord, error) { return start() })
}

// RemoveTriageRecord removes the triage record at path under its lock; a record that does not stand is no error.
func RemoveTriageRecord(path string) error {
	held, err := flock.AcquireWriteLock(triageRecordLockPath(path))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("lock the triage record: %w", err)
	}
	defer held.Release()
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the triage record: %w", err)
	}
	return nil
}

// triageRecordLockPath returns the lock that guards the triage record at path.
func triageRecordLockPath(path string) string {
	return flock.TrackedFileLockPath(path, triageRecordLockSuffix)
}

// triageRecordLockSuffix is appended to the triage record's path to name the lock that guards it.
const triageRecordLockSuffix = ".lock"

// triageProfiles are the run profiles a task the triage strand creates may name.
var triageProfiles = []string{"light", "solid"}

// triageRecipes are the recipes a task the triage strand creates may name.
var triageRecipes = []string{shedrun.RecipeDarn, shedrun.RecipeMotif}

// triageWrites is the way forward of a triage strand's refusal that names no narrower one.
const triageWrites = "way forward: make only the triage strand's writes: " +
	"a create write that makes one note of the listing a draft darn or motif task with profile light or solid, " +
	"with `lym board merge` folding in other notes of the listing and giving the task a title that covers them all, " +
	"or with `lym board upsert` keeping the note's title, " +
	"a skip write that sets \"triage_skip\" on a note of the listing that carries none, " +
	"or, where the strand's prompt opens it, a release write that sets the depends_on of a task it made " +
	"with `lym board set-deps` and releases it with `lym board set-status`"

// checkTriageStrand refuses a net change from the triage strand that its record does not allow.
// A board with no triage record reader judges nothing and returns "", which is every board but a triage strand's.
// On a pass it returns the strand the record names, which may create the task its create write makes.
// The strand passes only while the record names it, and then only with the writes the record opens.
// A create write makes one note of the listing a draft darn or motif task.
// It may remove other notes of the listing it folds in.
// A skip write sets the triage skip of a note of the listing that carries none.
// A release write is open while the record's Releases is set.
// It sets the depends_on of a draft task of the listing and releases it.
// A project order a merge rewrites to name the created task in place of a removed note passes with the create write.
// renamedFrom is the slug a rename moved, empty for a write that renames none.
// The net change runs from loaded to after, judged once the draft rule has run,
// so the created task's status reads as the write stores it.
func (b *Board) checkTriageStrand(loaded, after []Task, renamedFrom string) (string, error) {
	if b.triageListing == nil {
		return "", nil
	}
	record, found, err := b.triageListing()
	if err != nil {
		return "", fmt.Errorf("the triage strand %s's write cannot be judged, since the triage record does not read: %w; way forward: retry the write", b.strandName, err)
	}
	if !found || record.Strand != b.strandName {
		return "", fmt.Errorf("the triage record does not name the triage strand %s, so it writes nothing to the board; "+
			"way forward: end this strand, since its triage has been concluded", b.strandName)
	}
	if renamedFrom != "" {
		return "", fmt.Errorf("the triage strand %s cannot rename %q; %s", b.strandName, renamedFrom, triageWrites)
	}
	if err := b.judgeTriageChange(record, loaded, after); err != nil {
		return "", err
	}
	return record.Strand, nil
}

// judgeTriageChange refuses the first entry of the net change from loaded to after that the triage record does not allow.
func (b *Board) judgeTriageChange(record TriageRecord, loaded, after []Task) error {
	before := make(map[string]Task, len(loaded))
	for _, task := range loaded {
		before[task.Slug] = task
	}
	afterSlugs := make(map[string]bool, len(after))
	var created []string
	for _, task := range after {
		afterSlugs[task.Slug] = true
		if prior, existed := before[task.Slug]; task.Kind == KindTask && (!existed || prior.Kind != KindTask) {
			created = append(created, task.Slug)
		}
	}
	if len(created) > 1 {
		return fmt.Errorf("the triage strand %s's write makes the tasks %s, and a create write makes one; %s",
			b.strandName, strings.Join(created, ", "), triageWrites)
	}
	createdSlug := ""
	if len(created) == 1 {
		createdSlug = created[0]
	}

	var removed []Task
	var removedSlugs []string
	for _, task := range loaded {
		if afterSlugs[task.Slug] {
			continue
		}
		if err := b.judgeTriageRemove(record, before, task, createdSlug); err != nil {
			return err
		}
		removed = append(removed, task)
		removedSlugs = append(removedSlugs, task.Slug)
	}

	for _, task := range after {
		prior, existed := before[task.Slug]
		if existed && len(changedFields(prior, task)) == 0 && prior.OutsiderText == task.OutsiderText {
			continue
		}
		if existed && isMergeOrderRewrite(prior, task, removedSlugs, createdSlug) {
			continue
		}
		if !slices.Contains(record.Listing, task.Slug) {
			return b.triageOutsideRefusal(record, task.Slug)
		}
		if existed && prior.Kind == KindTask && task.Kind == KindTask {
			if err := b.judgeTriageRelease(record, prior, task); err != nil {
				return err
			}
			continue
		}
		if !existed || prior.Kind != KindNote {
			return b.triageGoneRefusal(task.Slug)
		}
		var err error
		switch task.Kind {
		case KindTask:
			err = b.judgeTriageCreate(before, prior, task, removed)
		case KindNote:
			err = b.judgeTriageSkip(prior, task)
		default:
			err = fmt.Errorf("the triage strand %s cannot make %q a %s; %s", b.strandName, task.Slug, task.Kind, triageWrites)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// judgeTriageRemove refuses the removal of task unless it is a note of the listing without outsider text.
// A note that waits on an open note of before, the entries ahead of the write, stays a note.
// The write must create the task the note folds into, createdSlug, which is empty for a write that creates none.
func (b *Board) judgeTriageRemove(record TriageRecord, before map[string]Task, task Task, createdSlug string) error {
	switch {
	case !slices.Contains(record.Listing, task.Slug):
		return b.triageOutsideRefusal(record, task.Slug)
	case task.Kind != KindNote:
		return b.triageGoneRefusal(task.Slug)
	case task.OutsiderText:
		return b.triageWaitsRefusal(task.Slug, "carries outsider_text")
	case waitedNote(before, task.DependsOn) != "":
		return b.triageWaitsRefusal(task.Slug, fmt.Sprintf("waits on the note %q", waitedNote(before, task.DependsOn)))
	case createdSlug == "":
		return fmt.Errorf("the triage strand %s cannot remove %q with no task made in the same write; %s", b.strandName, task.Slug, triageWrites)
	}
	return nil
}

// judgeTriageCreate refuses the create write that makes the listed note prior the task task and folds in removed.
// It passes a draft darn or motif task of an allowed profile that changes only what a create write may.
// A motif task with no stated reason is refused when any note it is made from is a bug or enhancement.
// The labels the write leaves on the task do not change that.
// A note that waits on an open note of before, the entries ahead of the write, stays a note;
// a wait on any other entry the task carries on, and the queue holds the task until that entry lands.
// Its body, labels, kind, recipe, profile and status may change.
// Its title may change when the write folds in other notes, so a bundle's title can cover them all.
// Its issues may grow by the removed notes' issues, and its depends_on by the removed notes' depends_on.
// Its priority may be cleared, and its project may stay or take the project of a removed note.
func (b *Board) judgeTriageCreate(before map[string]Task, prior, task Task, removed []Task) error {
	if prior.Parked != "" {
		return b.triageWaitsRefusal(task.Slug, "is parked")
	}
	if task.OutsiderText {
		return b.triageWaitsRefusal(task.Slug, "carries outsider_text")
	}
	if note := waitedNote(before, prior.DependsOn); note != "" {
		return b.triageWaitsRefusal(task.Slug, fmt.Sprintf("waits on the note %q", note))
	}
	if !slices.Contains(triageRecipes, task.Recipe) || !slices.Contains(triageProfiles, task.Profile) {
		return fmt.Errorf("the triage strand %s's task %q must take recipe %s and profile %s, not recipe %q and profile %q; %s",
			b.strandName, task.Slug, strings.Join(triageRecipes, " or "), strings.Join(triageProfiles, " or "), task.Recipe, task.Profile, triageWrites)
	}
	if task.Recipe == shedrun.RecipeMotif && task.MotifReason == "" && (isBugOrEnhancement(prior) || slices.ContainsFunc(removed, isBugOrEnhancement)) {
		return fmt.Errorf("the triage strand %s cannot make %q a %s task, since a note of it carries the %s or %s label with no %s; "+
			"way forward: give it recipe %s, or leave it a note and report to the orch that it needs a Discussion, with your reason",
			b.strandName, task.Slug, shedrun.RecipeMotif, LabelBug, LabelEnhancement, MotifReasonKey, shedrun.RecipeDarn)
	}
	if !isDraft(task) {
		return fmt.Errorf("the triage strand %s's task %q must read %s, not %q; way forward: leave the status unset, so the board drafts the task",
			b.strandName, task.Slug, StatusDraft, statusText(task.Status))
	}
	carried := slices.Clone(prior.Issues)
	waits := slices.Clone(prior.DependsOn)
	projects := []string{prior.Project}
	for _, note := range removed {
		carried = append(carried, note.Issues...)
		waits = append(waits, note.DependsOn...)
		if note.Project != "" {
			projects = append(projects, note.Project)
		}
	}
	for _, field := range changedFields(prior, task) {
		switch {
		case slices.Contains([]string{"kind", "body", "labels", "recipe", "profile", "status"}, field):
		case field == "title" && len(removed) > 0:
		case field == "issues" && sameIssues(task.Issues, carried):
		case field == "depends_on" && !slices.ContainsFunc(task.DependsOn, func(dep string) bool { return !slices.Contains(waits, dep) }):
		case field == "priority" && task.Priority == "":
		case field == "project" && slices.Contains(projects, task.Project):
		default:
			return fmt.Errorf("the triage strand %s cannot change the %s of %q in a create write; %s", b.strandName, field, task.Slug, triageWrites)
		}
	}
	return nil
}

// judgeTriageRelease refuses a change to prior, a task of the listing, unless it is the release write the record opens.
// That write changes only a draft task's depends_on and its status, the status from draft to released.
// It never releases a task labelled feature, whose release stays the operator's.
func (b *Board) judgeTriageRelease(record TriageRecord, prior, task Task) error {
	if !record.Releases {
		return fmt.Errorf("the triage strand %s cannot change the task %q, since the tasks of its line stay drafts; "+
			"way forward: leave the task as it stands, for the orch to set its depends_on and release it", b.strandName, task.Slug)
	}
	for _, field := range changedFields(prior, task) {
		switch field {
		case "released":
		case "depends_on":
			if !isDraft(prior) {
				return fmt.Errorf("the triage strand %s cannot change the depends_on of %q, which is no longer a draft; "+
					"way forward: leave a task that is no longer a draft as it stands", b.strandName, task.Slug)
			}
		case "status":
			if !isDraft(prior) || task.Status != nil {
				return fmt.Errorf("the triage strand %s cannot set the status of %q from %q to %q; "+
					"way forward: release a draft task with a null status, and leave any other status as it stands",
					b.strandName, task.Slug, statusText(prior.Status), statusText(task.Status))
			}
			if slices.Contains(task.Labels, LabelFeature) {
				return fmt.Errorf("the triage strand %s cannot release %q, which carries the %s label, since the operator releases such a task; "+
					"way forward: leave it a draft", b.strandName, task.Slug, LabelFeature)
			}
		default:
			return fmt.Errorf("the triage strand %s cannot change the %s of the task %q; %s", b.strandName, field, task.Slug, triageWrites)
		}
	}
	return nil
}

// waitedNote returns the first slug of dependsOn that names an open note of entries, empty when none does.
// A task made from a note that waits on a note would wait on work no run does.
func waitedNote(entries map[string]Task, dependsOn []string) string {
	for _, dep := range dependsOn {
		if entry, held := entries[dep]; held && entry.Kind == KindNote && !IsDoneStatus(entry.Status) {
			return dep
		}
	}
	return ""
}

// judgeTriageSkip refuses a change to the listed note prior unless it only sets a triage skip.
// The note must carry none before the write.
func (b *Board) judgeTriageSkip(prior, task Task) error {
	fields := changedFields(prior, task)
	if !slices.Equal(fields, []string{TriageSkipKey}) {
		return fmt.Errorf("the triage strand %s cannot change the %s of the note %q; %s", b.strandName, strings.Join(fields, ", "), task.Slug, triageWrites)
	}
	if prior.TriageSkip != "" {
		return fmt.Errorf("the triage strand %s cannot change the triage_skip %q the note %q already carries; "+
			"way forward: leave a note that already carries a triage_skip as it stands", b.strandName, prior.TriageSkip, task.Slug)
	}
	return nil
}

// isMergeOrderRewrite reports whether the only change from prior to task is the order a merge writes.
// That merge removes removedSlugs and keeps createdSlug.
func isMergeOrderRewrite(prior, task Task, removedSlugs []string, createdSlug string) bool {
	return createdSlug != "" && slices.Equal(changedFields(prior, task), []string{"order"}) &&
		slices.Equal(task.Order, mergedOrder(prior.Order, removedSlugs, createdSlug))
}

// sameIssues reports whether got and want hold the same issue numbers, in any order and counting each once.
func sameIssues(got, want []int) bool {
	return slices.Equal(slices.Compact(slices.Sorted(slices.Values(got))), slices.Compact(slices.Sorted(slices.Values(want))))
}

// triageOutsideRefusal is the refusal of a triage strand's write to slug, which is no note of the record's listing.
func (b *Board) triageOutsideRefusal(record TriageRecord, slug string) error {
	return fmt.Errorf("the triage strand %s cannot write %q, which is no note of its listing (%s); %s",
		b.strandName, slug, strings.Join(record.Listing, ", "), triageWrites)
}

// triageGoneRefusal is the refusal of a triage strand's write to the listed slug, no longer a note on the board.
func (b *Board) triageGoneRefusal(slug string) error {
	return fmt.Errorf("the triage strand %s's listed note %q is no longer a note on the board; "+
		"way forward: leave it out of the write and report it `gone`", b.strandName, slug)
}

// triageWaitsRefusal is the refusal of a create write bundling the listed note slug, which reason keeps out.
func (b *Board) triageWaitsRefusal(slug, reason string) error {
	return fmt.Errorf("the triage strand %s cannot bundle the note %q into a task, since it %s; "+
		"way forward: leave the note out of the bundle and report it `waits`", b.strandName, slug, reason)
}
