// starts.go starts the beam's ready tasks from the board.
// It applies the start condition, the cap on runs in flight, and the hold under the cgroup task limit.
// It also posts the notice for a refused first pass and applies its backoff.

package dobbyengine

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// startBackoffCeiling is the longest wait between two attempts to start a refused task.
const startBackoffCeiling = time.Hour

// HubSlots is the hub-wide cap on runs in flight on this machine and what fills it beside one dobby's own runs.
type HubSlots struct {
	// MaxRuns is beam.hub_max_runs as the prime's config stack resolves it.
	MaxRuns int
	// OtherRuns counts the runs that the hub's other dobbies drive on this machine and that take a slot.
	OtherRuns int
}

// TaskView is what dobby reads of one board entry.
type TaskView struct {
	// Slug and Kind identify the entry; only a task starts.
	Slug string
	Kind string
	// Status is the entry's status, nil or empty when the task is released and not yet started, and draft until then.
	Status *string
	// PendingDependencies holds the task's dependencies that are not met.
	// Each is a slug of this board, or `<hub shortname>:<slug>` for another hub's entry.
	PendingDependencies []string
	// PlanAhead reports whether the task may start ahead of its PendingDependencies, which then hold no start.
	// It holds when the task's recipe waits for its dependencies to land and needs no Discussion;
	// its beam.plan_ahead must also be on, and each pending dependency must count as planned.
	// It is read for released tasks with a dependency pending.
	PlanAhead bool
	// Parent names the worktree whose dobby drives the task, the prime's name for the prime; read for released tasks.
	// It is the task's parent worktree, or the worktree that drives the parent when the parent is a root-driven beam.
	Parent string
	// BoardParent is the worktree of the entry's nearest open self-driven beam on the board; read for every entry.
	// A root-driven beam is passed for the one above it, and with no such beam it is the prime's name.
	BoardParent string
	// OwnedElsewhere reports whether another machine owns the entry.
	// It is read for released tasks and for a project whose goal stands.
	OwnedElsewhere bool
	// StartRefusal is the refusal every start of the slug gets now, such as a finished run record; empty when none.
	// Dobby spawns no pass for it and starts it on the first tick after the refusal is gone; read for released tasks.
	StartRefusal string
	// HeldBy names the machine of the adopt hold that holds the task, empty when none does; read for released tasks.
	// A hold holds every queued task but the fix task of an adopt-fix hold.
	HeldBy string
	// Parked is the operator's reason for the park the task stands under, its own or its project's;
	// empty when none holds it, and read for released tasks and for a project whose goal stands.
	Parked string
	// Front reports whether the entry is a front task, filed ahead of its worktree's other starts; read for every entry.
	Front bool
	// Review reports whether the task reviews a branch origin already holds; read for every entry.
	// Its run waits on the operator for as long as the branch stands, so it takes no slot.
	Review bool
	// Project is the slug of the beam project the entry belongs to, empty for the prime's own; read for every entry.
	Project string
	// Lane is a project entry's lane, empty for a project in no lane and for every other entry.
	Lane string
	// LaneBeam is the slug of the beam whose dobby starts a project entry's member tasks, empty for the prime;
	// read for a project entry in a lane.
	LaneBeam string
	// BudgetReached is the limits the budget of an approved goal has reached, none when nothing is held back.
	// For a released task it is a budget above the task that holds its start, and for a project its own.
	BudgetReached []boardengine.ReachedLimit
	// OperatorSteps are the operator's steps that hold the work under an approved goal, none when nothing is held back.
	// For a released task they hold its start, and for a project they are its own.
	OperatorSteps []boardengine.OperatorStep
	// GoalApproved is when a project's goal was approved, and GoalIdle the recorded stretches nothing could work since;
	// read for a project whose goal stands.
	GoalApproved time.Time
	GoalIdle     []boardengine.GoalIdle
	// GoalBeam is the slug of the beam whose dobby starts a project entry's member tasks, empty for the prime;
	// read for a project whose goal is approved.
	GoalBeam string
	// GoalStands reports whether a project entry's goal is approved and the project is not done.
	GoalStands bool
	// Round is how far the evaluations of that goal have come; read for a project whose goal stands.
	Round boardengine.GoalRound
	// Fingerprint changes whenever the entry does.
	Fingerprint string
}

// openFront returns the open front task of the worktree whose beam slug is project, empty for the prime.
// An open front task is a task entry with Front set whose status is empty or a run status.
func openFront(tasks []TaskView, project string) (TaskView, bool) {
	for _, task := range tasks {
		if task.Kind == boardengine.KindTask && task.Front && task.Project == project &&
			(boardengine.IsEmptyStatus(task.Status) || boardengine.IsRunStatus(task.Status)) {
			return task, true
		}
	}
	return TaskView{}, false
}

// released reports whether task is released to the dobby of the worktree named here.
// A released task is a task entry with an empty status whose parent is here.
func released(task TaskView, here string) bool {
	return task.Kind == boardengine.KindTask && boardengine.IsEmptyStatus(task.Status) && task.Parent == here
}

// heldByEntry reports whether a released task is held.
// A task is held while its pending dependencies hold it, another machine owns it, or a refusal awaits its slug's starts.
// A pause entry covering the hub or the slug holds it too.
// So do an adopt hold on any machine, a park, a reached budget and a goal's wait for the operator.
func heldByEntry(task TaskView, covered bool) bool {
	return dependenciesHold(task) || task.OwnedElsewhere || task.StartRefusal != "" || task.HeldBy != "" || task.Parked != "" ||
		heldByGoal(task) || covered
}

// heldByGoal reports whether an approved goal holds the entry: its budget is reached, or it waits for the operator.
func heldByGoal(entry TaskView) bool {
	return len(entry.BudgetReached) > 0 || len(entry.OperatorSteps) > 0
}

// dependenciesHold reports whether task's pending dependencies hold its start:
// one is pending, and the task may not start ahead of them.
func dependenciesHold(task TaskView) bool {
	return len(task.PendingDependencies) > 0 && !task.PlanAhead
}

// startsAhead reports whether a start of task is a plan-ahead start, one made while a dependency is pending.
func startsAhead(task TaskView) bool {
	return len(task.PendingDependencies) > 0
}

// readyToStart reports whether dobby of the worktree named here starts task.
// It is true when task is released here and nothing holds it.
func readyToStart(task TaskView, here string, covered bool) bool {
	return released(task, here) && !heldByEntry(task, covered)
}

// startReady starts each ready task of the local board while fewer than beam.max_runs runs it drives are in flight.
// It starts them in the order of the board's release queue,
// so a held task keeps its place and starts ahead of later releases once nothing holds it.
// The ready tasks of this dobby's fast-lane projects with no run going go ahead of that queue, in queue order.
// Once one of a project's tasks starts, the project's other tasks keep their places in the queue.
// Every cap and hold below applies to them alike.
// The ready review tasks go ahead of both, and runs in flight that fill beam.max_runs or beam.hub_max_runs hold none.
// A review takes no slot, so its start leaves the count as it was.
// After the starts it posts the notice of each fast-lane project that runs dry.
// There it also settles each goal project's standstill, which it does while beam.max_runs is 0 too.
// Before them it tells the orch and the operator of each reached budget, also while beam.max_runs is 0.
// It tells them of each hold for the operator there too.
// It also turns auto and away off for its own beam there once the work under the beam's goal has ended.
// There it tells the orch what each new evaluation of a goal settled, and has the board file the next one that is due.
// Starting runs the task's first pass, a full pass that claims it.
// A slug with a pass in flight is never started twice.
// The count covers the runs listed for this tick, halted and done ones included.
// It leaves out runs recorded as owned elsewhere.
// It leaves out pawl runs without their landing hold.
// It leaves out runs whose board entry is done or gone.
// It leaves out parked runs with a dependency pending, and parked runs that await their resume.
// It adds first passes that have not yet left a status file.
// A task whose backoff has not run out waits, unless its entry changed since the refusal.
// A plan-ahead start waits while the plan-ahead runs number beam.max_runs or more, and a later task may still start.
// The plan-ahead runs are the listed runs whose entry, not ended, carries a plan-ahead mark or has a dependency pending.
// A run recorded as owned elsewhere is not one of them.
// The plan-ahead first passes that left no run yet count with them.
// Each plan-ahead start counts before the next task is weighed.
// While the cgroup task limit leaves fewer than beam.task_headroom tasks free, the step starts no task.
// Nor does it while its own runs and those of the hub's other dobbies fill beam.hub_max_runs.
// An unreadable cap or count of the other dobbies' runs holds the tick's starts,
// is logged once per episode and is no error of the step.
// While an open front task of the worktree stands, the step starts no other task.
// It starts the front task itself once it is released.
// Runs in flight that fill beam.max_runs or beam.hub_max_runs do not hold that start.
// The plan-ahead bound still holds it when it is a plan-ahead start.
// Once every hold has let a task through, it starts only if an account admits and reserves its session.
// A refusal leaves the task waiting for the next tick with no backoff, and a failed account check is a refused start.
// A task that no account is asked for in a tick has its recorded account wait cleared.
// Another hold then holds it.
// While the beam is flagged ready, the step starts no task at all.
// Nor does it while the catch-up from origin is owed, which a first pass read earlier in the tick can owe.
// Nor does it while a replaced binary holds the passes, or the re-exec a panicked or given-up pass owes does;
// a task's account wait then stands for the next start step.
// Otherwise a task whose wait on another hub's entry has ended can start in the same step.
func (d *daemon) startReady(ctx context.Context, now time.Time) error {
	if d.catchUpOwed {
		return d.clearEveryAccountWait()
	}
	if d.passesHeld {
		return nil
	}
	d.foreignWaits(ctx, now)
	cfg, err := d.deps.LoadConfig()
	if err != nil {
		return fmt.Errorf("load beam.yaml: %w", err)
	}
	tasks, err := d.deps.Tasks()
	if err != nil {
		return fmt.Errorf("read the board: %w", err)
	}
	// The budget's hours leave a sleep out only once the board holds it,
	// so it is recorded before any limit is judged.
	wrote, unrecorded := d.recordGoalIdle(now, tasks)
	if wrote {
		if tasks, err = d.deps.Tasks(); err != nil {
			return fmt.Errorf("read the board: %w", err)
		}
	}
	d.settleGoalParents(tasks)
	// A limit judged without its idle time turns auto off for good, so such a tick judges none.
	if !unrecorded {
		d.settleGoalAutonomy(tasks)
		d.tellReachedBudgets(ctx, now, tasks)
	}
	d.tellEvaluations(ctx, tasks)
	d.tellOperatorHolds(ctx, now, tasks)
	if cfg.MaxRuns == 0 {
		cleared := d.clearEveryAccountWait()
		d.watchStandstills(ctx, now, tasks, func() string {
			// The hub's key binds every dobby, so it is the one named where both are 0.
			if key := d.hubKeyHoldingEveryStart(nil); key != "" {
				return key
			}
			return keyName(MaxRunsKey)
		})
		return cleared
	}
	if d.holdReadyBeam(ctx, tasks) {
		return d.clearEveryAccountWait()
	}
	d.fileEvaluations(now, tasks)
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return err
	}
	running := d.runsInFlight(current)
	aheadRuns := d.planAheadRuns(current)

	candidates, frontOpen, laneFirst := tasks, false, 0
	var reviews []TaskView
	if front, open := openFront(tasks, d.geom.Slug); open {
		candidates, frontOpen = []TaskView{front}, true
	} else {
		reviews = d.readyReviews(tasks)
		candidates, laneFirst = d.fastLaneFirst(tasks)
		candidates = append(slices.Clone(reviews), candidates...)
	}
	projectOf := memberProjects(tasks)
	var hub *HubSlots
	// A task put ahead of the queue appears twice in candidates, so one whose start was refused is not tried again.
	tried := map[string]bool{}
	asked := map[string]bool{}
	for i, task := range candidates {
		pastMaxRuns := frontOpen || task.Review
		if running >= cfg.MaxRuns && !pastMaxRuns {
			break
		}
		if _, flying := d.flights[task.Slug]; flying || tried[task.Slug] {
			continue
		}
		// A task put ahead of the queue goes only while its project has no run going,
		// so a project one of whose tasks started this tick takes no second slot ahead of the queue.
		if i >= len(reviews) && i < len(reviews)+laneFirst && d.projectRunGoing(task.Project, projectOf) {
			continue
		}
		covered, err := d.deps.PauseCovers(task.Slug)
		if err != nil {
			return fmt.Errorf("read the pause record: %w", err)
		}
		if released(task, d.geom.WorktreeName) && task.StartRefusal != "" && !task.OwnedElsewhere && !dependenciesHold(task) && !covered {
			d.heldStart(task)
			continue
		}
		if !readyToStart(task, d.geom.WorktreeName, covered) {
			continue
		}
		if startsAhead(task) && aheadRuns >= cfg.MaxRuns {
			continue
		}
		attempt := current.Starts[task.Slug]
		reset, wait := backoffWaits(attempt, task.Fingerprint, now)
		if reset {
			attempt = StartState{}
			if err := d.updateStart(task.Slug, func(s *StartState) { *s = StartState{} }); err != nil {
				return err
			}
		}
		if wait {
			continue
		}
		if d.taskLimitHolds(cfg.TaskHeadroom, now) {
			break
		}
		if !pastMaxRuns && d.deps.HubSlots != nil {
			if hub == nil {
				read, err := d.deps.HubSlots()
				if err != nil {
					d.hubRead.Fail("dobbyengine: the runs in flight across the hub are unreadable; the dobby starts no task", "worktree", d.geom.WorktreeName, "error", err)
					break
				}
				d.hubRead.Recover("dobbyengine: the runs in flight across the hub read again", "worktree", d.geom.WorktreeName)
				hub = &read
			}
			if d.hubCapHolds(*hub, running, now) {
				break
			}
		}
		asked[task.Slug] = true
		if !d.admitStart(task, attempt, now) {
			tried[task.Slug] = true
			continue
		}
		if !task.Review {
			running++
		}
		if startsAhead(task) {
			aheadRuns++
		}
		tried[task.Slug] = true
		d.startFirstPass(task, now)
	}
	d.clearStaleAccountWaits(current.Starts, asked)
	if len(d.flights) > 0 {
		d.busy = true
	}
	d.noticeDryLanes(ctx, tasks, current.DryLanes)
	d.watchStandstills(ctx, now, tasks, func() string { return d.hubKeyHoldingEveryStart(hub) })
	return nil
}

// readyReviews returns the ready review tasks of tasks, in queue order.
// A task that a pause covers is among them.
func (d *daemon) readyReviews(tasks []TaskView) []TaskView {
	var reviews []TaskView
	for _, task := range tasks {
		if task.Review && readyToStart(task, d.geom.WorktreeName, false) {
			reviews = append(reviews, task)
		}
	}
	return reviews
}

// fastLanes returns the slugs of the open fast-lane projects whose member tasks this dobby starts, in the order of tasks.
func (d *daemon) fastLanes(tasks []TaskView) []string {
	var lanes []string
	for _, task := range tasks {
		if task.Kind == boardengine.KindProject && task.Lane == boardengine.LaneFast &&
			!boardengine.IsDoneStatus(task.Status) && task.LaneBeam == d.geom.Slug {
			lanes = append(lanes, task.Slug)
		}
	}
	return lanes
}

// fastLaneFirst returns tasks with the ready tasks of this dobby's fast-lane projects put first, in queue order.
// It also returns the count put first.
// A task put first also keeps its own place further on.
// A task that a pause covers is put first too.
func (d *daemon) fastLaneFirst(tasks []TaskView) ([]TaskView, int) {
	return fastLaneOrder(tasks, d.fastLanes(tasks), d.geom.WorktreeName)
}

// memberProjects maps the slug of each entry among tasks that belongs to a project to that project's slug.
func memberProjects(tasks []TaskView) map[string]string {
	projectOf := make(map[string]string, len(tasks))
	for _, task := range tasks {
		if task.Project != "" {
			projectOf[task.Slug] = task.Project
		}
	}
	return projectOf
}

// projectRunGoing reports whether a member task of project has a run going under this dobby.
// projectOf maps an entry's slug to its project's, and project is never empty.
func (d *daemon) projectRunGoing(project string, projectOf map[string]string) bool {
	for slug, of := range projectOf {
		if of == project && d.runGoing(slug) {
			return true
		}
	}
	return false
}

// runGoing reports whether slug has a run going under this dobby:
// a listed run that is neither done nor cancelled and whose board entry has not ended, or a pass in flight.
func (d *daemon) runGoing(slug string) bool {
	if _, flying := d.flights[slug]; flying {
		return true
	}
	return slices.ContainsFunc(d.runs, func(run RunView) bool {
		return run.Slug == slug && !drivenNoFurther(run) && !run.EntryEnded
	})
}

// startableIn reports whether a member task of project released to this dobby is not held by its dependencies.
func (d *daemon) startableIn(tasks []TaskView, project string) bool {
	return slices.ContainsFunc(tasks, func(task TaskView) bool {
		return task.Project == project && released(task, d.geom.WorktreeName) && !dependenciesHold(task)
	})
}

// noticeDryLanes posts one notice for each fast-lane project of this dobby that runs dry:
// each of its released tasks waits on a dependency, or it has none, whether or not a run of it is going.
// noticed holds the recorded projects whose notice went out in their current dry episode.
// A project that is no longer dry leaves the record, so its next dry episode is noticed again.
// A failed post is retried on the next tick and logged once per episode.
func (d *daemon) noticeDryLanes(ctx context.Context, tasks []TaskView, noticed []string) {
	var dry []string
	for _, project := range d.fastLanes(tasks) {
		if !d.startableIn(tasks, project) {
			dry = append(dry, project)
		}
	}
	kept := slices.DeleteFunc(slices.Clone(noticed), func(project string) bool { return !slices.Contains(dry, project) })
	for _, project := range dry {
		if slices.Contains(kept, project) {
			continue
		}
		if err := d.deps.Notice(ctx, d.dryLaneLine(tasks, project)); err != nil {
			d.lanePost.Fail("dobbyengine: a dry fast-lane project's notice did not go out; the next tick tries again", "worktree", d.geom.WorktreeName, "project", project, "error", err)
			continue
		}
		d.lanePost.Recover("dobbyengine: the dry fast-lane projects' notices go out again", "worktree", d.geom.WorktreeName)
		kept = append(kept, project)
	}
	if slices.Equal(kept, noticed) {
		return
	}
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		s.DryLanes = kept
		return nil
	})
	if err != nil {
		logger.Warn("dobbyengine: the noticed dry fast-lane projects could not be recorded; the next tick notices them again", "worktree", d.geom.WorktreeName, "error", err)
	}
}

// dryLaneLine returns the notice of project, a fast-lane project of this dobby that runs dry.
// It names the member tasks with a run going, and each released member task with the entries it waits on,
// so the notice does not read as a lane with nothing going while one of its tasks runs.
func (d *daemon) dryLaneLine(tasks []TaskView, project string) string {
	var going, clauses []string
	for _, task := range tasks {
		if task.Kind == boardengine.KindTask && task.Project == project && d.runGoing(task.Slug) {
			going = append(going, task.Slug)
		}
	}
	switch len(going) {
	case 0:
	case 1:
		clauses = append(clauses, going[0]+" runs")
	default:
		clauses = append(clauses, strings.Join(going, ", ")+" run")
	}
	for _, task := range tasks {
		if task.Project == project && released(task, d.geom.WorktreeName) && dependenciesHold(task) {
			clauses = append(clauses, task.Slug+" waits on "+strings.Join(task.PendingDependencies, ", "))
		}
	}
	if len(clauses) == 0 {
		clauses = append(clauses, "no task of it runs or is released")
	} else {
		clauses = append(clauses, "no other released task can start")
	}
	return fmt.Sprintf("%s: %s; way forward: propose the next task to the operator", project, strings.Join(clauses, "; "))
}

// holdReadyBeam reports whether the beam of this dobby is flagged ready, so the tick starts no task under it.
// While it is, each open member of tasks gets one notice naming it and the cancel that removes it;
// a member filed after the flag blocks the landing.
// An open member is a task of this beam that is not done and has no run listed;
// drafts and tasks held by a dependency count too.
// A notice that does not go out is retried on the next tick.
// A reading that is not flagged clears the episode and holds nothing, so a later one notices again.
// A ready read that fails holds the tick's starts, is logged once per episode and changes no record.
// A nil Deps.BeamReady holds nothing.
func (d *daemon) holdReadyBeam(ctx context.Context, tasks []TaskView) bool {
	if d.deps.BeamReady == nil {
		return false
	}
	ready, err := d.deps.BeamReady()
	if err != nil {
		d.readyRead.Fail("dobbyengine: the beam's ready record is unreadable; the dobby starts no task", "worktree", d.geom.WorktreeName, "error", err)
		return true
	}
	d.readyRead.Recover("dobbyengine: the beam's ready record reads again", "worktree", d.geom.WorktreeName)

	record, _, readErr := ReadState(d.geom.StatePath)
	if readErr != nil {
		logger.Warn("dobbyengine: the state record is unreadable, so the ready hold is neither noted nor cleared", "worktree", d.geom.WorktreeName, "error", readErr)
	}
	if !ready {
		if readErr == nil && record.ReadyHold != nil {
			err := UpdateState(d.geom.StatePath, func(s *State) error {
				s.ReadyHold = nil
				return nil
			})
			if err != nil {
				logger.Warn("dobbyengine: the ready hold could not be cleared; the next tick tries again", "worktree", d.geom.WorktreeName, "error", err)
			}
		}
		return false
	}
	if readErr == nil {
		d.noticeReadyBeamMembers(ctx, tasks, record)
	}
	return true
}

// noticeReadyBeamMembers records the ready hold in the state record.
// It posts one notice for each open member of tasks that the record does not list as noticed.
func (d *daemon) noticeReadyBeamMembers(ctx context.Context, tasks []TaskView, record State) {
	hold := record.ReadyHold
	if hold == nil {
		hold = &ReadyHoldState{}
		err := UpdateState(d.geom.StatePath, func(s *State) error {
			if s.ReadyHold == nil {
				s.ReadyHold = &ReadyHoldState{}
			}
			return nil
		})
		if err != nil {
			logger.Warn("dobbyengine: the ready hold could not be recorded; the next tick tries again", "worktree", d.geom.WorktreeName, "error", err)
			return
		}
	}
	listed := make(map[string]bool, len(d.runs))
	for _, run := range d.runs {
		listed[run.Slug] = true
	}
	for _, task := range tasks {
		if !d.opensReadyBeam(task, listed) || slices.Contains(hold.Notified, task.Slug) {
			continue
		}
		line := fmt.Sprintf("%s: %s was filed after the beam was flagged ready, so it blocks the landing; run `lym batten cancel %s --remove` to end it", d.geom.Slug, task.Slug, task.Slug)
		if err := d.deps.Notice(ctx, line); err != nil {
			d.readyPost.Fail("dobbyengine: a notice of a member of the ready beam did not go out; the next tick tries again", "worktree", d.geom.WorktreeName, "slug", task.Slug, "error", err)
			continue
		}
		d.readyPost.Recover("dobbyengine: the notices of the ready beam's members go out again", "worktree", d.geom.WorktreeName)
		hold.Notified = append(hold.Notified, task.Slug)
		err := UpdateState(d.geom.StatePath, func(s *State) error {
			if s.ReadyHold == nil {
				s.ReadyHold = &ReadyHoldState{}
			}
			s.ReadyHold.Notified = append(s.ReadyHold.Notified, task.Slug)
			return nil
		})
		if err != nil {
			logger.Warn("dobbyengine: a noticed member of the ready beam could not be recorded; the next tick notices it again", "worktree", d.geom.WorktreeName, "slug", task.Slug, "error", err)
		}
	}
}

// opensReadyBeam reports whether task is an open member of this dobby's beam:
// a task of the beam that is not done and has no run among listed.
// A draft's parent is not read, so a task also belongs to the beam when its project is the beam's slug.
func (d *daemon) opensReadyBeam(task TaskView, listed map[string]bool) bool {
	if task.Kind != boardengine.KindTask || boardengine.IsDoneStatus(task.Status) || listed[task.Slug] {
		return false
	}
	return task.Parent == d.geom.WorktreeName || (d.geom.Slug != "" && task.Project == d.geom.Slug)
}

// settleFronts settles the worktree's front tasks and stops nothing on its error.
// The first error of an episode is logged and posted once to the nearest live orch;
// a tick that settles cleanly ends the episode.
func (d *daemon) settleFronts(ctx context.Context) {
	if d.deps.SettleFronts == nil {
		return
	}
	err := d.deps.SettleFronts()
	if err == nil {
		d.frontFailures.Recover("dobbyengine: the front tasks settle again", "worktree", d.geom.WorktreeName)
		d.frontNoticed = false
		return
	}
	d.frontFailures.Fail("dobbyengine: settling the front tasks failed", "worktree", d.geom.WorktreeName, "error", err)
	if !d.frontNoticed {
		d.frontNoticed = true
		d.post(ctx, runNoticePrefix+" front task: "+err.Error())
	}
}

// taskLimitHolds reports whether the cgroup task limit holds a start: fewer than headroom tasks are free under it.
// A new run under such a limit could take the host to where every fork fails.
// A headroom of 0, a missing limit reader and a limit that does not read hold nothing.
// The first held start of an episode logs the reading, and the first start let through after it logs the resume.
func (d *daemon) taskLimitHolds(headroom int, now time.Time) bool {
	var limit proc.TaskLimit
	found := false
	if headroom > 0 && d.deps.TaskLimit != nil {
		limit, found = d.deps.TaskLimit()
	}
	held := found && limit.Headroom() < headroom
	opens, ends := holdTransition(held, d.taskLimitHeld)
	switch {
	case opens:
		d.logLine(now, fmt.Sprintf(logOpenHoldStarts+"%d of %d tasks in %s, below %s %d", limit.Current, limit.Max, limit.Cgroup, keyName(taskHeadroomKey), headroom))
	case ends && found:
		d.logLine(now, fmt.Sprintf(logOpenResume+"%d of %d tasks in %s", limit.Current, limit.Max, limit.Cgroup))
	case ends:
		d.logLine(now, logOpenResume+"no task limit applies")
	}
	d.taskLimitHeld = held
	return held
}

// hubCapHolds reports whether beam.hub_max_runs holds a start or a parked run's resume:
// running, this dobby's own runs in flight, and the runs of the hub's other dobbies fill it.
// The first held start of an episode logs the count, and the first start let through after it logs the resume.
func (d *daemon) hubCapHolds(hub HubSlots, running int, now time.Time) bool {
	inFlight := hub.OtherRuns + running
	held := inFlight >= hub.MaxRuns
	opens, ends := holdTransition(held, d.hubCapHeld)
	switch {
	case opens:
		d.logLine(now, fmt.Sprintf(logOpenHoldStarts+"%d runs in flight across the hub, at %s %d", inFlight, keyName(HubMaxRunsKey), hub.MaxRuns))
	case ends:
		d.logLine(now, fmt.Sprintf(logOpenResume+"%d runs in flight across the hub, under %s %d", inFlight, keyName(HubMaxRunsKey), hub.MaxRuns))
	}
	d.hubCapHeld = held
	return held
}

// runsInFlight counts the runs this dobby drives that take a slot, including first passes that left no run yet.
func (d *daemon) runsInFlight(current State) int {
	listed := make(map[string]bool, len(d.runs))
	for _, run := range d.runs {
		listed[run.Slug] = true
	}
	count := slotsTaken(d.runs, current, func(slug string) bool {
		_, inFlight := d.flights[slug]
		return inFlight
	})
	for slug, f := range d.flights {
		if f.first && !f.review && !listed[slug] {
			count++
		}
	}
	return count
}

// slotsTaken counts the runs that take a slot under beam.max_runs.
// A run takes none when the record marks it owned elsewhere or its RunView carries NoSlot.
// Nor does one that is parked and awaits its resume, or one whose board entry is done or gone:
// it has nothing left to start, even when it stopped short of its teardown.
// inFlight reports whether a pass the dobby spawned for a slug is in flight.
func slotsTaken(runs []RunView, record State, inFlight func(slug string) bool) int {
	count := 0
	for _, run := range runs {
		if !record.Runs[run.Slug].OwnedElsewhere && !run.NoSlot && !run.EntryEnded && !awaitingResume(run, inFlight(run.Slug)) {
			count++
		}
	}
	return count
}

// planAheadRuns counts the runs that bound the plan-ahead starts under beam.max_runs,
// including the plan-ahead first passes that left no run yet.
// A run that current records as owned elsewhere is left out.
func (d *daemon) planAheadRuns(current State) int {
	listed := make(map[string]bool, len(d.runs))
	count := 0
	for _, run := range d.runs {
		listed[run.Slug] = true
		if countsAhead(run, current) {
			count++
		}
	}
	for slug, f := range d.flights {
		if f.first && f.planAhead && !listed[slug] {
			count++
		}
	}
	return count
}

// countsAhead reports whether run counts against the plan-ahead bound:
// record does not mark it owned elsewhere, it is neither done nor cancelled, its board entry has not ended,
// and it carries a plan-ahead mark or has a dependency pending.
func countsAhead(run RunView, record State) bool {
	return !record.Runs[run.Slug].OwnedElsewhere && !drivenNoFurther(run) && !run.EntryEnded && (run.AheadMarked || run.DependencyPending)
}

// StartAdmission is the answer of Deps.AdmitStart to a start.
type StartAdmission struct {
	// Admitted reports whether an account admitted the session and reserved it for the run.
	Admitted bool
	// Account is the account as views name it, such as `A [1]`.
	Account string
	// Forecast is the account's forecast, such as `5h 82%, 7d 60%`.
	Forecast string
	// Reason is why no account admits the session.
	Reason string
}

// admitStart reports whether an account admits the first pass of task.
// A nil Deps.AdmitStart admits every start.
// An error from Deps.AdmitStart is a refused start with a backoff.
// A refusal records the wait in the task's start record with no backoff and logs one line per episode,
// so the task is asked again on the next tick.
// attempt is the task's start record as the tick read it.
func (d *daemon) admitStart(task TaskView, attempt StartState, now time.Time) bool {
	if d.deps.AdmitStart == nil {
		return true
	}
	answer, err := d.deps.AdmitStart(task.Slug)
	decision := admissionOf(answer, err != nil, attempt)
	if decision.backoff {
		d.refusedStart(task.Slug, task.Fingerprint, err.Error(), now)
		return false
	}
	if decision.clearWait {
		err := d.updateStart(task.Slug, func(s *StartState) { s.AccountWait = nil })
		if err != nil {
			logger.Warn("dobbyengine: the account wait could not be cleared", "slug", task.Slug, "error", err)
		}
	}
	wait := decision.wait
	if wait == nil {
		return decision.admit
	}
	err = d.updateStart(task.Slug, func(s *StartState) {
		if s.EntryFingerprint != task.Fingerprint {
			*s = StartState{}
		}
		s.EntryFingerprint, s.AccountWait = task.Fingerprint, wait
	})
	if err != nil {
		logger.Warn("dobbyengine: the account wait could not be recorded", "slug", task.Slug, "error", err)
		return false
	}
	if decision.logWait {
		line := fmt.Sprintf(logOpenHoldStart+"%s: waiting for account room on %s", task.Slug, wait.Account)
		if wait.Forecast != "" {
			line += fmt.Sprintf(" (%s)", wait.Forecast)
		}
		d.logLine(now, line)
	}
	return false
}

// clearEveryAccountWait clears the recorded account wait of every start record, for a tick that asks no task.
func (d *daemon) clearEveryAccountWait() error {
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return err
	}
	d.clearStaleAccountWaits(current.Starts, nil)
	return nil
}

// clearStaleAccountWaits clears the account wait of each start record in starts whose task was not asked in this tick.
// Such a task is held by something else, which its record must not hide behind a wait for account room.
func (d *daemon) clearStaleAccountWaits(starts map[string]StartState, asked map[string]bool) {
	for slug, start := range starts {
		if start.AccountWait == nil || asked[slug] {
			continue
		}
		if err := d.updateStart(slug, func(s *StartState) { s.AccountWait = nil }); err != nil {
			logger.Warn("dobbyengine: the stale account wait could not be cleared", "slug", slug, "error", err)
		}
	}
}

// startFirstPass spawns the first pass of task, a full pass, and keeps it as a flight.
// A spawn that fails is a refused start with the spawn error as its text.
func (d *daemon) startFirstPass(task TaskView, now time.Time) {
	exit, err := d.deps.SpawnPass(task.Slug, false, false)
	if err != nil {
		d.refusedStart(task.Slug, task.Fingerprint, err.Error(), now)
		return
	}
	d.logLine(now, logOpenStart+task.Slug)
	d.recordEvent(hubevents.KindRunStart, task.Slug, "started the run's first pass")
	d.flights[task.Slug] = flight{exit: exit, full: true, first: true, planAhead: startsAhead(task), review: task.Review, fingerprint: task.Fingerprint}
}

// firstPassExited reads how a first pass exited.
// A pass that left a status file claimed the task: its start record is cleared, and the exit is read as any pass's.
// A covered pass is no refusal.
// A pass a live batten driver of the run refused is no refusal either, and notices nothing:
// the start backs off until that driver writes the run's status and so claims the task.
// A pass whose catch-up could not reach origin is no refusal either while the dobby's catch-up can answer it:
// it owes that catch-up, which retries on its own delay and lets the task start once it succeeds.
// Nor is a pass whose board push a held lock deferred, however often that repeats:
// the dobby syncs the board and starts the task again, on its next tick or after a short backoff.
// Nor is a pass whose task the board reads as held by a goal once it exits:
// its start record is cleared with no notice, since that hold is told on its own.
// Any other exit that left no status file is a refused start.
func (d *daemon) firstPassExited(slug string, f flight, exit PassExit, now time.Time) {
	claimed, err := d.deps.StatusExists(slug)
	if err != nil {
		logger.Warn("dobbyengine: whether the first pass left a status file is unreadable; the exit is read as a pass's", "slug", slug, "error", err)
		claimed = true
	}
	// A remembered stop speaks only of the entry's next exit, so any other exit forgets it.
	if claimed || exit.Code != PassExitOriginWait {
		delete(d.originStops, slug)
	}
	// Likewise a board sync answers only the exit that directly follows it; a claimed pass resets the whole record below.
	if !claimed && exit.Code != PassExitBoardPushDeferred {
		if err := d.updateStart(slug, func(s *StartState) { s.BoardSynced = false }); err != nil {
			logger.Warn("dobbyengine: the board sync could not be forgotten", "slug", slug, "error", err)
		}
	}
	outcome := firstPassOutcome(firstPassFacts{claimed: claimed, exitCode: exit.Code})
	switch {
	case outcome == passClaimed:
		if err := d.updateStart(slug, func(s *StartState) { *s = StartState{} }); err != nil {
			logger.Warn("dobbyengine: the start record could not be cleared", "slug", slug, "error", err)
		}
		d.passExited(slug, f.full, exit.Code, exit.Error, now)
	case outcome == passCovered:
	case outcome == passDriverLive:
		err := d.updateStart(slug, func(s *StartState) {
			if s.EntryFingerprint != f.fingerprint {
				*s = StartState{}
			}
			*s = nextStartTry(*s, now, d.probe)
			s.EntryFingerprint, s.Refusal = f.fingerprint, ""
		})
		if err != nil {
			logger.Warn("dobbyengine: the start's backoff behind a live batten driver could not be recorded", "slug", slug, "error", err)
		}
	case outcome == passOriginWait && d.oweCatchUpForStart(slug, f.fingerprint):
	case outcome == passBoardPushDeferred && d.syncBoardForStart(slug, f.fingerprint, now):
	case outcome == passSucceeded:
		if err := d.updateStart(slug, func(s *StartState) { *s = StartState{} }); err != nil {
			logger.Warn("dobbyengine: the start record could not be cleared", "slug", slug, "error", err)
		}
	case d.goalHolds(slug):
		if err := d.updateStart(slug, func(s *StartState) { *s = StartState{} }); err != nil {
			logger.Warn("dobbyengine: the start record could not be cleared", "slug", slug, "error", err)
		}
	default:
		text := exit.Error
		if text == "" {
			text = fmt.Sprintf("the pass exited %d", exit.Code)
		}
		d.refusedStart(slug, f.fingerprint, text, now)
	}
}

// goalHolds reports whether the board reads the entry slug as held by an approved goal.
// A board that does not read reports false.
func (d *daemon) goalHolds(slug string) bool {
	tasks, err := d.deps.Tasks()
	if err != nil {
		logger.Warn("dobbyengine: the board is unreadable, so the pass's exit is read as a refused start", "slug", slug, "error", err)
		return false
	}
	return slices.ContainsFunc(tasks, func(task TaskView) bool { return task.Slug == slug && heldByGoal(task) })
}

// originStop is a first pass that an unreachable origin stopped:
// the board entry it started, and the count of successful catch-ups when it exited.
type originStop struct {
	fingerprint string
	successes   int
}

// oweCatchUpForStart owes the catch-up from origin for a first pass of slug that an unreachable origin stopped.
// It reports false, owing nothing, when the catch-up cannot answer that stop:
// the dobby has none, or one succeeded since an earlier such stop of the same entry, so the failure is the start's own.
func (d *daemon) oweCatchUpForStart(slug, fingerprint string) bool {
	if stop, stopped := d.originStops[slug]; stopped && stop.fingerprint == fingerprint && d.catchUpSuccesses > stop.successes {
		return false
	}
	d.oweCatchUp()
	if !d.catchUpOwed {
		return false
	}
	if d.originStops == nil {
		d.originStops = map[string]originStop{}
	}
	d.originStops[slug] = originStop{fingerprint: fingerprint, successes: d.catchUpSuccesses}
	return true
}

// syncBoardForStart answers a first pass of slug whose board push a held board lock deferred.
// It starts the board sync and records it in the start record, and no notice goes out.
// The next tick starts the task again.
// When the entry's previous exit was another such one, the start instead backs off, by at most idleCeiling.
// It reports false when it cannot answer the exit: the dobby has no SyncBoard, or the sync did not start.
func (d *daemon) syncBoardForStart(slug, fingerprint string, now time.Time) bool {
	if d.deps.SyncBoard == nil {
		return false
	}
	if err := d.deps.SyncBoard(); err != nil {
		logger.Warn("dobbyengine: the board sync for a deferred board push did not start", "slug", slug, "error", err)
		return false
	}
	err := d.updateStart(slug, func(s *StartState) {
		if s.EntryFingerprint != fingerprint {
			*s = StartState{}
		}
		s.NextTry, s.Refusal = time.Time{}, ""
		if s.BoardSynced {
			s.Interval = min(nextStartTry(*s, now, d.probe).Interval, idleCeiling)
			s.NextTry = now.Add(s.Interval)
		}
		s.EntryFingerprint, s.BoardSynced = fingerprint, true
	})
	if err != nil {
		logger.Warn("dobbyengine: the board sync for a deferred board push could not be recorded", "slug", slug, "error", err)
		return false
	}
	d.logLine(now, "sync board for start "+slug+": a held board lock deferred its board push")
	return true
}

// refusedStart records a refused start of slug and schedules its retry backoff.
// It posts one notice per refusal text to the nearest live orch.
func (d *daemon) refusedStart(slug, fingerprint, text string, now time.Time) {
	d.recordRefusal(slug, fingerprint, text, func(s *StartState) { *s = nextStartTry(*s, now, d.probe) })
}

// heldStart records the refusal task carries as its slug's start refusal, with no backoff.
// It is called only for a task nothing else holds; the task starts on the first tick after the refusal is gone.
// It posts one notice per refusal text to the nearest live orch.
func (d *daemon) heldStart(task TaskView) {
	d.recordRefusal(task.Slug, task.Fingerprint, task.StartRefusal, func(s *StartState) { s.NextTry, s.Interval = time.Time{}, 0 })
}

// recordRefusal records text as the last refused start of slug for the entry fingerprint names.
// schedule sets the retry; the notice is posted when the start record has not noticed text yet,
// and the refusal is then logged unless it was the last one recorded.
// A start record of another fingerprint is reset first, so a changed entry is noticed afresh.
func (d *daemon) recordRefusal(slug, fingerprint, text string, schedule func(*StartState)) {
	noticeDue, logDue := false, false
	err := d.updateStart(slug, func(s *StartState) {
		if s.EntryFingerprint != fingerprint {
			*s = StartState{}
		}
		schedule(s)
		noticeDue = !slices.Contains(s.Noticed, text)
		logDue = noticeDue && s.Refusal != text
		s.EntryFingerprint, s.Refusal = fingerprint, text
	})
	if err != nil {
		logger.Warn("dobbyengine: the refused start could not be recorded", "slug", slug, "error", err)
		return
	}
	if !noticeDue {
		return
	}
	if logDue {
		d.logLine(d.deps.Now(), logOpenRefused+slug+": "+oneLine(text))
	}
	if err := d.deps.Notice(d.tickCtx, fmt.Sprintf("%s: dobby could not start the task: %s", slug, text)); err != nil {
		logger.Warn("dobbyengine: the refused-start notice did not go out", "slug", slug, "error", err)
		return
	}
	err = d.updateStart(slug, func(s *StartState) { s.Noticed = append(s.Noticed, text) })
	if err != nil {
		logger.Warn("dobbyengine: the noticed refusal text could not be recorded", "slug", slug, "error", err)
	}
}

// nextStartTry returns st with the next attempt scheduled from now:
// one probe interval after the first refusal, then doubling up to startBackoffCeiling.
func nextStartTry(st StartState, now time.Time, probe time.Duration) StartState {
	interval := probe
	if st.Interval > 0 {
		interval = min(st.Interval*2, startBackoffCeiling)
	}
	st.Interval = interval
	st.NextTry = now.Add(interval)
	return st
}

// updateStart applies mutate to slug's start record, and removes the record once it is empty.
func (d *daemon) updateStart(slug string, mutate func(*StartState)) error {
	return UpdateState(d.geom.StatePath, func(s *State) error {
		st := s.Starts[slug]
		mutate(&st)
		switch {
		case st.NextTry.IsZero() && st.Interval == 0 && len(st.Noticed) == 0 && st.Refusal == "" && st.EntryFingerprint == "" && st.AccountWait == nil && !st.BoardSynced:
			delete(s.Starts, slug)
		default:
			if s.Starts == nil {
				s.Starts = map[string]StartState{}
			}
			s.Starts[slug] = st
		}
		return nil
	})
}
