// intakeguard.go bounds the board writes of the intake agent's strand to its listing's four outcomes.
// It keeps every issue of the listing that waits for the operator's vetting off the board.

package boardengine

import (
	"fmt"
	"slices"
	"strings"
)

// IntakeListing is the part of an intake agent's record that names its strand and the issues of its listing.
// The board judges the intake strand's writes by it.
type IntakeListing struct {
	// AgentName is the full agent name of the strand the record names.
	AgentName string
	// Untrusted maps each issue number of the listing to true when a read saw an author the hub does not trust.
	Untrusted map[int]bool
}

// numbers renders the listing's issue numbers in order, as "#3, #7".
func (l IntakeListing) numbers() string {
	var numbers []int
	for number := range l.Untrusted {
		numbers = append(numbers, number)
	}
	slices.Sort(numbers)
	rendered := make([]string, len(numbers))
	for i, number := range numbers {
		rendered[i] = fmt.Sprintf("#%d", number)
	}
	return strings.Join(rendered, ", ")
}

// intakeOutcomes is the way forward of an intake strand's refusal that names no narrower one.
const intakeOutcomes = "way forward: take each issue of the listing to one of its four outcomes: " +
	"a new note or a fold into a note with `lym board intake import`, or a close as noise or as already fixed with `lym board intake close`"

// Returns nil for a write of the intake strand whose net change its listing allows, and for any write on a board without an intake listing reader.
// The write passes only while the intake record names the strand, and only when its change is one of three:
// a new note naming issues of the listing,
// labels that are not type labels added to a note,
// or an issue of the listing imported as a new note or folded into a note.
// An issue of the listing that a read saw untrusted passes none of them.
// importedIssue is the issue the write imports, or 0 when it imports none.
// renamedFrom is the slug the write renames, or empty when it renames none.
// It judges the write's net change, so the order of its steps cannot hide a change.
func (b *Board) checkIntakeStrand(loaded []Task, store *Store, importedIssue int, renamedFrom string) error {
	if b.intakeListing == nil {
		return nil
	}
	listing, found, err := b.intakeListing()
	if err != nil {
		return fmt.Errorf("the intake strand %s's write cannot be judged, since the intake record does not read: %w; way forward: retry the write", b.strandName, err)
	}
	if !found || listing.AgentName != b.strandName {
		return fmt.Errorf("the intake record no longer names the intake strand %s, so it writes nothing to the board; "+
			"way forward: end this strand, since its intake has been concluded", b.strandName)
	}
	if renamedFrom != "" {
		return fmt.Errorf("the intake strand %s cannot rename %q; %s", b.strandName, renamedFrom, intakeOutcomes)
	}
	untrusted, listed := listing.Untrusted[importedIssue]
	if importedIssue != 0 && !listed {
		return fmt.Errorf("issue #%d is not in the intake strand %s's listing (%s); way forward: import or close only an issue of the listing",
			importedIssue, b.strandName, listing.numbers())
	}
	if untrusted {
		return WaitsForVetting(importedIssue)
	}

	before := make(map[string]Task, len(loaded))
	for _, task := range loaded {
		before[task.Slug] = task
	}
	for _, task := range store.tasks {
		prior, existed := before[task.Slug]
		delete(before, task.Slug)
		if existed {
			if len(changedFields(prior, task)) == 0 {
				continue
			}
			if err := b.judgeIntakeChange(prior, task, importedIssue); err != nil {
				return err
			}
		} else if err := b.judgeIntakeAdd(task, listing); err != nil {
			return err
		}
	}
	for _, task := range loaded {
		if _, removed := before[task.Slug]; removed {
			return fmt.Errorf("the intake strand %s cannot remove %q, as a remove, a merge or a prune does; %s", b.strandName, task.Slug, intakeOutcomes)
		}
	}
	return nil
}

// judgeIntakeAdd returns nil for an entry the intake strand adds only when it is a note
// naming at least one issue, all of them in the listing and none that a read saw untrusted,
// and when it sets no field a new note may not carry.
func (b *Board) judgeIntakeAdd(task Task, listing IntakeListing) error {
	if task.Kind != KindNote {
		return b.intakeTaskRefusal(task.Slug)
	}
	listed := len(task.Issues) > 0
	for _, number := range task.Issues {
		untrusted, ok := listing.Untrusted[number]
		if untrusted {
			return WaitsForVetting(number)
		}
		if !ok {
			listed = false
		}
	}
	if !listed {
		return fmt.Errorf("the intake strand %s's new note %q must name in \"issues\" only issues of its listing (%s), and at least one; "+
			"way forward: name the issue of the listing the note comes from", b.strandName, task.Slug, listing.numbers())
	}
	if task.Status != nil || len(task.RunSettings) > 0 || len(task.DependsOn) > 0 ||
		task.Project != "" || task.Lane != "" || len(task.Order) > 0 || task.Recipe != "" || task.MotifReason != "" || task.Priority != "" || task.Front || task.Discussed || task.Recur != "" {
		return fmt.Errorf("the intake strand %s's new note %q may carry no status, run_settings, depends_on, project, lane, order, recipe, motif_reason, priority, front, discussed or recur; %s",
			b.strandName, task.Slug, intakeOutcomes)
	}
	return nil
}

// judgeIntakeChange returns nil for a change the intake strand makes to an existing note
// when that change only adds module labels to it, or folds importedIssue into it.
// A fold may also change the note's body and issues.
// Passing here does not let such a change through to a recurring note, whose filed fields the strand may not change.
func (b *Board) judgeIntakeChange(prior, task Task, importedIssue int) error {
	if task.Kind == KindTask && prior.Kind != KindTask {
		return b.intakeTaskRefusal(task.Slug)
	}
	var added []string
	for _, label := range task.Labels {
		if !slices.Contains(prior.Labels, label) {
			added = append(added, label)
		}
	}
	for _, label := range added {
		if b.vocab.IsType(label) {
			return fmt.Errorf("the intake strand %s cannot add the type label %q to %q; way forward: file the finding as a new note with \"kind\":\"note\"",
				b.strandName, label, task.Slug)
		}
	}
	folded := importedIssue != 0 && slices.Equal(task.Issues, append(slices.Clone(prior.Issues), importedIssue))
	if prior.Kind != KindNote {
		if folded {
			return fmt.Errorf("the intake strand %s cannot fold issue #%d into %q, which is no note; "+
				"way forward: import the issue as a new note with `lym board intake import` and \"slug\", which closes the issue as a fold would",
				b.strandName, importedIssue, task.Slug)
		}
		return fmt.Errorf("the intake strand %s cannot change %q, which is no note; %s", b.strandName, task.Slug, intakeOutcomes)
	}
	allowed := []string{"labels"}
	if folded {
		allowed = append(allowed, "body", "issues")
	}
	for _, field := range changedFields(prior, task) {
		if !slices.Contains(allowed, field) || (field == "labels" && len(task.Labels) != len(prior.Labels)+len(added)) {
			return fmt.Errorf("the intake strand %s cannot change the %s of %q; %s", b.strandName, field, task.Slug, intakeOutcomes)
		}
	}
	return nil
}

// intakeTaskRefusal returns the error for an intake strand's write that makes slug a task,
// since only the operator decides what becomes a task.
func (b *Board) intakeTaskRefusal(slug string) error {
	return fmt.Errorf("the intake strand %s cannot make %q a task: only the operator decides what becomes a task; "+
		"way forward: file it as a new note with \"kind\":\"note\"", b.strandName, slug)
}

// changedFields returns the names of the fields a replay merges whose values differ between prior and task.
// It leaves out the outsider mark, which no payload sets, so a caller that judges the mark reads it itself.
func changedFields(prior, task Task) []string {
	var names []string
	for _, field := range replayFields.Changed(prior, task) {
		if field.Name != outsiderTextKey {
			names = append(names, field.Name)
		}
	}
	return names
}
