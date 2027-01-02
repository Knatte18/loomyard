// goaldoc.go holds the package documentation's section on a project's goal:
// its approval, its checks and evaluations, and its budget.

// # Goal and budget
//
// A project's body may state a goal under `## Goal` and its checks under `## Checks`, which ParseGoal alone reads.
// The `budget` field holds the limits it is worked under: hours since the approval, runs started and evaluations.
// The `end_pull_request` field makes a beam project land only once the operator approves its pull request.
// ApproveGoal records the operator's approval as `goal_approved`, and WithdrawGoal takes it back.
// Both take only a board with no strand name, the operator's.
// The approval holds in `goal_level` the level the operator has the project worked at,
// and an approval from before that field reads as auto.
// ApproveInterviewedGoal is the one other way to an approval, open to every session.
// It writes the goal, the checks and the budget of a decision record to the project.
// It approves them at the level the record states in the same write,
// and its caller answers for the operator having approved that record.
// While `goal_approved` is set, the write critical section guards the goal, checks, the budget and `end_pull_request`:
// it refuses every other session a change to them, and the removal of a project that is not done.
// The rest of the body takes any edit.
// The operator's own change keeps the approval.
// AcceptCheck records in `goal_accepted` a should that is good enough, with its reason and the agent that agreed.
// A check the operator then changes or removes is accepted no longer.
//
// A task that carries `evaluation` tries the result against the checks.
// FileEvaluation files and releases it once Goals.RoundOf says one is due:
// no work under the project waits to be done, abandoned work aside, and something is new since the last evaluation.
// A run started since that one was filed is new, and so is a done step the goal waited for.
// So is the start of the polish round.
// A parked project is due none, and neither is one that waits for the operator.
// RecordEvaluation takes its answers into `goal_evaluations`, from that task's own run alone, one per check:
// passed, failed or not tried, with the evidence.
// Each answer keeps the check as it read then, and counts only while the goal states it so.
// StandingOf settles from the answers whether the goal is reached and whether the work has stalled.
// The write or replay that is first to meet every check since the approval starts the polish round.
// The round is kept in `goal_polish`, and it marks as needed each open bug and enhancement note that can wait.
// It leaves out a note with a `triage_skip` reason or `outsider_text`.
// It leaves out a note parked on its own or by a project under the goal's; a park higher up leaves none out.
// It also leaves out one whose `depends_on` names an open note that is neither taken nor both needed and unparked.
// Where it took a note, the goal is reached only after an evaluation of every check filed since.
// That evaluation never counts as one without progress.
// Each approval has one round, one that found no note included, so a note filed later stays one that can wait.
// A beam's goal whose checks are all met is reached only once its parent branch has been brought in.
// RecordGoalParentIn names in `goal_parent_in` the evaluation whose branch held the parent already.
// Else one merge task runs after the evaluation that met every check, and the next one tries the musts again.
// A merge counts only once its task is done, which marks its start in `goal_runs` as landed.
// A parent that moves again after that keeps no goal from being reached.
// It also marks each check that passed before and now fails, and each must that failed twice in a row.
// An evaluation after the first that moved no check from failed to passed shows no progress.
// The work has stalled once as many in a row as the budget's `evaluations_without_progress` show none, 2 when unset.
// UsedUpLimits names a stall beside the budget's limits, so it stops the work as they do.
// A new approval or a higher limit ends it.
//
// A note's `goal_need` marks it as needed for the goal, or as one that can wait.
// The write critical section refuses a task made of one that can wait until the goal is reached.
// Only the operator's session passes before then.
//
// Goals.OperatorSteps names the open operator's steps an approved goal waits for, and each holds the whole project.
// One marked as one that can wait holds nothing, and neither does one that waits on another entry itself.
// `goal_idle` holds the stretches in which nothing could work, and the budget's hours leave them out.
// RecordGoalIdle writes them, and NextGoalIdle settles them from one reading.
// The write that marks the project done opens one too, and the write that reopens it ends that one,
// so the hours of a done project stay what they were when it was done.
// A done project with no open stretch ended before the board kept such an end,
// and its hours count up to its last start or evaluation.
// The first start or reopening after that records that time as the end.
// LimitsReachedAtEnd names the limits a done project had reached, leaving out the runs started after its recorded end.
//
// Goals answers which approved goal an entry stands under:
// that of the nearest project above it that has one and is not done.
// A budget covers more: every project above a task with an approved goal, done or not, holds and counts its starts.
// ClaimRunStart adds each start to the `goal_runs` of every such project.
// The start is marked when the task carries `evaluation`, and an evaluation counts as a run too.
// It judges each of those projects under the same hold of the write lock,
// so no number of starts at once passes a limit.
// It refuses a start past a limit, or in a project that waits for the operator, with a *GoalHoldError.
// A front task is neither counted nor refused, since a running task may need it to land.
// The replay joins the `goal_runs` two machines wrote, their `goal_evaluations` and their `goal_idle`.
// The other machine, unaware that a project is done, may close its end stretch or open a later one.
// The merged project keeps the end of its hours.
// It refuses a change that would leave an approval over other facts than those it was given over:
// the goal, the budget and `end_pull_request`.
// It drops an acceptance whose check reads differently from the one it was made against.
// A write that names none of these facts leaves them as they stood, a merge included.
package boardengine
