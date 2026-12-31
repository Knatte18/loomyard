// actionreports.go tells the orch, and for some scripts the operator, how the board's actions stand.
// Each settled action, each forgotten draft and each released action that can never start is told once,
// and a post that fails is tried again on the next tick.

package dobbyengine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
)

// actionPrefix opens every line about an action, so the orch can tell it from operator input.
const actionPrefix = "[dobby action]"

// actionNewsAge is how long after its settling a done action a dobby has not seen yet is still news.
// An older one was told by the dobby of another machine, or settled before this dobby told of actions.
// A failed action is always told, since it holds what waits on it until someone acts.
const actionNewsAge = time.Hour

// ActionReport is the state of one action that the orch must hear of.
type ActionReport struct {
	Slug, Handle, Script string
	// Key names the state: each settling of the action has its own, and every draft state shares one.
	Key string
	// Status is the action's status: done, failed, draft, or empty for a released action that can never start.
	Status string
	// Settled is when the action ended, zero for one that has not.
	Settled time.Time
	// Commit is the commit the script ran at, and Failure the step that failed and how.
	Commit, Failure string
	// Blocked says why a released action can never start and the way forward, empty for any other.
	Blocked string
	// OperatorRelease reports that only the operator releases the action.
	OperatorRelease bool
	// RestartOwed reports that the script replaced lym and this dobby still runs another binary.
	RestartOwed bool
	// Output is the end of a failed script's output, and LogPath the file that holds the whole.
	Output, LogPath string
	// Waiting names the entries that still wait on the action.
	Waiting []string
}

// ActionTold is the dobby's memory of what it told about one state of an action.
type ActionTold struct {
	// Key names the state.
	Key string `json:"key"`
	// Orch and Operator report that nothing about the state is owed to them any more.
	Orch     bool `json:"orch,omitempty"`
	Operator bool `json:"operator,omitempty"`
	// Note is the slug of the user note that puts the state to the operator, empty when none was needed.
	Note string `json:"note,omitempty"`
}

// covers reports whether the state key is told in full.
func (t ActionTold) covers(key string) bool {
	return t.Key == key && t.Orch && t.Operator
}

// reportActions tells what is still untold of the actions that ended and of the drafts only their release holds back.
// It tells the same of the released actions that can never start.
// An action that leaves its state has its user note closed.
// It is then forgotten, so the same state is told again when it comes back.
func (d *daemon) reportActions(ctx context.Context, now time.Time) error {
	if d.deps.Actions.Reports == nil {
		return nil
	}
	record, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return fmt.Errorf("read what was told of the actions: %w", err)
	}
	memory := record.ActionsTold
	reports, err := d.deps.Actions.Reports(func(slug, key string) bool { return memory[slug].covers(key) })
	if err != nil {
		return err
	}
	var failures []error
	standing := make(map[string]bool, len(reports))
	for _, report := range reports {
		standing[report.Slug] = true
		if memory[report.Slug].covers(report.Key) {
			continue
		}
		told, err := d.tellAction(ctx, now, report, memory[report.Slug])
		failures = append(failures, err)
		if told != memory[report.Slug] {
			failures = append(failures, d.keepActionTold(report.Slug, &told))
		}
	}
	for slug, told := range memory {
		if standing[slug] {
			continue
		}
		if err := d.closeActionNote(ctx, told); err != nil {
			failures = append(failures, err)
			continue
		}
		failures = append(failures, d.keepActionTold(slug, nil))
	}
	return errors.Join(failures...)
}

// keepActionTold records told as the memory of the action slug, and forgets the action when told is nil.
func (d *daemon) keepActionTold(slug string, told *ActionTold) error {
	return UpdateState(d.geom.StatePath, func(s *State) error {
		if told == nil {
			delete(s.ActionsTold, slug)
			return nil
		}
		if s.ActionsTold == nil {
			s.ActionsTold = map[string]ActionTold{}
		}
		s.ActionsTold[slug] = *told
		return nil
	})
}

// closeActionNote closes the user note told names, once the action has left the state the note is about.
func (d *daemon) closeActionNote(ctx context.Context, told ActionTold) error {
	if told.Note == "" {
		return nil
	}
	return d.deps.Actions.CloseNote(ctx, told.Note)
}

// tellAction tells what told, the memory of the action, still lacks of report, and returns the memory after it.
// The orch gets a line, and the operator a user note for a release only they can make.
func (d *daemon) tellAction(ctx context.Context, now time.Time, report ActionReport, told ActionTold) (ActionTold, error) {
	if told.Key != report.Key {
		if err := d.closeActionNote(ctx, told); err != nil {
			return told, err
		}
		old := report.Status == boardengine.StatusDone && now.Sub(report.Settled) > actionNewsAge
		awaitsRelease := report.Status != boardengine.StatusDone && report.Blocked == ""
		told = ActionTold{Key: report.Key, Orch: old, Operator: !report.OperatorRelease || !awaitsRelease}
	}
	var orchErr, operatorErr error
	if !told.Orch {
		orchErr = d.tellOrchOfAction(ctx, report)
		told.Orch = orchErr == nil
	}
	if !told.Operator {
		if told.Note == "" {
			// Every draft state of an action shares one key, and a note an earlier one left done stays done.
			told.Note = OperatorStepNote(report.Slug, fmt.Sprintf("%s-told-%d", report.Key, now.Unix()))
			// The slug is recorded before the note is filed, so a later tick files under the same one.
			if err := d.keepActionTold(report.Slug, &told); err != nil {
				return told, errors.Join(orchErr, err)
			}
		}
		operatorErr = d.deps.Actions.FileNote(ctx, actionNote(report, told.Note))
		told.Operator = operatorErr == nil
	}
	return told, errors.Join(orchErr, operatorErr)
}

// tellOrchOfAction hands the orch the line of report: a step to take for a failed action, a notice for any other.
func (d *daemon) tellOrchOfAction(ctx context.Context, report ActionReport) error {
	if report.Status == boardengine.StatusFailed {
		return d.deps.Actions.PostFailed(ctx, failedActionLine(report), report.OperatorRelease)
	}
	return d.deps.Notice(ctx, actionNoticeLine(report))
}

// actionNoticeLine renders the orch's line about a done action, a forgotten draft or an action that can never start.
func actionNoticeLine(report ActionReport) string {
	if report.Blocked != "" {
		return fmt.Sprintf("%s %s is released and never starts; waiting on it: %s; %s", actionPrefix, actionName(report), actionWaiting(report), report.Blocked)
	}
	if report.Status == boardengine.StatusDone {
		line := fmt.Sprintf("%s %s is done: its script %s ran at %s", actionPrefix, actionName(report), report.Script, report.Commit)
		if report.RestartOwed {
			line += "; the script replaced lym, and this dobby still runs the binary from before it; " +
				"way forward: restart the dobby from the prime with `lym beam stop`, then `lym beam start`"
		}
		return line
	}
	release := fmt.Sprintf("way forward: whoever the release-draft row of `lym beam autonomy` names releases it with `%s`", actionReleaseCommand(report.Slug))
	if report.OperatorRelease {
		release = "only the operator releases it, and a user note on the board asks them to"
	}
	return fmt.Sprintf("%s %s is a draft, and everything it waits on is done: its script %s starts once it is released; waiting on it: %s; %s",
		actionPrefix, actionName(report), report.Script, actionWaiting(report), release)
}

// failedActionLine renders the orch's line about a failed action, with the end of the script's output last.
func failedActionLine(report ActionReport) string {
	line := fmt.Sprintf("%s %s failed: %s\nscript: %s\ncommit: %s\nwaiting on it: %s",
		actionPrefix, actionName(report), report.Failure, report.Script, actionCommit(report), actionWaiting(report))
	if report.LogPath != "" {
		line += "\nlog: " + report.LogPath
	}
	if report.Output != "" {
		line += "\nthe end of its output:\n" + report.Output
	}
	return line
}

// actionNote renders the user note slug that asks the operator to release a failed action or a forgotten draft.
// It never holds any of the script's output, which may hold secrets.
func actionNote(report ActionReport, slug string) UserNote {
	what := "is a draft, and everything it waits on is done"
	step := "release it"
	if report.Status == boardengine.StatusFailed {
		what = fmt.Sprintf("failed at commit %s: %s", actionCommit(report), report.Failure)
		step = "once its cause is mended, release it again"
	}
	return UserNote{
		Slug:  slug,
		Title: fmt.Sprintf("Release the action %s", actionName(report)),
		Body: fmt.Sprintf("The action `%s` %s.\nOnly the operator releases it.\n\n"+
			"- Script: %s\n- Waiting on it: %s\n\n"+
			"The step: %s in the hub view, or with `%s` in a shell outside any lym session.\n\n"+
			"lym closes this note once the action has moved on.\n",
			actionName(report), what, report.Script, actionWaiting(report), step, actionReleaseCommand(report.Slug)),
		Why: fmt.Sprintf("the action %s waits for a release only the operator makes", report.Slug),
	}
}

// actionName returns the action's handle and slug.
func actionName(report ActionReport) string {
	return strings.TrimSpace(report.Handle + " " + report.Slug)
}

// actionCommit returns the commit the action's script ran at, or the word none.
func actionCommit(report ActionReport) string {
	return cmp.Or(report.Commit, "none")
}

// actionWaiting lists the entries that wait on the action, or the word none.
func actionWaiting(report ActionReport) string {
	return cmp.Or(strings.Join(report.Waiting, ", "), "none")
}

// actionReleaseCommand returns the command that releases the action slug.
func actionReleaseCommand(slug string) string {
	return fmt.Sprintf(`lym board set-status '{"slug":%q,"status":null}'`, slug)
}
