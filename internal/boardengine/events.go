// Records the board's writes, its intake closes and the Bolt replays' losses in the hub's event record.

package boardengine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
)

// eventUnstampedKeys are the entry keys a write stamps as a consequence of its change, which an event leaves out.
var eventUnstampedKeys = []string{"created", "revised", formerHandlesKey, actionRunKey, actionMachineKey, actionSettledKey, actionSucceededKey, actionRunnerDeathsKey, followupKey, followupWrittenKey, followupStubKey, goalIdleKey}

// eventValuedKeys are the entry keys an event names with their values before and after, not by name alone.
var eventValuedKeys = []string{"handle", "kind", "status", "recipe", "profile", "project", scriptKey, operatorReleaseKey, operatorReleaseCommitKey, actionCommitKey, actionFailureKey, budgetKey, endPullRequestKey, goalApprovedKey, goalLevelKey, goalNeedKey}

// The wording of a board write's event text: what separates its parts,
// and the words of the parts naming a rename and an entry a merge folded into another.
const (
	eventPartSeparator = "; "
	eventRenameLead    = "renamed "
	eventRenameJoin    = " to "
	eventMergeLead     = "merged "
	eventMergeJoin     = " into "
)

// RenameInWriteText reads the text of a board write's event for the rename the write made:
// the entry's slug before it and after it.
// renamed is false for a text naming no rename.
func RenameInWriteText(what string) (from, to string, renamed bool) {
	for _, part := range strings.Split(what, eventPartSeparator) {
		if slugs, opens := strings.CutPrefix(part, eventRenameLead); opens {
			return strings.Cut(slugs, eventRenameJoin)
		}
	}
	return "", "", false
}

// MergesInWriteText reads the text of a board write's event for the entries a merge removed:
// the slug of each removed entry and the slug of the entry the merge folded them into.
// merged is empty for a text naming no merge.
func MergesInWriteText(what string) (merged []string, into string) {
	for _, part := range strings.Split(what, eventPartSeparator) {
		folded, opens := strings.CutPrefix(part, eventMergeLead)
		if !opens {
			continue
		}
		named, target, joined := strings.Cut(folded, eventMergeJoin)
		// The part names the removed entry by its handle, which is empty when it held none, and then its slug.
		// The slug may hold spaces, and may look like a handle when the entry held none.
		if first, rest, spaced := strings.Cut(named, " "); spaced && (first == "" || isHandle(first)) {
			named = rest
		}
		named = strings.TrimSpace(named)
		if !joined || named == "" {
			continue
		}
		merged = append(merged, named)
		into = target
	}
	return merged, into
}

// isHandle reports whether text is an entry handle.
func isHandle(text string) bool {
	_, _, ok := ParseHandle(text)
	return ok
}

// WithWhy returns a copy of the board whose writes record why in the hub's event record.
// The receiver is unchanged.
func (b *Board) WithWhy(why string) *Board {
	explained := *b
	explained.why = why
	return &explained
}

// RecordIntakeClose records that the session closed issue on GitHub, as completed or as not planned.
// The event carries reason as its why.
// A failure is only logged.
func (b *Board) RecordIntakeClose(issue int, completed bool, reason string) {
	outcome := "not planned"
	if completed {
		outcome = "completed"
	}
	eventRecorder(b.boardPath, b.skipGit, true).Append(hubevents.Draft{
		Actor: b.eventActor(),
		Kind:  hubevents.KindIntakeClose,
		What:  fmt.Sprintf("closed issue #%d as %s", issue, outcome),
		Why:   reason,
	})
}

// AppendReplayLosses records each local Bolt change a replay lost or refused as one event in the hub's event record.
// actor names who ran the replay; an empty actor reads the session's strand, or the operator when the session has none.
// A finding of the board's own replay names an entry the local board holds by handle and slug.
// A failure is only logged.
// With the skip-git setting on, the lines are written and nothing is committed.
func AppendReplayLosses(boardDir, actor string, losses []fabricengine.ReplayLoss) {
	if len(losses) == 0 {
		return
	}
	if actor == "" {
		actor = hubevents.ActorFromEnv()
	}
	handles := map[string]string{}
	store := NewStore(boardDir)
	if err := store.Load(); err == nil {
		for _, task := range store.Tasks() {
			handles[task.Slug] = task.Handle
		}
	}
	drafts := make([]hubevents.Draft, 0, len(losses))
	for _, loss := range losses {
		draft := hubevents.Draft{Actor: actor, Kind: hubevents.KindReplayLost, What: replayLossText(loss)}
		if loss.Refused {
			draft.Kind = hubevents.KindReplayRefused
		}
		// Another replayer's entry names are not board slugs, even where the two spell alike.
		if handle, held := handles[loss.Finding.Entry]; held && loss.Finding.Replayer == (FabricReplay{}).Name() {
			draft.Entry = hubevents.Entry{Handle: handle, Slug: loss.Finding.Entry}
		}
		drafts = append(drafts, draft)
	}
	RecordEvents(boardDir, drafts...)
}

// RecordEvents appends drafts to the hub's event record in the Bolt checkout at boardDir.
// The commit is then pushed in the background.
// It returns the error of a failed record, for the caller to act on.
// With the skip-git setting on, the lines are written and nothing is committed.
func RecordEvents(boardDir string, drafts ...hubevents.Draft) error {
	return eventRecorder(boardDir, ApplySkipEnv(Config{}).SkipGit, true).Append(drafts...)
}

// RecordWebLookups appends drafts to the hub's web log in the Bolt checkout at boardDir, beside the event record.
// The commit is then pushed in the background.
// It returns the error of a failed record, for the caller to act on.
// With the skip-git setting on, the lines are written and nothing is committed.
func RecordWebLookups(boardDir string, drafts ...hubevents.Draft) error {
	return eventRecorder(boardDir, ApplySkipEnv(Config{}).SkipGit, true).AppendWeb(drafts...)
}

// replayLossText words what a replay did not apply of the local change loss names.
func replayLossText(loss fabricengine.ReplayLoss) string {
	finding := loss.Finding
	subject := finding.Entry
	if finding.Field != "" {
		subject = finding.Field + " of " + subject
	}
	if loss.Refused {
		return fmt.Sprintf("the %s replay refused the local change to %s: %s", finding.Replayer, subject, finding.Reason)
	}
	text := fmt.Sprintf("the %s replay lost the local change to %s to origin's: %s", finding.Replayer, subject, finding.Reason)
	if finding.Local != "" {
		text += fmt.Sprintf(" (local value %s)", finding.Local)
	}
	return text
}

// eventRecorder returns the recorder of the event record in the Bolt checkout at boardPath.
// With startPusher set, each append also pushes the record's commit in the background.
func eventRecorder(boardPath string, skipGit, startPusher bool) hubevents.Recorder {
	recorder := hubevents.Recorder{BoltDir: boardPath, SkipGit: skipGit}
	if startPusher {
		recorder.StartPusher = func() { _ = SpawnSync(boardPath) }
	}
	return recorder
}

// eventActor returns the actor of the board's events: the writing session's strand, or the operator when it has none.
// It is lym itself for the writes of an action's run.
func (b *Board) eventActor() string {
	switch {
	case b.actionRunWrite:
		return hubevents.ActorLym
	case b.strandName == "":
		return hubevents.ActorOperator
	}
	return b.strandName
}

// boardWriteDraft describes the write from loaded to written as one event.
// It reports false for a write that changed no entry and no stored decision record.
// loaded holds the entries before the write, under the slugs a rename gave them.
// An intake import is named by its issue.
// Any other write lists each entry it created, renamed, changed or removed, and the decision record it replaced.
// A merge names each entry it removed as merged into the entry it upserted,
// and a merge that removed entries names that entry.
// Any other event names the entry when the write touched exactly one.
// A follow-up note lym filed, took back or freed from a wait beside another entry's change does not count.
// Neither does a dossier the write closed beside one.
func (b *Board) boardWriteDraft(loaded, written []Task, result any, renamedFrom, renamedTo string) (hubevents.Draft, bool) {
	merged, isMerge := result.(mergeResult)
	before := map[string]Task{}
	for _, task := range loaded {
		before[task.Slug] = task
	}
	after := map[string]Task{}
	for _, task := range written {
		after[task.Slug] = task
	}

	var parts []string
	var touched []Task
	removed := 0
	for _, task := range written {
		prior, existed := before[task.Slug]
		described := len(parts)
		switch {
		case !existed:
			parts = append(parts, fmt.Sprintf("created %s %s (%s)", task.Handle, task.Slug, task.Kind))
		case task.Slug == renamedTo && renamedFrom != "":
			parts = append(parts, eventRenameLead+renamedFrom+eventRenameJoin+renamedTo)
		default:
			if changes := changedTaskFields(prior, task); len(changes) > 0 {
				parts = append(parts, fmt.Sprintf("changed %s %s: %s", task.Handle, task.Slug, strings.Join(changes, ", ")))
			}
		}
		if task.Slug == b.recordReplaced {
			parts = append(parts, fmt.Sprintf("replaced the decision record of %s %s", task.Handle, task.Slug))
		}
		if len(parts) > described {
			touched = append(touched, task)
		}
	}
	for _, task := range loaded {
		if _, kept := after[task.Slug]; !kept {
			if isMerge {
				parts = append(parts, fmt.Sprintf("%s%s %s%s%s", eventMergeLead, task.Handle, task.Slug, eventMergeJoin, merged.task.Slug))
			} else {
				parts = append(parts, fmt.Sprintf("removed %s %s", task.Handle, task.Slug))
			}
			touched = append(touched, task)
			removed++
		}
	}
	if len(parts) == 0 {
		return hubevents.Draft{}, false
	}

	if len(touched) > 1 {
		followups := map[string]bool{}
		for _, task := range loaded {
			followups[task.Followup] = true
		}
		touched = slices.DeleteFunc(touched, func(task Task) bool {
			if IsDossier(task.Kind, task.Labels) && isDone(task) && !isDone(before[task.Slug]) {
				return true
			}
			return task.FollowupStub || followups[task.Slug] && slices.Equal(changedTaskFields(before[task.Slug], task), []string{"depends_on"})
		})
	}
	draft := hubevents.Draft{Actor: b.eventActor(), Kind: hubevents.KindBoardWrite, What: strings.Join(parts, eventPartSeparator), Why: b.why}
	switch {
	case isMerge && removed > 0:
		draft.Entry = hubevents.Entry{Handle: merged.task.Handle, Slug: merged.task.Slug}
	case len(touched) == 1:
		draft.Entry = hubevents.Entry{Handle: touched[0].Handle, Slug: touched[0].Slug}
	}
	if imported, ok := result.(ImportResult); ok && imported.issue > 0 {
		draft.Kind = hubevents.KindIntakeImport
		draft.Entry = hubevents.Entry{Handle: imported.Entry.Handle, Slug: imported.Entry.Slug}
		if _, existed := before[imported.Entry.Slug]; existed {
			draft.What = fmt.Sprintf("folded issue #%d into %s %s", imported.issue, imported.Entry.Handle, imported.Entry.Slug)
		} else {
			draft.What = fmt.Sprintf("imported issue #%d as %s %s %s", imported.issue, imported.Entry.Kind, imported.Entry.Handle, imported.Entry.Slug)
		}
	}
	return draft, true
}

// changedTaskFields lists the entry keys whose stored value differs between before and after, in key order.
// A key of eventValuedKeys is named with both values; a stamped date is left out.
func changedTaskFields(before, after Task) []string {
	beforeFields, afterFields := taskFieldValues(before), taskFieldValues(after)
	keys := slices.Collect(maps.Keys(beforeFields))
	for key := range afterFields {
		if _, held := beforeFields[key]; !held {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	var changes []string
	for _, key := range keys {
		if slices.Contains(eventUnstampedKeys, key) || bytes.Equal(beforeFields[key], afterFields[key]) {
			continue
		}
		if slices.Contains(eventValuedKeys, key) {
			changes = append(changes, fmt.Sprintf("%s %s → %s", key, fieldValueText(beforeFields[key]), fieldValueText(afterFields[key])))
			continue
		}
		changes = append(changes, key)
	}
	return changes
}

// taskFieldValues returns the stored JSON value of each key of task, none when the entry does not encode.
func taskFieldValues(task Task) map[string]json.RawMessage {
	encoded, err := json.Marshal(task)
	if err != nil {
		return nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		return nil
	}
	return fields
}

// fieldValueText renders a stored JSON value for an event: a string unquoted, an absent value as none.
func fieldValueText(value json.RawMessage) string {
	if len(value) == 0 || string(value) == "null" {
		return "none"
	}
	var text string
	if err := json.Unmarshal(value, &text); err == nil {
		if text == "" {
			return "none"
		}
		return text
	}
	return string(value)
}
