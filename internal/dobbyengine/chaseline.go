// chaseline.go renders the lines the stall chase sends the orch and the knock-off posts it leaves for the operator.
// Each line names what stands, since when or for how long, and the way forward that fits the stop:
// a child's stop is settled in its task worktree, and a batten run's own stop from the prime.

package dobbyengine

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
)

// The ways forward the chase lines name, by the kind of stall.
const (
	// stopWayForward is that of an arbiter or unsettled-halt stall at a child's stop.
	stopWayForward = "settle the stop as its hand-back notice says, by `lym loom resume`, a `goto` or a circling verb; " +
		"for an escalation the drive handed back, rule on it as its relay notice or its escalation record says, " +
		"with a circling verb, `lym loom resume` or a `goto`"
	// battenStopWayForward is that of any stall at a batten run's own stop.
	battenStopWayForward = "settle it from the prime with `lym batten run` or `lym batten goto`, as its hand-back notice says"
	// haltWayForward is that of a halt handed to the orch at a child's stop.
	haltWayForward    = "settle the halt"
	idleWayForward    = "ask the idle agent for its state through creel, and hold the run with `lym tender pause --hold` when it does not move"
	gateWayForward    = "read the processes the gate holds, end the one that hangs, and hold the run with `lym tender pause --hold` when it does not move"
	overrunWayForward = "read the run's agents, nudge the one holding the row through creel, and hold the run with `lym tender pause --hold` when it does not move"
)

// rechaseMarker sits in the tail of a chase line sent again, between the chase's count and the first chase's time.
const rechaseMarker = ": it still stands since its first chase at "

// rechaseTailFormat closes a chase line sent again, filled with the chase's count and the first chase's time.
const rechaseTailFormat = "; chase %d" + rechaseMarker + "%s"

// pauseWayForwardFormat is the way forward of a lym pause stall, filled with the run's slug twice.
const pauseWayForwardFormat = "mend what the pause's reason names, then lift the pause with `lym tender resume %s`; " +
	"to keep the run paused, hold it with `lym tender pause %s --hold <reason>`"

// battenPauseTail closes the way forward of a lym pause stall at a batten run's own stop.
// Lifting the pause leaves that stop standing.
const battenPauseTail = "; the batten run then goes on with `lym batten run` or `lym batten goto` from the prime"

// postWayForward closes a knock-off post of a halt at a child's stop.
const postWayForward = "reply here with how to settle it"

// battenPostWayForward closes a knock-off post of a batten run's own stop.
const battenPostWayForward = "reply here with how to settle the batten run, which the orch settles from the prime with `lym batten run` or `lym batten goto`"

// wayForwardMarker opens the way forward an error text ends in.
const wayForwardMarker = "way forward:"

// OperatorStep returns the step errorText asks of the operator, on one line and uncut:
// what follows its last way-forward marker.
// It reports false for a text that names no way forward.
func OperatorStep(errorText string) (string, bool) {
	marker := strings.LastIndex(errorText, wayForwardMarker)
	if marker < 0 {
		return "", false
	}
	step := oneLine(errorText[marker+len(wayForwardMarker):])
	return step, step != ""
}

// operatorStepNotePrefix opens the slug of the user note of a halt that waits on an operator's step.
const operatorStepNotePrefix = "step-"

// stepNoteDigestLength is how many hex digits of a digest end a user note's slug cut to the board's limit.
const stepNoteDigestLength = 8

// OperatorStepNote returns the slug of the user note that puts an operator's step of the run slug on the board.
// key names what the step belongs to, a halt's key or a question's.
// It is built from both, folded to the board's slug grammar, so one halt or question of one run names one note.
// A slug past the board's limit is cut and ends with a digest of the whole, so two keys never share one.
func OperatorStepNote(slug, key string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(operatorStepNotePrefix + slug + "-" + key) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
			continue
		}
		if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	note := strings.TrimRight(b.String(), "-")
	if len(note) <= boardengine.MaxSlugLength {
		return note
	}
	sum := sha256.Sum256([]byte(note))
	cut := strings.TrimRight(note[:boardengine.MaxSlugLength-stepNoteDigestLength-1], "-")
	return cut + "-" + hex.EncodeToString(sum[:])[:stepNoteDigestLength]
}

// CloseOperatorStepNote returns the command, in a code span, that closes the user note note done once its step is taken.
func CloseOperatorStepNote(note string) string {
	return fmt.Sprintf("`lym board set-status '{\"slug\":\"%s\",\"status\":\"done\"}'`", note)
}

// stopWhat names what stands at stop, at row: the child's state there, or the batten run itself at its own stop.
// A batten run's own stop is named so, since a line about it is otherwise read as one about the child.
func stopWhat(stop knockOffStop, row string) string {
	if stop.battenRun {
		return fmt.Sprintf("the batten run %s at its own row %s", stop.reading.State, row)
	}
	return fmt.Sprintf("%s at %s", stop.reading.State, row)
}

// deadDriverWhat names the dead driver at row, and that it is past its respawn cap when child reads so.
func deadDriverWhat(child ChildReading, row string) string {
	what := fmt.Sprintf("the driver at %s is dead", row)
	if child.RespawnCap > 0 {
		what += " past its respawn cap"
	}
	return what
}

// chaseLine renders the chase line of stall at stop:
// what stands unsettled, since when or for how long, and the way forward.
// A halt or unsettled-halt stall whose run's decision record took a parent decision after the halt says so.
// It then names the verb that resumes the stop: `lym loom resume` for a child's, `lym batten run` for a batten run's own.
func (d *daemon) chaseLine(now time.Time, slug string, stop knockOffStop, stall StallState) string {
	minutes := int(now.Sub(stall.Since).Minutes())
	since := stall.Since.UTC().Format(time.RFC3339)
	stopWay, haltWay := stopWayForward, haltWayForward
	if stop.battenRun {
		stopWay, haltWay = battenStopWayForward, battenStopWayForward
	}
	var line string
	switch stall.Kind {
	case stallKindDriver:
		return fmt.Sprintf("%s %s %s: %s for %d minutes; way forward: %s",
			chasePrefix, slug, stall.Key, deadDriverWhat(stop.reading, stall.Row), minutes, loomStartRemedy)
	case stallKindQuestion:
		return fmt.Sprintf(questionChaseOpeningFormat, slug, stall.Key, stall.QuestionID) +
			fmt.Sprintf(" from %s is unanswered for %d minutes; way forward: answer it with `lym creel post --reply %d \"<text>\"` when you hold it, else read it with `lym creel log --id %d`",
				stall.Asker, minutes, stall.QuestionID, stall.QuestionID)
	case stallKindArbiter:
		return fmt.Sprintf("%s %s %s: %s with its arbiter missing since %s, no driver holding the run and no arbiter strand live; way forward: %s",
			chasePrefix, slug, stall.Key, stopWhat(stop, stall.Row), since, stopWay)
	case stallKindIdle:
		return fmt.Sprintf("%s %s %s: running at %s with every agent idle since %s, its driver alive and no wait recorded; way forward: %s",
			chasePrefix, slug, stall.Key, stall.Row, stall.detail, idleWayForward)
	case stallKindGate:
		return fmt.Sprintf("%s %s %s: %s; way forward: %s", chasePrefix, slug, stall.Key, stall.detail, gateWayForward)
	case stallKindVerify:
		return fmt.Sprintf("%s %s %s: running at %s, %s; way forward: %s", chasePrefix, slug, stall.Key, stall.Row, stall.detail, gateWayForward)
	case stallKindOverrun:
		return fmt.Sprintf("%s %s %s: running at %s %s; way forward: %s", chasePrefix, slug, stall.Key, stall.Row, stall.detail, overrunWayForward)
	case stallKindPause:
		wayForward := fmt.Sprintf(pauseWayForwardFormat, slug, slug)
		if stop.battenRun {
			wayForward += battenPauseTail
		}
		return fmt.Sprintf("%s %s %s: %s, %s, and no one has lifted or held the pause; way forward: %s",
			chasePrefix, slug, stall.Key, stopWhat(stop, stall.Row), stall.detail, wayForward)
	case stallKindUnsettled:
		line = fmt.Sprintf("%s %s %s: %s since %s with no settle stamp, no driver holding the run and no arbiter strand live; way forward: %s",
			chasePrefix, slug, stall.Key, stopWhat(stop, stall.Row), since, stopWay)
	default:
		line = fmt.Sprintf("%s %s %s: %s for %d minutes with settle: orch, and nothing settled it; way forward: %s",
			chasePrefix, slug, stall.Key, stopWhat(stop, stall.Row), minutes, haltWay)
	}
	if d.decisionAfter(slug, stall.Since) {
		line += decisionTail(slug, stop)
	}
	return line
}

// decisionTail closes the chase line of a halt at stop whose run took a parent decision after the halt.
// It names the verb that resumes that stop: `lym loom resume` in the task worktree resumes only the child,
// so a batten run's own stop names `lym batten run` from the prime.
func decisionTail(slug string, stop knockOffStop) string {
	if stop.battenRun {
		return fmt.Sprintf(`; a parent decision was recorded after the halt and the batten run was not resumed: run "lym batten run %s" from the prime`, slug)
	}
	return `; a parent decision was recorded after the halt and the run was not resumed: run "lym loom resume" in the task worktree`
}

// decisionAfter reports whether the run slug's decision record took a parent decision after since.
// It reports false when there is no way to read the record, and after a failed read, which is logged once per episode.
func (d *daemon) decisionAfter(slug string, since time.Time) bool {
	if d.deps.KnockOff.DecisionAfter == nil {
		return false
	}
	after, err := d.deps.KnockOff.DecisionAfter(slug, since)
	if err != nil {
		d.knockOffFailures.Fail(slug+"|decision", "dobbyengine: the run's decision record is unreadable; the chase names no decision", "slug", slug, "error", err)
		return false
	}
	d.knockOffFailures.Recover(slug+"|decision", "dobbyengine: the run's decision record reads again", "slug", slug)
	return after
}

// knockOffHaltLine renders the knock-off post of a halt at stop whose verdict is operator:
// the halt, what lym tried and the one action it asks for.
func knockOffHaltLine(slug string, stop knockOffStop) string {
	child := stop.reading
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s %s: %s, class %s, halt %d at this row; lym settled what its bounds allow and handed the halt back",
		knockOffPrefix, slug, child.Halt.Key, stopWhat(stop, child.CurrentProducer), child.Halt.Class, child.Halt.HaltsAtRow)
	if child.Error != "" {
		fmt.Fprintf(&b, "; waiting: %s", oneLineCut(pairRelative(child.Error, child.PairDir), runNoticeErrorMax))
	}
	wayForward := postWayForward
	if stop.battenRun {
		wayForward = battenPostWayForward
	}
	b.WriteString("; way forward: " + wayForward)
	return b.String()
}

// stallPostLine renders the post, made at now, of a silence of the orch.
// It names stall at stop, which stands unsettled because of it, and the way to bring the orch back.
func stallPostLine(now time.Time, slug string, stop knockOffStop, stall StallState, silence orchSilence) string {
	what := stopWhat(stop, stall.Row) + " with settle: orch"
	switch stall.Kind {
	case stallKindDriver:
		what = deadDriverWhat(stop.reading, stall.Row)
	case stallKindQuestion:
		what = fmt.Sprintf("the question #%d from %s is unanswered", stall.QuestionID, stall.Asker)
	case stallKindArbiter:
		what = stopWhat(stop, stall.Row) + " with its arbiter missing"
	case stallKindUnsettled:
		what = stopWhat(stop, stall.Row) + " with no settle stamp"
	case stallKindGate:
		what = fmt.Sprintf("a gate slot held at %s past its bound", stall.Row)
	case stallKindVerify:
		what = fmt.Sprintf("the verify at %s running past %s", stall.Row, keyName(gateHoldMinKey))
	case stallKindPause:
		what = stopWhat(stop, stall.Row) + ", " + stall.detail
	case stallKindIdle:
		what = fmt.Sprintf("running at %s with every agent idle since %s", stall.Row, stall.detail)
	case stallKindOverrun:
		what = fmt.Sprintf("running at %s %s", stall.Row, stall.detail)
	}
	minutes := int(now.Sub(stall.Since).Minutes())
	lasted := fmt.Sprintf(" for %d minutes", minutes)
	// The detail of these kinds names a start of its own, which the stall's length does not count from.
	if stall.Kind == stallKindIdle || stall.Kind == stallKindPause {
		lasted = fmt.Sprintf(", stalled for %d minutes", minutes)
	}
	silent, wayForward := silenceText(silence)
	return fmt.Sprintf("%s %s %s: %s%s; its chases go unanswered: %s; way forward: %s",
		knockOffPrefix, slug, stall.Key, what, lasted, silent, wayForward)
}
