// overview.go implements the hidden `overview` batten verb: the pane process of the runs strand
// that draws the window of the prime or of a beam, with its dobby's runs, the machine's Claude accounts
// and the orch lines of the worktree and of every beam below it.

package battencli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/durfmt"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/statuspane"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

const (
	overviewStarting     = string(runfsm.Starting)
	overviewStatusBroken = "status unreadable"
	overviewUnknown      = "-"
	overviewColumnGap    = "  "
	// overviewPausedFormat is the state cell of a run under a live pause; %s takes the minutes since the pause began.
	overviewPausedFormat = "paused %s"
	// overviewDialogFormat is the state cell of a run whose agent waits on a dialog;
	// %s takes the minutes since the session's newest ask.
	overviewDialogFormat = "waits on a dialog %s"
	// overviewPushOwed is the Owes text of a run holding an owed push; the push's last error follows when one is recorded.
	overviewPushOwed = "push owed"
	// overviewCodeTipFormat is the Owes text of a run whose code tip origin lacks; %s takes the tip's leading characters.
	overviewCodeTipFormat = "code tip %s missing on origin"
	// overviewCodeTipLength is how many leading characters of the code tip the Owes text shows.
	overviewCodeTipLength = 12
	// overviewImplementerSeparator joins the implementer row and its implementer in a stage cell.
	overviewImplementerSeparator = " · "
	// overviewBatchCountFormat is the first batch line of a run at the implementer row;
	// it takes the done batches, all batches and the batches left.
	overviewBatchCountFormat = "batches: %d of %d done, %d left"
	// overviewTokensFormat is a known token cell; it takes the fresh tokens and the cache reads.
	overviewTokensFormat = "%s fresh, %s cached"
	// overviewAgentIndent sets a batch's agent lines in under the batch's line.
	overviewAgentIndent = "    "
	// overviewBatchWaits is the state of a batch not begun yet.
	overviewBatchWaits = "waits"
	// overviewBatchAsksParent is the state of a batch that waits on an answer from the run's parent.
	overviewBatchAsksParent = "asks the parent"
	// overviewBatchRunning is the state of a begun batch while the child's row runs.
	overviewBatchRunning = "running"
	// overviewBatchStopped is the state of a begun batch while the child's row does not run.
	overviewBatchStopped = "stopped"
)

// overviewRun is what one poll learned about one batten run.
type overviewRun struct {
	// Slug is the run's id, which is the task worktree's slug.
	Slug string
	// StartedAt is the seed's start time; zero when the seed is unreadable or carries none.
	StartedAt time.Time
	// Batten is the poll of batten's own status file.
	Batten statuspane.StatusPoll
	// Child is the poll of the task worktree's status file; the zero poll unless batten is in Run-Shed.
	Child statuspane.StatusPoll
	// PausedAt is when the live pause covering the run began; zero when none covers it.
	PausedAt time.Time
	// Recipe is the recipe the run's own seed names; empty while the seed is unreadable.
	Recipe string
	// ChildRecipe is the recipe the child's seed names; empty when unknown.
	ChildRecipe string
	// ChildImplementer is the name of the child's implementer while the child stands at the implementer row;
	// empty at every other row.
	ChildImplementer string
	// ChildWeave is the implementer's batches and agents while the child stands at the implementer row;
	// empty at every other row, and its batches empty before the implementer records them.
	ChildWeave childWeave
	// ChildOnDialog reports that a session of the child waits on a dialog while the child's row runs.
	// ChildDialogSince is the time of the waiting session's newest ask, zero when unknown.
	ChildOnDialog    bool
	ChildDialogSince time.Time
}

// RunCells is what a dobby's lines draw of one run between its slug and its pass cell.
type RunCells struct {
	// State is the word the board shows for the run, which follows from batten's state and row.
	// It reads `paused <minutes>` while a live pause covers a running, paused or starting run.
	// A running run no pause covers reads `waits on a dialog <minutes>` while an agent of it waits on one.
	State string
	// Stage is the row the run is in, numbered from its recipe, the child's row while batten runs the child.
	Stage string
	// InStage is the time since the stage began, in whole minutes.
	InStage string
	// Unreadable reports that the run's status, or the status of the child it runs, failed to read twice in a row;
	// the other fields are then empty.
	Unreadable bool
	// Owes is what the run's act rule waits on when that is an owed push or a code tip origin lacks:
	// the push with its last error, or the tip with the machine that owes it.
	// It is empty when the run waits on neither.
	Owes string
	// Batches is drawn under the run while its child stands at the implementer row with batches recorded.
	// Its first line says how many batches are done and left, with the tokens they used.
	// Then each batch takes a line with its number, state, card count, tokens and cards, followed by its agents.
	// It is empty otherwise.
	Batches []string
}

// overviewRunCells builds the cells of run at now.
// A run with no status shows as `starting` with no stage.
// While batten is in Run-Shed and the task worktree's status is found, the stage is that worktree's current producer.
// Otherwise the stage is batten's own current producer.
// The state is batten's own word; DobbyRunCells.Of turns it into the word the board shows.
func overviewRunCells(run overviewRun, now time.Time) RunCells {
	inRunShed := run.Batten.Found && run.Batten.Value.CurrentProducer == battenrecipe.NameRunShed
	if run.Batten.Unreadable || (inRunShed && run.Child.Unreadable) {
		return RunCells{Unreadable: true}
	}

	state, stage := overviewStarting, overviewUnknown
	var stageStarted time.Time
	var batches []string
	if run.Batten.Found {
		status := run.Batten.Value
		state, stage = string(status.State), overviewStage(run.Recipe, status.CurrentProducer)
		stageStarted, _ = lastEntryEnd(status)
		if inRunShed && run.Child.Found {
			stage = overviewChildStage(run)
			if childStarted, ok := lastEntryEnd(run.Child.Value); ok {
				stageStarted = childStarted
			}
			if len(run.ChildWeave.Batches) > 0 {
				batches = overviewBatchLines(run.ChildWeave, run.Child.Value.State, now)
			}
		}
	}
	if stageStarted.IsZero() {
		stageStarted = run.StartedAt
	}

	switch {
	case !run.PausedAt.IsZero() && (state == string(shedengine.StateRunning) || state == string(shedengine.StatePaused) || state == overviewStarting):
		state = fmt.Sprintf(overviewPausedFormat, overviewSince(run.PausedAt, now))
	case run.ChildOnDialog && state == string(shedengine.StateRunning):
		state = fmt.Sprintf(overviewDialogFormat, overviewSince(run.ChildDialogSince, now))
	}
	return RunCells{State: state, Stage: stage, InStage: overviewSince(stageStarted, now), Batches: batches}
}

// overviewBatchLines draws the batches of the implementer row at now, childState being the shed state of the child's row.
// The first line says how many are done and left.
// It adds the tokens the batches used when any is known.
// Then each batch takes a line with its number, state, card count, tokens and cards.
// Each of its agents takes a line under it, and the batch's tokens are its agents' sum.
// A batch is left until it is done, so a failed batch awaiting its retry counts as left.
func overviewBatchLines(weave childWeave, childState shedengine.State, now time.Time) []string {
	done := 0
	var total weaveTokens
	var agentRows [][]string
	batchRows := make([][]string, len(weave.Batches))
	for i, batch := range weave.Batches {
		if batch.Terminal && batch.Status == runplan.DigestStatusDone {
			done++
		}
		var tokens weaveTokens
		for _, agent := range weave.Agents[batch.Number] {
			tokens = tokens.plus(agent.Tokens)
			agentRows = append(agentRows, overviewAgentCells(agent, childState, now))
		}
		total = total.plus(tokens)
		batchRows[i] = []string{
			fmt.Sprintf("%02d", batch.Number), overviewBatchState(batch, childState, now),
			overviewCardCount(len(batch.Cards)), overviewTokenCell(tokens), strings.Join(batch.Cards, ", "),
		}
	}

	count := fmt.Sprintf(overviewBatchCountFormat, done, len(weave.Batches), len(weave.Batches)-done)
	if total.Known {
		count += "; " + overviewTokenCell(total)
	}
	lines := []string{count}
	batchWidths, agentWidths := columnWidths(batchRows), columnWidths(agentRows)
	next := 0
	for i, batch := range weave.Batches {
		lines = append(lines, alignedLine(batchRows[i], batchWidths))
		for range weave.Agents[batch.Number] {
			lines = append(lines, overviewAgentIndent+alignedLine(agentRows[next], agentWidths))
			next++
		}
	}
	return lines
}

// overviewAgentCells words one agent's label, state and tokens at now.
// childState is the shed state of the child's row.
// An agent with an outcome shows it with its time from start to its newest activity.
// One with none shows as running with its time so far while the child's row runs, and as stopped otherwise.
// A time that cannot be read leaves the duration out.
func overviewAgentCells(agent weaveAgent, childState shedengine.State, now time.Time) []string {
	var state string
	switch {
	case agent.Outcome != "":
		state = withBatchDuration(agent.Outcome, agent.Start, agent.Last)
	case childState != shedengine.StateRunning:
		state = withBatchDuration(overviewBatchStopped, agent.Start, agent.Last)
	default:
		state = withBatchDuration(overviewBatchRunning, agent.Start, now)
	}
	return []string{agent.Label, state, overviewTokenCell(agent.Tokens)}
}

// overviewCardCount words a batch's number of cards.
func overviewCardCount(cards int) string {
	if cards == 1 {
		return "1 card"
	}
	return fmt.Sprintf("%d cards", cards)
}

// overviewTokenCell words tokens as fresh tokens and cache reads, and overviewUnknown when they are unknown.
func overviewTokenCell(tokens weaveTokens) string {
	if !tokens.Known {
		return overviewUnknown
	}
	return fmt.Sprintf(overviewTokensFormat, overviewTokenCount(tokens.Fresh), overviewTokenCount(tokens.CacheRead))
}

// overviewTokenCount renders a token count: the plain number under a thousand, and thousands rounded down with a `k`.
// From a million on it renders millions to one decimal with an `M`.
func overviewTokenCount(n int64) string {
	switch {
	case n < 1000:
		return fmt.Sprint(n)
	case n < 1_000_000:
		return fmt.Sprintf("%dk", n/1000)
	}
	return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
}

// columnWidths returns the widest cell of each column of rows, in runes.
func columnWidths(rows [][]string) []int {
	var widths []int
	for _, row := range rows {
		for i, cell := range row {
			if i == len(widths) {
				widths = append(widths, 0)
			}
			widths[i] = max(widths[i], len([]rune(cell)))
		}
	}
	return widths
}

// alignedLine joins cells with the column gap, each cell but the last padded to its column's width.
func alignedLine(cells []string, widths []int) string {
	padded := make([]string, len(cells))
	for i, cell := range cells {
		padded[i] = cell
		if i < len(cells)-1 {
			padded[i] = padRight(cell, widths[i])
		}
	}
	return strings.Join(padded, overviewColumnGap)
}

// overviewBatchState words the state of batch at now, childState being the shed state of the child's row.
// A terminal batch shows its status and how long it took, and a running one how long it has run.
// A begun batch that is not terminal shows as stopped while the child's row does not run.
// A time that cannot be read leaves the duration out.
func overviewBatchState(batch runplan.BatchProgress, childState shedengine.State, now time.Time) string {
	switch {
	case !batch.Begun:
		return overviewBatchWaits
	case batch.Terminal:
		return withBatchDuration(batch.Status, batch.BegunAt, batch.EndedAt)
	case batch.Status == runplan.DigestStatusWaiting:
		return overviewBatchAsksParent
	case childState != shedengine.StateRunning:
		return overviewBatchStopped
	}
	return withBatchDuration(overviewBatchRunning, batch.BegunAt, now)
}

// withBatchDuration follows word with the whole minutes from start to end, and returns word alone when either is zero.
func withBatchDuration(word string, start, end time.Time) string {
	if start.IsZero() || end.IsZero() {
		return word
	}
	return word + " " + durfmt.FormatMinutes(end.Sub(start))
}

// rowsBeforeRunShed returns the batten rows before Run-Shed, parsing the recipe built into the binary once.
var rowsBeforeRunShed = sync.OnceValue(battenrecipe.RowsBeforeRunShed)

// overviewState returns the word the board shows for status, which follows from its shed state and row.
// The run has started once batten is at Run-Shed or later, and is landing at Land or Worktree-Teardown.
func overviewState(status shedengine.Status) string {
	row := status.CurrentProducer
	started := row != "" && !slices.Contains(rowsBeforeRunShed(), row)
	landing := row == battenrecipe.NameLand || row == battenrecipe.NameWorktreeTeardown
	return string(runfsm.TransitionState(status.State, started, landing))
}

// recipeEntryNumbers holds the entry numbers by row, a map[string]int, of each recipe parsed so far.
// A recipe is built into the binary, so its numbers never change.
var recipeEntryNumbers sync.Map

// overviewEntryNumber returns the entry number row has in the named recipe;
// false when the recipe is empty or unreadable or does not hold the row.
func overviewEntryNumber(recipe, row string) (int, bool) {
	if recipe == "" {
		return 0, false
	}
	numbers, parsed := recipeEntryNumbers.Load(recipe)
	if !parsed {
		rows, err := loomrecipe.Rows(recipe)
		if err != nil {
			return 0, false
		}
		numbers, _ = recipeEntryNumbers.LoadOrStore(recipe, loomrecipe.EntryNumbers(rows))
	}
	number, ok := numbers.(map[string]int)[row]
	return number, ok
}

// overviewStage draws row as `<n>. <row>`, n being its entry number in the named recipe;
// the row alone when its number cannot be read.
func overviewStage(recipe, row string) string {
	number, ok := overviewEntryNumber(recipe, row)
	if !ok {
		return row
	}
	return fmt.Sprintf("%d. %s", number, row)
}

// overviewChildStage draws the child's current row of a run in Run-Shed as `<Run-Shed's number>.<child number> <row>`;
// the row alone when either number cannot be read.
// The child's implementer follows the row when it is known: `6.17 Weave · Weaver`.
func overviewChildStage(run overviewRun) string {
	row := run.Child.Value.CurrentProducer
	if run.ChildImplementer != "" {
		row += overviewImplementerSeparator + run.ChildImplementer
	}
	parent, parentOK := overviewEntryNumber(run.Recipe, battenrecipe.NameRunShed)
	child, childOK := overviewEntryNumber(run.ChildRecipe, run.Child.Value.CurrentProducer)
	if !parentOK || !childOK {
		return row
	}
	return fmt.Sprintf("%d.%d %s", parent, child, row)
}

// lastEntryEnd returns the end of status's last history entry: its last_at when set, else its at;
// false when there is no entry or the time does not parse.
func lastEntryEnd(status shedengine.Status) (time.Time, bool) {
	if len(status.History) == 0 {
		return time.Time{}, false
	}
	last := status.History[len(status.History)-1]
	for _, value := range []string{last.LastAt, last.At} {
		if value == "" {
			continue
		}
		parsed, err := time.Parse(time.RFC3339, value)
		return parsed, err == nil
	}
	return time.Time{}, false
}

// overviewSince renders the time from start to now in whole minutes, or overviewUnknown when start is unknown.
func overviewSince(start, now time.Time) string {
	if start.IsZero() {
		return overviewUnknown
	}
	return durfmt.FormatMinutes(now.Sub(start))
}

// padRight pads s with spaces to width runes.
func padRight(s string, width int) string {
	if missing := width - len([]rune(s)); missing > 0 {
		return s + strings.Repeat(" ", missing)
	}
	return s
}

// DobbyRunCells reads the RunCells of the batten runs of a hub's prime.
// It reads the seeds, the status files and the pause record without their locks, and writes nothing.
// It is not safe for concurrent use.
type DobbyRunCells struct {
	prime *lymcwd.Location
	// pauseRecord is the path of the hub's pause record.
	pauseRecord string
	// childStatus returns the path of the status file of the task worktree slug names; a test replaces it.
	childStatus func(slug string) (string, error)
	// childPair returns the task worktree location of slug; a test replaces it.
	childPair func(slug string) (*lymcwd.Location, error)
	// childImplementer returns the name, batches and agents of the implementer of the task worktree of slug at now.
	// A test replaces it.
	childImplementer func(slug string, now time.Time) (string, childWeave)
	// sessions reads the agents' tokens and spans from their transcripts; nil leaves the agents out.
	sessions *weaveSessions

	battenCaches map[string]*statuspane.StatusCache
	childCaches  map[string]*statuspane.StatusCache
	// seeds holds the decoded seed by slug, which is read again only when its file's modification time changes:
	// a run's seed is write-once, but a slug whose record was removed can be seeded again.
	seeds map[string]cachedSeed
	// pairs holds the resolved task worktree location by slug while its directory exists and the run stays in Run-Shed;
	// the pair's anchor can move between two runs, so a later Run-Shed spell resolves it again.
	pairs map[string]*lymcwd.Location
	// childRecipes holds the recipe a child's seed names by slug;
	// a seed is write-once, so a decoded one is never read again while the run stays in Run-Shed.
	// The entry goes with the pair's, since a later run in the pair has a seed of its own.
	childRecipes map[string]string
	// pauses holds the pause record.
	pauses heldRead[pauserecord.Record]
	// weaverStates holds the implementer's state by slug, nil where the implementer has recorded none.
	weaverStates map[string]*heldRead[*weaverengine.State]
	// dialogs holds the dialog wait by slug.
	dialogs map[string]*heldRead[dialogWait]
}

// dialogWait is whether a session of a task worktree waits on a dialog, and since when.
// since is zero when none waits or the time is unknown.
type dialogWait struct {
	waits bool
	since time.Time
}

// cachedSeed is a decoded seed with the modification time its file had before it was read.
type cachedSeed struct {
	seed    shedrun.Seed
	modTime time.Time
}

// NewDobbyRunCells returns the reader of the runs of prime, with the pause coverage read from the record at pauseRecord.
func NewDobbyRunCells(prime *lymcwd.Location, pauseRecord string) *DobbyRunCells {
	r := &DobbyRunCells{
		prime:        prime,
		pauseRecord:  pauseRecord,
		battenCaches: map[string]*statuspane.StatusCache{},
		childCaches:  map[string]*statuspane.StatusCache{},
		seeds:        map[string]cachedSeed{},
		pairs:        map[string]*lymcwd.Location{},
		childRecipes: map[string]string{},
		weaverStates: map[string]*heldRead[*weaverengine.State]{},
		dialogs:      map[string]*heldRead[dialogWait]{},
	}
	r.childPair = r.resolveChildPair
	r.childStatus = r.resolveChildStatus
	r.childImplementer = r.resolveChildImplementer
	return r
}

// runOwes words what the act rule of run waits on when the view says it is an owed push or a code tip origin lacks.
// It is empty when the run waits on neither.
func runOwes(run dobbyengine.ViewRun) string {
	switch {
	case run.PushOwed:
		if run.PushOwedError == "" {
			return overviewPushOwed
		}
		return overviewPushOwed + ": " + firstLine(run.PushOwedError)
	case run.CodeTipOwed != "":
		tip := run.CodeTipOwed
		if len(tip) > overviewCodeTipLength {
			tip = tip[:overviewCodeTipLength]
		}
		owes := fmt.Sprintf(overviewCodeTipFormat, tip)
		if run.CodeTipMachine != "" {
			owes += ", owed by " + run.CodeTipMachine
		}
		return owes
	}
	return ""
}

// Of returns the RunCells of each of runs at now, by slug.
// A status that fails to read once keeps the cells of its previous read;
// a pause record that does not read covers nothing.
// A run whose cells read also carries in Owes what its act rule waits on, as its view run says.
func (r *DobbyRunCells) Of(runs []dobbyengine.ViewRun, now time.Time) map[string]RunCells {
	record, err := r.pauses.get(now, []string{r.pauseRecord}, func() (pauserecord.Record, error) { return pauserecord.Read(r.pauseRecord) })
	if err != nil {
		logger.Debug("batten: reading the pause record for the overview failed", "err", err)
		record = pauserecord.Record{}
	}
	cells := make(map[string]RunCells, len(runs))
	for _, viewRun := range runs {
		run := r.poll(viewRun.Slug, now)
		if entry, covered := record.Covering(viewRun.Slug); covered {
			run.PausedAt = entry.PausedAt
		}
		runCells := overviewRunCells(run, now)
		if run.Batten.Found && runCells.State == string(run.Batten.Value.State) {
			runCells.State = overviewState(run.Batten.Value)
		}
		if !runCells.Unreadable {
			runCells.Owes = runOwes(viewRun)
		}
		cells[viewRun.Slug] = runCells
	}
	return cells
}

// resolveChildPair returns the location of the task worktree of slug.
func (r *DobbyRunCells) resolveChildPair(slug string) (*lymcwd.Location, error) {
	pair, ok := r.pairs[slug]
	if !ok {
		resolved, err := lymcwd.ResolveWorktree(fabricengine.WorktreePath(r.prime, slug))
		if err != nil {
			return nil, err
		}
		pair = resolved
		r.pairs[slug] = pair
	}
	return pair, nil
}

// resolveChildStatus returns the status file of the task worktree of slug.
func (r *DobbyRunCells) resolveChildStatus(slug string) (string, error) {
	pair, err := r.childPair(slug)
	if err != nil {
		return "", err
	}
	return shedrun.StatusFile(pair, shedrun.SelfRunID), nil
}

// resolveChildImplementer returns the name of the implementer of the task worktree of slug at now.
// It adds the batches the implementer's state file records, and each batch's attempts when r reads sessions.
// All are empty when the worktree does not resolve.
// The batches and agents are empty when the state file is missing or does not load.
func (r *DobbyRunCells) resolveChildImplementer(slug string, now time.Time) (string, childWeave) {
	pair, err := r.childPair(slug)
	if err != nil {
		logger.Debug("batten: resolving a task worktree for the overview's implementer failed", "slug", slug, "err", err)
		return "", childWeave{}
	}
	anchor := pair.AnchorPath()
	statePath := filepath.Join(anchor, filepath.FromSlash(weaverengine.StateRel()))
	st, err := heldFor(r.weaverStates, slug).get(now, []string{statePath}, func() (*weaverengine.State, error) {
		return weaverengine.LoadState(weaverengine.Dir(anchor), weaverengine.ScratchDir(anchor))
	})
	if err != nil {
		logger.Debug("batten: reading Weaver's state for the overview failed", "slug", slug, "err", err)
	}
	if err != nil || st == nil {
		return weaverengine.Title, childWeave{}
	}
	weave := childWeave{Batches: runplan.Progress(&st.State)}
	if r.sessions == nil {
		return weaverengine.Title, weave
	}
	dirs := []string{pair.WorktreePath()}
	if anchor != dirs[0] {
		dirs = append(dirs, anchor)
	}
	weave.Agents = weaverAgents(st.Attempts, r.sessions.read(dirs, weaverLive(st.Attempts), now))
	return weaverengine.Title, weave
}

// childDialog returns the dialog wait of the task worktree of slug at now.
// A wait that begins or ends while the child's status stands still shows once the refresh interval has passed.
// It returns no wait when the worktree or its sessions do not read.
func (r *DobbyRunCells) childDialog(slug string, now time.Time) dialogWait {
	pair, err := r.childPair(slug)
	if err != nil {
		logger.Debug("batten: resolving a task worktree for the overview's dialog waits failed", "slug", slug, "err", err)
		return dialogWait{}
	}
	statusPath := shedrun.StatusFile(pair, shedrun.SelfRunID)
	wait, err := heldFor(r.dialogs, slug).get(now, []string{statusPath}, func() (dialogWait, error) {
		sessions, err := shuttleengines.ReadDialogWaits(fabricengine.ConfigDirs(pair), pair.AnchorPath(), now)
		if err != nil || len(sessions) == 0 {
			return dialogWait{}, err
		}
		return dialogWait{waits: true, since: sessions[0].State.Since}, nil
	})
	if err != nil {
		logger.Debug("batten: reading a task worktree's dialog waits for the overview failed", "slug", slug, "err", err)
	}
	return wait
}

// forgetPair drops what is held of the task worktree of slug but its recipe.
func (r *DobbyRunCells) forgetPair(slug string) {
	delete(r.pairs, slug)
	delete(r.weaverStates, slug)
	delete(r.dialogs, slug)
}

// resolveChildRecipe returns the recipe the seed of the task worktree of slug names, empty when the seed is absent.
func (r *DobbyRunCells) resolveChildRecipe(slug string) (string, error) {
	if recipe, ok := r.childRecipes[slug]; ok {
		return recipe, nil
	}
	pair, err := r.childPair(slug)
	if err != nil {
		return "", err
	}
	seed, found, err := shedrun.ReadSeed(pair, shedrun.SelfRunID)
	if err != nil || !found {
		return "", err
	}
	r.childRecipes[slug] = seed.Recipe
	return seed.Recipe, nil
}

// readSeed returns the seed of slug's run, and false when it is absent or does not read.
func (r *DobbyRunCells) readSeed(slug string) (shedrun.Seed, bool) {
	info, err := os.Stat(shedrun.SeedFile(r.prime, slug))
	if err != nil {
		if !os.IsNotExist(err) {
			logger.Debug("batten: reading a seed for the overview failed", "slug", slug, "err", err)
		}
		delete(r.seeds, slug)
		return shedrun.Seed{}, false
	}
	if cached, ok := r.seeds[slug]; ok && cached.modTime.Equal(info.ModTime()) {
		return cached.seed, true
	}
	delete(r.seeds, slug)
	seed, found, err := shedrun.ReadSeed(r.prime, slug)
	if err != nil {
		logger.Debug("batten: reading a seed for the overview failed", "slug", slug, "err", err)
	}
	if err != nil || !found {
		return shedrun.Seed{}, false
	}
	r.seeds[slug] = cachedSeed{seed: seed, modTime: info.ModTime()}
	return seed, true
}

// poll builds the overviewRun of slug at now from its seed and from batten's status.
// While batten's current producer is Run-Shed, it adds the child's status and recipe, a running child's dialog wait,
// and the child's implementer with its batches and agents while the child stands at the implementer row.
func (r *DobbyRunCells) poll(slug string, now time.Time) overviewRun {
	run := overviewRun{Slug: slug}

	if seed, found := r.readSeed(slug); found {
		run.Recipe = seed.Recipe
		if startedAt, err := time.Parse(time.RFC3339, seed.StartedAt); err == nil {
			run.StartedAt = startedAt
		}
	}

	if info, err := os.Stat(fabricengine.WorktreePath(r.prime, slug)); err != nil || !info.IsDir() {
		r.forgetPair(slug)
	}

	run.Batten = cacheFor(r.battenCaches, slug).Poll(shedrun.StatusFile(r.prime, slug))
	if run.Batten.Found && run.Batten.Value.CurrentProducer == battenrecipe.NameRunShed {
		path, err := r.childStatus(slug)
		if err != nil {
			logger.Debug("batten: resolving a task worktree for the overview failed", "slug", slug, "err", err)
		} else {
			run.Child = cacheFor(r.childCaches, slug).Poll(path)
		}
		if run.Child.Found && run.Child.Value.CurrentProducer == loomshed.NameWeave {
			run.ChildImplementer, run.ChildWeave = r.childImplementer(slug, now)
		}
		if run.Child.Found && run.Child.Value.State == shedengine.StateRunning {
			wait := r.childDialog(slug, now)
			run.ChildOnDialog, run.ChildDialogSince = wait.waits, wait.since
		}
		recipe, err := r.resolveChildRecipe(slug)
		if err != nil {
			logger.Debug("batten: reading a child seed for the overview failed", "slug", slug, "err", err)
		}
		run.ChildRecipe = recipe
	} else {
		r.forgetPair(slug)
		delete(r.childRecipes, slug)
	}
	return run
}

// cacheFor returns the cache of slug in caches, creating it on first use.
func cacheFor(caches map[string]*statuspane.StatusCache, slug string) *statuspane.StatusCache {
	cache, ok := caches[slug]
	if !ok {
		cache = statuspane.NewStatusCache()
		caches[slug] = cache
	}
	return cache
}

// overviewSource draws a beam's window:
// the lines of its dobby, then the account block, then the orch lines of the beam and of every beam below it.
// It is not safe for concurrent use.
type overviewSource struct {
	now func() time.Time
	// orchPaths locates the state file of the window's own orch, labelled orchLabel;
	// the frame reads it alone when orchs is nil or fails.
	orchPaths orchengine.Paths
	orchLabel string
	// orchs returns the paths of the orchs the window shows, with the slug label of each, empty for the prime.
	orchs func() ([]orchengine.Paths, []string, error)
	// orchCaches holds one state cache per orch, by state file path.
	orchCaches map[string]*statuspane.Cache[orchengine.State]
	thresholds overviewThresholds
	// dobby renders the lines of the window's dobby at now; nil draws no dobby section.
	dobby func(now time.Time) []string
	// accounts renders the account block at now; nil draws none.
	accounts func(now time.Time) []string
}

// newOverviewSource returns the source of the window of worktree, in the hub of prime.
// It draws the orchs against thresholds and reads the time from now.
// It lists the orchs again only once the refresh interval has passed.
func newOverviewSource(prime, worktree *lymcwd.Location, thresholds overviewThresholds, now func() time.Time) *overviewSource {
	label := worktree.WorktreeName
	if label == prime.WorktreeName {
		label = ""
	}
	type orchList struct {
		paths  []orchengine.Paths
		labels []string
	}
	var listed heldRead[orchList]
	parents := NewDobbyParents(prime)
	return &overviewSource{
		now:       now,
		orchPaths: orchcli.PrimePaths(worktree),
		orchLabel: label,
		orchs: func() ([]orchengine.Paths, []string, error) {
			orchs, err := listed.get(now(), nil, func() (orchList, error) {
				parents.ForgetBoardAnswers()
				parents.ForgetChangedOrigins()
				paths, labels, err := windowOrchPaths(prime, worktree.WorktreeName, parents.Of)
				return orchList{paths: paths, labels: labels}, err
			})
			return orchs.paths, orchs.labels, err
		},
		orchCaches: map[string]*statuspane.Cache[orchengine.State]{},
		thresholds: thresholds,
	}
}

// windowOrchPaths returns the orch paths of the orchs the window of the worktree named worktree shows.
// The orchs are listed in the hub of prime.
// Each beam's orch path is labelled with the slug of its worktree, and the prime's with an empty label.
// parentOf answers the worktree a beam was forked from, "" for the prime.
func windowOrchPaths(prime *lymcwd.Location, worktree string, parentOf func(slug string) (string, error)) ([]orchengine.Paths, []string, error) {
	locations, err := orchcli.HubOrchs(prime)
	if err != nil {
		return nil, nil, err
	}
	shown := orchsAtOrBelow(prime.WorktreeName, worktree, locations, parentOf)
	paths := make([]orchengine.Paths, len(shown))
	labels := make([]string, len(shown))
	for i, location := range shown {
		paths[i] = orchcli.PrimePaths(location)
		if location.WorktreeName != prime.WorktreeName {
			labels[i] = location.WorktreeName
		}
	}
	return paths, labels, nil
}

// orchsAtOrBelow keeps, in order, the orch locations the window of the worktree named worktree shows.
// The prime's window, the prime being named primeName, shows every location.
// A beam's window shows the beam's own location.
// It also shows every location whose parent chain, read through parentOf, reaches the beam.
// A location whose parent chain does not read is left out.
func orchsAtOrBelow(primeName, worktree string, locations []*lymcwd.Location, parentOf func(slug string) (string, error)) []*lymcwd.Location {
	if worktree == primeName {
		return locations
	}
	var shown []*lymcwd.Location
	for _, location := range locations {
		below, err := atOrBelow(location.WorktreeName, worktree, primeName, parentOf)
		if err != nil {
			logger.Debug("batten: reading a beam's parent chain for the overview failed", "beam", location.WorktreeName, "err", err)
			continue
		}
		if below {
			shown = append(shown, location)
		}
	}
	return shown
}

// atOrBelow reports whether the worktree named slug is the one named worktree or descends from it.
// parentOf answers the worktree a beam was forked from, and primeName names the prime.
func atOrBelow(slug, worktree, primeName string, parentOf func(slug string) (string, error)) (bool, error) {
	visited := map[string]bool{}
	for slug != "" && slug != primeName {
		if slug == worktree {
			return true, nil
		}
		if visited[slug] {
			return false, fmt.Errorf("parent chain revisits %q", slug)
		}
		visited[slug] = true
		parent, err := parentOf(slug)
		if err != nil {
			return false, err
		}
		slug = parent
	}
	return false, nil
}

// orchLines returns one orch line per orch the window shows that has a state file to show.
func (s *overviewSource) orchLines() []string {
	paths, labels := []orchengine.Paths{s.orchPaths}, []string{s.orchLabel}
	if s.orchs != nil {
		listed, listedLabels, err := s.orchs()
		if err != nil {
			logger.Debug("batten: listing the hub's orchs for the overview failed", "err", err)
		} else {
			paths, labels = listed, listedLabels
		}
	}
	var lines []string
	for i, orchPaths := range paths {
		cache, ok := s.orchCaches[orchPaths.StatePath]
		if !ok {
			cache = newOrchStateCache(orchPaths)
			s.orchCaches[orchPaths.StatePath] = cache
		}
		if line, ok := overviewLabeledOrchLine(labels[i], cache.Poll(orchPaths.StatePath), s.thresholds); ok {
			lines = append(lines, line)
		}
	}
	return lines
}

// frame returns the window's frame: the dobby's lines, then the account block and the orch lines,
// each after a blank line.
// A missing section leaves out the blank line with it.
// It reads the orch states, the run records, the status files and the dobby's record without their locks.
// It writes nothing but what an account read writes.
func (s *overviewSource) frame() statuspane.Frame {
	now := s.now()
	var lines []string
	if s.dobby != nil {
		lines = s.dobby(now)
	}
	var accounts []string
	if s.accounts != nil {
		accounts = s.accounts(now)
	}
	for _, section := range [][]string{accounts, s.orchLines()} {
		if len(section) == 0 {
			continue
		}
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, section...)
	}
	return statuspane.Frame{Lines: lines}
}

// worktreeHasDobby reports whether the worktree named worktree runs a dobby:
// the prime, or a beam among those beams lists.
// A task pair has none.
func worktreeHasDobby(prime *lymcwd.Location, worktree string, beams func() ([]dobbyengine.BeamPair, error)) (bool, error) {
	if worktree == prime.WorktreeName {
		return true, nil
	}
	pairs, err := beams()
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(pairs, func(pair dobbyengine.BeamPair) bool { return pair.Slug == worktree }), nil
}

// overviewCmd builds the hidden `overview` subcommand:
// the pane process of the runs strand that draws the window of the prime or of a beam.
// It reads the orch config once, at start.
func (c *battenCLI) overviewCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "overview",
		Short:       "draw a beam's window: its dobby and its orchs (run by the runs strand of the prime and of each beam)",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `Can be used to follow at a glance what runs under a worktree, what waits and what it costs.

It draws the window of the prime or the beam it runs in.
First comes the worktree's dobby: whether it is alive, its ` + maxRunsName() + `, each
run it drives with its state, stage, time in the stage and last pass, and each
released task it has not started with what the task waits on, a task it is
starting showing as starting until its run is listed; a run that asks for a
landing notice shows ` + dobbyLandNotice + `. A run at the implementer row lists its batches under it: how many are done and left with the tokens
they used, then each batch with its state, its time, its card count, its
tokens and its cards, and under it each agent that worked on it with its
state, time and tokens. Tokens show as fresh tokens and cache reads, read from
the session transcripts every 30 seconds. Below it come the hub's Claude
accounts registered on this machine, each named by its letters and number, such as
A, B [1], with each usage window's use, reset, reading age and forecast, a
window the account's plan lacks named absent, a reading older than its window
marked stale and an active usage limit's block, then the account a fresh auto
session takes; they are read again every 30 seconds. Below them comes one
orch line per orch -- the session's context reading against the soft and hard
thresholds, its cycle phase and cycle count -- for the worktree's own orch and
the orch of every beam below it; the prime's window shows every orch. It redraws
in place until it is signalled. A source is read again when the file watched for
it changes; a change no watched file shows, such as a dialog an agent waits on,
a dobby that died, a changed beam.yaml or a run another dobby drives, shows
within 30 seconds.
It runs from the prime and from any beam.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			out := cmd.OutOrStdout()

			cwd, err := lymcwd.CwdFrom(ctx)
			if err != nil {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}
			acting, err := lymcwd.Resolve(cwd)
			if err != nil {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}
			prime, err := ResolveBattenPrime(acting)
			if err != nil {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}
			pauseGeom, err := hubgeom.PauseGeometry(prime)
			if err != nil {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}

			source := newOverviewSource(prime, acting, loadOverviewThresholds(prime), time.Now)
			accounts := &accountBlock{read: func() (shuttleengine.AccountOverview, bool, error) { return hubgeom.ReadAccountOverview(prime) }}
			source.accounts = accounts.lines
			worktree := acting.WorktreeName
			hasDobby, err := worktreeHasDobby(prime, worktree, hubgeom.DobbyStart(prime).Beams)
			if err != nil {
				logger.Warn("batten: the overview cannot tell whether its worktree has a dobby and draws no dobby section", "worktree", worktree, "err", err)
			} else if !hasDobby {
				logger.Debug("batten: the overview's worktree has no dobby and draws no dobby section", "worktree", worktree)
			} else if reader, err := NewDobbyViewReader(prime, worktree); err != nil {
				logger.Warn("batten: the overview cannot place its worktree's dobby and draws no dobby section", "worktree", worktree, "err", err)
			} else {
				cells := NewDobbyRunCells(prime, pauseGeom.RecordPath)
				cells.sessions = newWeaveSessions(shuttleengines.RecordReaders(fabricengine.ConfigDirs(prime)))
				held := &heldDobbyView{reader: reader}
				source.dobby = func(now time.Time) []string { return overviewDobbyLines(held, cells, now) }
			}
			pane := statuspane.Pane{
				Out:     out,
				Size:    statuspane.TerminalSize(os.Stdout),
				Resized: statuspane.NotifyResize(ctx),
			}
			pane.Run(ctx, source.frame)
			return nil
		},
	}
}
