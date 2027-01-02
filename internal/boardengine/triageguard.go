// triageguard.go bounds the board writes of the triage agent's strand to the writes its record opens.
// It holds the triage record the board reads, and the judgment of the strand's net change against it.

package boardengine

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/shedrun"
)

// TriageRecord is the triage agent's record of its strand, which the board reads to judge the strand's writes.
// The record stands from the agent's start until its conclusion.
type TriageRecord struct {
	// Strand is the full agent name of the triage strand the record names.
	Strand string
	// Listing holds the slugs of the notes the strand works.
	Listing []string
	// Releases opens the release write: the strand sets the depends_on of a task it made and releases it.
	// With it the strand may also have an overlapping enhancement task wait on a bug task it made.
	Releases bool
	// Ended reports that the agent's conclusion has ended the strand, which then writes nothing.
	Ended bool
}

// triageProfiles are the run profiles a task the triage strand creates may name.
var triageProfiles = []string{"speed", "lean", "light", "solid"}

// triageRecipes are the recipes a task the triage strand creates may name.
var triageRecipes = []string{shedrun.RecipeDarn, shedrun.RecipeMotif}

// triageWrites is the way forward of a triage strand's refusal that names no narrower one.
const triageWrites = "way forward: make only the triage strand's writes: " +
	"a create write that makes one note of the listing a draft darn or motif task with profile speed, lean, light or solid, " +
	"with `lym board merge` folding in other notes of the listing and giving the task a title that covers them all, " +
	"or with `lym board upsert` keeping the note's title, " +
	"a skip write that sets \"triage_skip\" on a note of the listing that carries none, " +
	"a mark write that sets \"goal_need\" to can_wait on an unmarked note of the listing under an approved goal, " +
	"or, where the strand's prompt opens it, a release write that sets the depends_on of a task it made " +
	"with `lym board set-deps` and releases it with `lym board set-status`, " +
	"or that adds a bug task it made to the depends_on of an overlapping enhancement task no run holds"

// checkTriageStrand refuses a net change from the triage strand that its record does not allow.
// It returns "" and no error when the board has no triage record reader.
// On a pass it returns the strand the record names.
// The strand passes only while the record names it and does not mark it ended.
// renamedFrom, the slug a rename moved, must be empty, since a triage strand renames no note.
// The write then passes only with the writes the record opens:
// a create write that makes one note of the listing a draft darn or motif task,
// which may remove other notes of the listing it folds in;
// a skip write that sets the triage skip of a note of the listing that carries none;
// a mark write that marks an unmarked note of the listing under an approved goal as one that can wait;
// and, while the record's Releases is set,
// a release write that sets the depends_on of a draft task of the listing and releases it,
// or that has an overlapping enhancement task wait on a bug task of the listing.
// A project order a merge rewrites to name the created task in place of a removed note passes with the create write.
// loaded holds the entries before the write, and after the entries the write stores.
// The status of a created task is judged as the write stores it.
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
	if record.Ended {
		return "", fmt.Errorf("the triage record marks the triage strand %s ended, so it writes nothing to the board; "+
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

	goals := newGoals(loaded)
	for _, task := range after {
		prior, existed := before[task.Slug]
		if existed && len(changedFields(prior, task)) == 0 && prior.OutsiderText == task.OutsiderText {
			continue
		}
		if existed && isMergeOrderRewrite(prior, task, removedSlugs, createdSlug) {
			continue
		}
		if !slices.Contains(record.Listing, task.Slug) {
			if existed && b.onlyYieldsToListedBugs(record, prior, task, after) {
				continue
			}
			return b.triageOutsideRefusal(record, task.Slug)
		}
		if existed && prior.Kind == KindTask && task.Kind == KindTask {
			if err := b.judgeTriageRelease(record, prior, task, goals.Approved(task.Slug)); err != nil {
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
			err = b.judgeTriageMark(prior, task, goals.Approved(task.Slug))
		default:
			err = fmt.Errorf("the triage strand %s cannot make %q a %s; %s", b.strandName, task.Slug, task.Kind, triageWrites)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// onlyYieldsToListedBugs reports whether the change from prior to task only has it wait on bug tasks of the listing.
// The entry must be an open enhancement task outside the listing, and each of those bugs must overlap it.
// after holds the entries the write stores, and the record must open the release write.
func (b *Board) onlyYieldsToListedBugs(record TriageRecord, prior, task Task, after []Task) bool {
	if !record.Releases || !isOpenTask(prior) || !slices.Equal(changedFields(prior, task), []string{"depends_on"}) ||
		slices.ContainsFunc(prior.DependsOn, func(dep string) bool { return !slices.Contains(task.DependsOn, dep) }) {
		return false
	}
	entries, pathsOf := tasksBySlug(after), b.expectedPaths()
	return !slices.ContainsFunc(task.DependsOn, func(dep string) bool {
		if slices.Contains(prior.DependsOn, dep) {
			return false
		}
		bug := entries[dep]
		return !slices.Contains(record.Listing, dep) || !isOpenTask(bug) || !YieldsTo(task, bug) ||
			!ExpectedOverlap(pathsOf(task), pathsOf(bug), ModuleLabels(task, b.vocab), ModuleLabels(bug, b.vocab)).Found()
	})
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

// judgeTriageCreate refuses a create write that turns the listed note prior into task and folds in removed,
// unless prior is unparked and waits on no open note of before, the entries ahead of the write,
// and task carries no outsider text.
// Task must be a draft darn or motif task of an allowed profile.
// A motif task needs a stated reason when any note it is made from is a bug or enhancement;
// the labels task carries do not count toward that.
// The body, labels, touches, kind, recipe, profile, lean quotes and status of task may change,
// and its priority and goal mark may be cleared.
// Its title may change only when the write folds in other notes.
// Its issues must be the union of the listed note's and the removed notes' issues, and its dossiers that of theirs.
// Its depends_on may hold only entries that the listed note or a removed note depends on.
// Its project may be the listed note's or a removed note's.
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
		case slices.Contains([]string{"kind", "body", "labels", TouchesKey, "recipe", "profile", LeanQuotesKey, "status"}, field):
		case field == "title" && len(removed) > 0:
		case field == "issues" && sameIssues(task.Issues, carried):
		case field == DossiersKey && slices.Equal(slices.Sorted(slices.Values(task.Dossiers)), namedDossiers(append([]Task{prior}, removed...))):
		case field == "depends_on" && !slices.ContainsFunc(task.DependsOn, func(dep string) bool { return !slices.Contains(waits, dep) }):
		case field == "priority" && task.Priority == "":
		case field == goalNeedKey && task.GoalNeed == "":
		case field == "project" && slices.Contains(projects, task.Project):
		default:
			return fmt.Errorf("the triage strand %s cannot change the %s of %q in a create write; %s", b.strandName, field, task.Slug, triageWrites)
		}
	}
	return nil
}

// judgeTriageRelease refuses a change to prior, a task of the listing, unless it is the release write the record opens.
// That write changes only a draft task's depends_on, its touches and its status, the status from draft to released.
// It releases a task labelled feature only when goalApproved, which reports that the task stands under an approved goal:
// any other such release stays the operator's.
func (b *Board) judgeTriageRelease(record TriageRecord, prior, task Task, goalApproved bool) error {
	if !record.Releases {
		return fmt.Errorf("the triage strand %s cannot change the task %q, since the tasks of its line stay drafts; "+
			"way forward: leave the task as it stands, for the orch to set its depends_on and release it", b.strandName, task.Slug)
	}
	for _, field := range changedFields(prior, task) {
		switch field {
		case "released":
		case "depends_on", TouchesKey:
			if !isDraft(prior) {
				return fmt.Errorf("the triage strand %s cannot change the %s of %q, which is no longer a draft; "+
					"way forward: leave a task that is no longer a draft as it stands", b.strandName, field, task.Slug)
			}
		case "status":
			if !isDraft(prior) || task.Status != nil {
				return fmt.Errorf("the triage strand %s cannot set the status of %q from %q to %q; "+
					"way forward: release a draft task with a null status, and leave any other status as it stands",
					b.strandName, task.Slug, statusText(prior.Status), statusText(task.Status))
			}
			if slices.Contains(task.Labels, LabelFeature) && !goalApproved {
				return fmt.Errorf("the triage strand %s cannot release %q, which carries the %s label and stands under no approved goal, since the operator releases such a task; "+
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

// judgeTriageMark refuses a change to the listed note prior unless it only sets a triage skip or a goal mark.
// The note must carry none of the kind before the write.
// The goal mark must say the note can wait.
// It needs goalApproved, which reports that the note stands under an approved goal.
func (b *Board) judgeTriageMark(prior, task Task, goalApproved bool) error {
	fields := changedFields(prior, task)
	if goalApproved && prior.GoalNeed == "" && task.GoalNeed == GoalNeedCanWait && slices.Equal(fields, []string{goalNeedKey}) {
		return nil
	}
	if !slices.Equal(fields, []string{TriageSkipKey}) {
		return fmt.Errorf("the triage strand %s cannot change the %s of the note %q; %s", b.strandName, strings.Join(fields, ", "), task.Slug, triageWrites)
	}
	if prior.TriageSkip != "" {
		return fmt.Errorf("the triage strand %s cannot change the triage_skip %q the note %q already carries; "+
			"way forward: leave a note that already carries a triage_skip as it stands", b.strandName, prior.TriageSkip, task.Slug)
	}
	return nil
}

// isMergeOrderRewrite reports whether the only change from prior to task is the order a merge writes,
// which drops removedSlugs and keeps createdSlug.
// It reports false when createdSlug is empty.
func isMergeOrderRewrite(prior, task Task, removedSlugs []string, createdSlug string) bool {
	return createdSlug != "" && slices.Equal(changedFields(prior, task), []string{"order"}) &&
		slices.Equal(task.Order, mergedSlugs(prior.Order, removedSlugs, createdSlug))
}

// sameIssues reports whether got and want hold the same issue numbers, in any order and counting each once.
func sameIssues(got, want []int) bool {
	return slices.Equal(slices.Compact(slices.Sorted(slices.Values(got))), slices.Compact(slices.Sorted(slices.Values(want))))
}

// triageOutsideRefusal returns the error refusing a triage strand's write to slug,
// which is no note of the record's listing.
func (b *Board) triageOutsideRefusal(record TriageRecord, slug string) error {
	return fmt.Errorf("the triage strand %s cannot write %q, which is no note of its listing (%s); %s",
		b.strandName, slug, strings.Join(record.Listing, ", "), triageWrites)
}

// triageGoneRefusal returns the error refusing a triage strand's write to the listed slug,
// which is no longer a note on the board.
func (b *Board) triageGoneRefusal(slug string) error {
	return fmt.Errorf("the triage strand %s's listed note %q is no longer a note on the board; "+
		"way forward: leave it out of the write and report it `gone`", b.strandName, slug)
}

// triageWaitsRefusal returns the error refusing a create write bundling the listed note slug,
// which reason keeps out.
func (b *Board) triageWaitsRefusal(slug, reason string) error {
	return fmt.Errorf("the triage strand %s cannot bundle the note %q into a task, since it %s; "+
		"way forward: leave the note out of the bundle and report it `waits`", b.strandName, slug, reason)
}
