// runs.go reads the runs of one hub for the hub view: each batten run's state, row, history, recipe and beam.
// It also reads the halt, parent asks, dobby notices, pull request and asking sessions a run's inbox items show,
// and the asking sessions of the hub's prime.

package viewcli

import (
	"cmp"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubview"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// shuttleModule is the config module a task worktree's shuttle config loads under.
const shuttleModule = "shuttle"

// runsOf returns the reader of the runs of the hub whose prime is prime.
func runsOf(prime *lymcwd.Location) func() ([]hubview.HubRun, error) {
	return func() ([]hubview.HubRun, error) { return readRuns(prime, time.Now()) }
}

// readRuns reads every batten run the prime records, at now.
// A run this machine owns also carries why its state refuses a resume, a pause, a goto or a decision.
// Its recipe's rows are read where its task worktree stands here.
// A run another machine owns is read from its pushed records, with the time of their last push.
// Nothing only its task worktree or this machine's notice file holds is read for such a run.
// A run whose records do not read is left out with a warning, so one broken run hides no other.
// A part of a run that does not read, such as its parent asks, is left empty with a warning.
// The prime's own asking sessions, when it has any, follow the runs as an entry with no slug.
func readRuns(prime *lymcwd.Location, now time.Time) ([]hubview.HubRun, error) {
	tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(prime.HubPath))
	if err != nil {
		return nil, fmt.Errorf("read the board: %w", err)
	}
	entries := make(map[string]boardengine.Task, len(tasks))
	for _, task := range tasks {
		entries[task.Slug] = task
	}
	slugs, err := shedrun.List(prime)
	if err != nil {
		return nil, err
	}
	listing := pairteardown.NewRunListing(prime, func(slug string) (string, error) { return hubgeom.ParentOf(prime, slug) }, entries)
	chaseAfter := haltChaseAfter(prime)
	handles := fabricengine.NewRepoHandles()
	var runs []hubview.HubRun
	for _, slug := range slugs {
		seed, found, err := shedrun.ReadSeed(prime, slug)
		if err != nil {
			logger.Warn("view: a run's seed does not read, so the run is left out", "slug", slug, "error", err)
			continue
		}
		if !found || seed.Recipe != shedrun.RecipeBatten {
			continue
		}
		records, inputs, err := listing.Read(slug)
		if err != nil {
			logger.Warn("view: a run's records do not read, so the run is left out", "slug", slug, "error", err)
			continue
		}
		if inputs.OwnedElsewhere {
			records = pushedRecords(listing, slug, records)
		}
		reading, _ := runfsm.Judge(records, inputs, runfsm.Aside{})
		entry := entries[slug]
		run := hubview.HubRun{
			Slug: slug, Handle: entry.Handle, Title: entry.Title, State: reading.State,
			OwnedElsewhere: inputs.OwnedElsewhere, Owner: inputs.Owner, AdoptSubject: inputs.AdoptSubject,
			Beam: cmp.Or(boardengine.ParentBeam(tasks, slug), boardengine.RootSubject),
		}
		// The child's row names the run's step, and batten's only its own row, such as Run-Shed.
		status := records.Batten
		if records.ChildFound {
			status = records.Child
		}
		run.Row, run.History = status.CurrentProducer, status.History
		run.Running = status.State == shedengine.StateRunning
		if newest, found := newestEntry(status); found {
			run.RowSince = entryTime(newest)
		}
		if reading.State == runfsm.Halted {
			run.Halt = readHalt(prime, slug, records.Child, chaseAfter)
		}
		if inputs.OwnedElsewhere {
			run.PushedAt = readPushedAt(handles, prime, slug)
			runs = append(runs, run)
			continue
		}
		// A resume sets the child's shed pause aside, as the verb does.
		_, resume := runfsm.Judge(records, inputs, runfsm.Aside{ShedPause: true})
		if refusal := resume.Refusal(slug, "`lym loom resume`"); refusal != nil {
			run.ResumeRefusal = refusal.Error()
		}
		run.PauseRefusal, run.GotoRefusal, run.DecisionRefusal = verbRefusals(records.ParkedAt != "", records.ChildFound, records.Child)
		for _, notice := range dobbyengine.LiveNotices(shedrun.NoticeEpisodeFile(prime, slug), string(records.Child.State)) {
			run.Notices = append(run.Notices, hubview.Notice{Condition: notice.Condition, Since: notice.Since})
		}
		if pair := pairOf(prime, slug); pair != nil {
			run.WorktreeHere = true
			run.Recipe, run.Rows = readRecipe(pair, slug)
			run.Asks = readAsks(pair, slug)
			run.PullRequest = readPullRequest(pair, slug, status)
			run.Asking, run.LiveSession = readAsking(pair, now)
		}
		runs = append(runs, run)
	}
	if asking, _ := readAsking(prime, now); len(asking) > 0 {
		runs = append(runs, hubview.HubRun{Asking: asking})
	}
	return runs, nil
}

// verbRefusals returns why the state of a run refuses a pause, a goto and a decision, each empty for a verb that acts.
// The run holds a park mark when parked, and child is the status of its loom run, read only when childFound.
func verbRefusals(parked, childFound bool, child shedengine.Status) (pause, goTo, decision string) {
	if !childFound {
		return "the run has no loom run yet, so there is nothing to pause",
			"the run has no loom run yet, so goto has no row to move", ""
	}
	switch child.State {
	case shedengine.StateDone:
		goTo = "goto never re-opens a finished run"
	case shedengine.StateRunning:
		// A goto also moves a run parked on a pending dependency, whose status still reads running.
		if !parked {
			goTo = "goto moves only a halted run, and this run is running; pause it at a row first"
		}
		if child.CurrentProducer == loomshed.NameDiscussionWrite {
			decision = loomshed.NameDiscussionWrite + " is running and owns the decision record"
		}
	}
	return "", goTo, decision
}

// pushedRecords returns the records of slug as its owner last pushed them.
// It returns read, with a warning, when the pushed records do not read or hold no child run.
func pushedRecords(listing *pairteardown.RunListing, slug string, read runfsm.Records) runfsm.Records {
	pushed, _, err := listing.ReadPushed(slug)
	if err != nil {
		logger.Warn("view: a run's pushed records do not read, so this machine's copy shows", "slug", slug, "error", err)
		return read
	}
	if !pushed.ChildFound {
		logger.Warn("view: a run's pushed records hold no child run, so this machine's copy shows", "slug", slug)
		return read
	}
	return pushed
}

// readPushedAt returns when the records of slug were last pushed, zero when unknown.
func readPushedAt(handles *fabricengine.RepoHandles, prime *lymcwd.Location, slug string) time.Time {
	pushedAt, _, err := fabricengine.OriginRecordsPushedAt(handles, prime, slug)
	if err != nil {
		logger.Warn("view: the time of a run's last push does not read", "slug", slug, "error", err)
		return time.Time{}
	}
	return pushedAt
}

// haltChaseAfter returns how long a halt another settler holds stands before it is chased.
// It is 0 when the config does not read.
func haltChaseAfter(prime *lymcwd.Location) time.Duration {
	cfg, err := dobbyengine.LoadConfig(fabricengine.ConfigDirs(prime))
	if err != nil {
		logger.Warn("view: the beam config does not read, so no halt shows when it is chased", "error", err)
		return 0
	}
	return time.Duration(cfg.HaltChaseMin) * time.Minute
}

// readHalt returns the halt of a halted run's child, read at the autonomy level of the run's own beam.
// A halt with no facts recorded on an entry of its own, such as a wait by design, has an empty class.
func readHalt(prime *lymcwd.Location, slug string, child shedengine.Status, chaseAfter time.Duration) *hubview.Halt {
	level, _ := hubgeom.AutonomyQuietly(prime, slug)
	halt := &hubview.Halt{Level: level, ChaseAfter: chaseAfter, Awaiting: child.State == shedengine.StateAwaiting}
	if entry, found := haltEntry(child); found {
		halt.Since = entryTime(entry)
		if entry.Halt != "" {
			halt.Class = stopclass.Class(entry.Class)
			halt.HaltsAtRow = entry.HaltsAtRow
			halt.StuckCause = string(entry.StuckCause)
		}
	}
	halt.Circling = circlingActions(halt.Class, child)
	return halt
}

// circlingActions returns the names of the circling actions open for a halt of class that left child as it stands.
// A review escalation, the one that awaits the operator alone included, takes both.
// A run blocked at Finalize has fix reviews that ran out of rounds, which only accept settles.
func circlingActions(class stopclass.Class, child shedengine.Status) []string {
	both := []string{hubview.ActionCirclingContinue, hubview.ActionCirclingAccept}
	switch {
	case class == stopclass.ClassReviewEscalation || class == stopclass.ClassBudgetEscalation:
		return both
	case class == stopclass.ClassOperatorStep && child.State == shedengine.StateAwaiting:
		_, bouncer, err := loomrecipe.BouncerRunSubdir(child.CurrentProducer)
		if err != nil {
			logger.Warn("view: the recipes do not read, so no circling action shows", "row", child.CurrentProducer, "error", err)
		}
		if bouncer {
			return both
		}
	case child.State == shedengine.StateBlocked && child.CurrentProducer == loomshed.NameFinalize:
		return []string{hubview.ActionCirclingAccept}
	}
	return nil
}

// readRecipe returns the recipe of the run in pair and its rows in recipe order.
// It returns no rows when they do not read, and no recipe either when the run's seed does not read.
func readRecipe(pair *lymcwd.Location, slug string) (string, []string) {
	seed, found, err := shedrun.ReadSeed(pair, shedrun.SelfRunID)
	if err != nil {
		logger.Warn("view: a run's recipe does not read, so no row is offered", "slug", slug, "error", err)
		return "", nil
	}
	recipe := shedrun.RecipeTapestry
	if found && seed.Recipe != "" {
		recipe = seed.Recipe
	}
	rows, err := loomrecipe.RowNames(recipe)
	if err != nil {
		logger.Warn("view: a run's recipe does not read, so no row is offered", "slug", slug, "recipe", recipe, "error", err)
		return recipe, nil
	}
	return recipe, rows
}

// haltEntry returns the history entry the current halt of a run's child left, and whether it left one.
// Only a blocked or awaiting halt leaves one, at the current row, and an unmet precondition leaves none:
// the newest entry of any other stop belongs to an earlier verdict.
func haltEntry(child shedengine.Status) (shedengine.HistoryEntry, bool) {
	stopped := child.State == shedengine.StateBlocked || child.State == shedengine.StateAwaiting
	if !stopped || strings.HasPrefix(child.Error, shedengine.ReasonPreconditionUnmet) {
		return shedengine.HistoryEntry{}, false
	}
	newest, found := newestEntry(child)
	return newest, found && newest.Producer == child.CurrentProducer
}

// newestEntry returns the newest history entry of status, and whether it has one.
func newestEntry(status shedengine.Status) (shedengine.HistoryEntry, bool) {
	if len(status.History) == 0 {
		return shedengine.HistoryEntry{}, false
	}
	return status.History[len(status.History)-1], true
}

// entryTime returns when entry's call ended, zero when its time does not parse.
func entryTime(entry shedengine.HistoryEntry) time.Time {
	at, err := time.Parse(time.RFC3339, entry.At)
	if err != nil {
		return time.Time{}
	}
	return at
}

// pairOf returns the task worktree of slug when it stands on this machine, and nil otherwise.
func pairOf(prime *lymcwd.Location, slug string) *lymcwd.Location {
	if _, err := os.Stat(fabricengine.WorktreePath(prime, slug)); err != nil {
		return nil
	}
	pair, err := lymcwd.NamedWorktree(prime.HubPath, slug)
	if err != nil {
		logger.Warn("view: a run's task worktree does not resolve, so its asks, pull request and sessions are not read",
			"slug", slug, "error", err)
		return nil
	}
	return pair
}

// readAsks returns the parent asks of the run in pair that wait for an answer.
func readAsks(pair *lymcwd.Location, slug string) []hubview.ParentAsk {
	record, _, err := burlerengine.ReadParentAsks(burlerengine.ParentReviewFilesOf(pair.AnchorPath()))
	if err != nil {
		logger.Warn("view: a run's parent asks do not read", "slug", slug, "error", err)
		return nil
	}
	var asks []hubview.ParentAsk
	latest, _ := record.Latest()
	for _, ask := range record.Asks {
		if !ask.State.Ended() {
			asks = append(asks, hubview.ParentAsk{
				Number: ask.Number, Round: ask.Round, AskedAt: ask.AskedAt, Deadline: ask.Deadline, Latest: ask.Number == latest.Number,
			})
		}
	}
	return asks
}

// readPullRequest returns the pull request of the run in pair while the run waits at PR-Review for the operator's word.
// It reads the run's record alone and makes no GitHub call.
func readPullRequest(pair *lymcwd.Location, slug string, child shedengine.Status) *hubview.PullRequest {
	if child.CurrentProducer != loomshed.NamePRReview {
		return nil
	}
	facts, found, err := landingshed.ReadPullRequestFacts(
		shedrun.PullRequestRecord(pair, shedrun.SelfRunID), shedrun.PullRequestRecordLock(pair, shedrun.SelfRunID))
	if err != nil {
		logger.Warn("view: a run's pull-request record does not read", "slug", slug, "error", err)
		return nil
	}
	if !found || !facts.AwaitsWord {
		return nil
	}
	return &hubview.PullRequest{Number: facts.Number, URL: facts.URL}
}

// readAsking returns the sessions of worktree that ask a question, read at now.
// It also reports whether any session's state is neither dead nor unknown, which is a session that still lives.
func readAsking(worktree *lymcwd.Location, now time.Time) (asking []hubview.AskingSession, live bool) {
	path := worktree.AnchorPath()
	dirs := fabricengine.ConfigDirs(worktree)
	cfg, err := shuttleengine.LoadConfig(dirs, shuttleModule)
	if err != nil {
		logger.Warn("view: a worktree's shuttle config does not read, so its sessions are not read", "worktree", path, "error", err)
		return nil, false
	}
	engines, err := shuttleengines.New(cfg, dirs)
	if err != nil {
		logger.Warn("view: a worktree's session engines do not build, so its sessions are not read", "worktree", path, "error", err)
		return nil, false
	}
	states, err := shuttleengine.ReadSessionStates(cfg, path, engines, now)
	if err != nil {
		logger.Warn("view: a worktree's sessions do not read", "worktree", path, "error", err)
		return nil, false
	}
	return askingSessions(states)
}

// askingSessions returns the sessions of states that ask a question.
// It also reports whether any session's state is neither dead nor unknown.
// A session idle at its prompt after a turn that wrote no output asks nothing, so it is left out.
func askingSessions(states []shuttleengine.RunSessionState) (asking []hubview.AskingSession, live bool) {
	for _, session := range states {
		if session.State.Name == shuttleengine.SessionAsking && session.State.Cause == shuttleengine.SessionCauseAsk {
			asking = append(asking, hubview.AskingSession{Strand: session.StrandName, Since: session.State.Since})
		}
		if session.State.Name != shuttleengine.SessionDead && session.State.Name != shuttleengine.SessionUnknown {
			live = true
		}
	}
	return asking, live
}
