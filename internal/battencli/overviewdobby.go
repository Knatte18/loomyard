// overviewdobby.go renders a worktree's dobby as the lines a beam's window draws above its orchs,
// and `lym beam status` prints the same lines.

package battencli

import (
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/durfmt"
	"github.com/Knatte18/loomyard/internal/logger"
)

const (
	// dobbyIndent opens every line under the dobby's header.
	dobbyIndent = "  "
	// dobbyNoRuns is the line of a dobby that drives no run.
	dobbyNoRuns = "no runs driven"
	// dobbyUnreadableFormat is the one line of a dobby whose view does not read, filled with its label.
	dobbyUnreadableFormat = "dobby %s: unreadable"
)

// dobbyLandNotice ends the line of a run that asks for a landing notice.
var dobbyLandNotice = configengine.KeyName(beamsetting.Module, dobbyengine.LandNoticeKey)

// DobbyLines renders the dobby labeled label as lines at now.
// The header gives beam.max_runs, and beam.hub_max_runs when the view carries it, while the dobby is alive.
// Otherwise it says the dobby is not running and how to start it.
// Each run it drives takes one line, with its cells and its last pass.
// What a run's cells say it owes ends its pass cell.
// The batch lines of a run's cells follow its line, indented one step further.
// Each released task with no run yet takes one line, saying that it is starting or naming everything that holds it back.
// A run that asks for a landing notice ends its line with beam.land_notice.
// Each pair a cancel kept takes one line with its age and the verb that removes it.
// A run whose cells are unreadable draws `status unreadable` in their place and takes no part in their column widths.
// A duration still growing renders in whole minutes, so the lines change at most once a minute.
func DobbyLines(label string, view dobbyengine.View, runCells map[string]RunCells, now time.Time) []string {
	header := fmt.Sprintf("dobby %s: alive, %s %d", label, maxRunsName(), view.MaxRuns)
	if view.HubMaxRuns != nil {
		header += fmt.Sprintf(", %s %d", hubMaxRunsName(), *view.HubMaxRuns)
	}
	if !view.Alive {
		header = fmt.Sprintf("dobby %s: not running; way forward: lym beam start", label)
	}

	slugWidth := 0
	for _, run := range view.Runs {
		slugWidth = max(slugWidth, len([]rune(run.Slug)))
	}
	for _, task := range view.Waiting {
		slugWidth = max(slugWidth, len([]rune(task.Slug)))
	}
	for _, kept := range view.Kept {
		slugWidth = max(slugWidth, len([]rune(kept.Slug)))
	}

	lines := []string{header}
	if len(view.Runs) == 0 {
		lines = append(lines, dobbyIndent+dobbyNoRuns)
	}
	stateWidth, stageWidth, inStageWidth := 0, 0, 0
	for _, run := range view.Runs {
		cells := runCells[run.Slug]
		if cells.Unreadable {
			continue
		}
		stateWidth = max(stateWidth, len([]rune(cells.State)))
		stageWidth = max(stageWidth, len([]rune(cells.Stage)))
		inStageWidth = max(inStageWidth, len([]rune(cells.InStage)))
	}
	for _, run := range view.Runs {
		cells := runCells[run.Slug]
		drawn := []string{padRight(run.Slug, slugWidth)}
		if cells.Unreadable {
			drawn = append(drawn, overviewStatusBroken)
		} else {
			drawn = append(drawn, padRight(cells.State, stateWidth), padRight(cells.Stage, stageWidth), padRight(cells.InStage, inStageWidth))
		}
		pass := dobbyRunPass(run, now)
		if cells.Owes != "" {
			pass += ", " + cells.Owes
		}
		drawn = append(drawn, pass)
		lines = append(lines, dobbyIndent+strings.Join(drawn, overviewColumnGap))
		for _, batch := range cells.Batches {
			lines = append(lines, dobbyIndent+dobbyIndent+batch)
		}
	}
	for _, task := range view.Waiting {
		lines = append(lines, dobbyIndent+padRight(task.Slug, slugWidth)+overviewColumnGap+dobbyTaskWait(task, view.MaxRuns, view.HubMaxRuns, now))
	}
	for _, kept := range view.Kept {
		age := "kept pair, age unknown"
		if !kept.Since.IsZero() {
			age = "kept pair, cancelled " + durfmt.FormatMinutes(now.Sub(kept.Since)) + " ago"
		}
		lines = append(lines, dobbyIndent+padRight(kept.Slug, slugWidth)+overviewColumnGap+age+"; way forward: lym fabric remove "+kept.Slug)
	}
	return lines
}

// overviewDobbyLines reads the dobby through reader and renders its lines at now, with each run's cells from cells.
// A dobby whose view does not read renders the one unreadable line instead.
func overviewDobbyLines(reader *DobbyViewReader, cells *DobbyRunCells, now time.Time) []string {
	view, err := reader.Read(now)
	if err != nil {
		logger.Debug("batten: reading the dobby for the overview failed", "dobby", reader.Label(), "err", err)
		return []string{fmt.Sprintf(dobbyUnreadableFormat, reader.Label())}
	}
	return DobbyLines(reader.Label(), view, cells.Of(view.Runs, now), now)
}

// dobbyRunPass renders a run's pass cell: a pass in flight, or the minutes since its last pass exited, or no pass yet.
// The cell then adds what the dobby's record says of the run.
func dobbyRunPass(run dobbyengine.ViewRun, now time.Time) string {
	pass := "no pass yet"
	switch {
	case run.PassInFlight:
		pass = "pass in flight"
	case !run.LastPassExit.IsZero():
		pass = "last pass " + durfmt.FormatMinutes(now.Sub(run.LastPassExit)) + " ago"
	}
	notes := []string{pass}
	if run.FullPassOwed {
		notes = append(notes, "full pass owed")
	}
	if run.OwnedElsewhere {
		notes = append(notes, "owned by another machine")
	}
	if run.FailingPassCount > 0 {
		notes = append(notes, fmt.Sprintf("failing %d× in a row: %s", run.FailingPassCount, firstLine(run.FailingPassError)))
	}
	if run.LandNotice {
		notes = append(notes, dobbyLandNotice)
	}
	return strings.Join(notes, ", ")
}

// dobbyTaskWait renders what a released task waits on, that nothing holds it back, or that it is starting.
// The last refused start is shown when one is recorded and the task is not starting.
// hubMaxRuns is beam.hub_max_runs, nil when the view carries none.
func dobbyTaskWait(task dobbyengine.WaitingTask, maxRuns int, hubMaxRuns *int, now time.Time) string {
	if task.Starting {
		return "starting"
	}
	if task.Ready() {
		line := "ready to start"
		if task.PlanAhead && len(task.Dependencies) > 0 {
			line += " ahead of dependencies " + strings.Join(task.Dependencies, ", ")
		}
		if task.Refusal != "" {
			return line + ", last refused start: " + firstLine(task.Refusal)
		}
		return line
	}
	var reasons []string
	if task.ReadyHold {
		reasons = append(reasons, "the beam is flagged ready: lym batten cancel "+task.Slug+" --remove")
	}
	if task.FrontFirst != "" {
		reasons = append(reasons, "front task "+task.FrontFirst+" runs first")
	}
	if len(task.Dependencies) > 0 && !task.PlanAhead {
		reasons = append(reasons, "dependencies "+strings.Join(task.Dependencies, ", "))
	}
	if task.OwnedElsewhere {
		reasons = append(reasons, "another machine's ownership")
	}
	if task.Paused {
		reasons = append(reasons, "a pause")
	}
	if task.BudgetReached != "" {
		reasons = append(reasons, "a reached budget: "+task.BudgetReached)
	}
	if len(task.OperatorSteps) > 0 {
		reasons = append(reasons, "a step only the operator can take: "+strings.Join(task.OperatorSteps, ", "))
	}
	if task.StartRefusal != "" {
		reasons = append(reasons, "a start batten refuses: "+firstLine(task.StartRefusal))
	}
	if !task.NextTry.IsZero() {
		backoff := "a backoff before the next start"
		if task.Refusal != "" {
			backoff = fmt.Sprintf("a refused start (%s)", firstLine(task.Refusal))
		}
		reasons = append(reasons, fmt.Sprintf("%s, retry in %s", backoff, durfmt.FormatMinutes(task.NextTry.Sub(now))))
	}
	if task.AtMaxRuns {
		reasons = append(reasons, fmt.Sprintf("%s %d", maxRunsName(), maxRuns))
	}
	if task.AtPlanAheadMax {
		reasons = append(reasons, fmt.Sprintf("runs ahead of their dependencies at %s %d", maxRunsName(), maxRuns))
	}
	if task.AtHubMaxRuns && hubMaxRuns != nil {
		reasons = append(reasons, fmt.Sprintf("%s %d", hubMaxRunsName(), *hubMaxRuns))
	}
	if wait := task.AccountWait; wait != nil {
		reason := "account room on " + wait.Account
		if wait.Forecast != "" {
			reason += ", forecast " + wait.Forecast
		}
		reasons = append(reasons, reason)
	}
	if task.HubUnread {
		reasons = append(reasons, "an unread "+hubMaxRunsName())
	}
	return "waits on " + strings.Join(reasons, "; ")
}

// firstLine returns the first line of text once the white space around the whole of text is removed.
func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return line
}
