// state.go declares dobby's tolerant JSON state record and its locked read and read-modify-write.

package dobbyengine

import (
	"errors"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// State is dobby's record of one beam worktree.
// It is written only through UpdateState, which keeps the keys a newer binary wrote that this type does not declare.
type State struct {
	// PID and StartTime identify the dobby process that last recorded itself.
	PID       int    `json:"pid"`
	StartTime string `json:"start_time"`
	// StartTicks is the process start time that `proc.StartTime` reads for PID.
	// An exec keeps it; a fresh process with a reused pid does not.
	// A record without the key decodes as empty.
	StartTicks string `json:"start_ticks,omitempty"`
	// Cgroup is the cgroup the dobby that last recorded itself runs in, below the cgroup v2 mount.
	// The kernel journal of that cgroup tells whether the OOM killer ended that dobby.
	// It is empty when that dobby moved into no scope of its own and read none.
	Cgroup string `json:"cgroup,omitempty"`
	// Sleeps are the sleep intervals dobby saw, those that ended within the retention.
	Sleeps []pauserecord.Interval `json:"sleeps,omitempty"`
	// Runs is the per-run record, keyed by slug.
	Runs map[string]RunState `json:"runs,omitempty"`
	// RowNotes is the user note of each run whose child waits at a row for a step at the machine, keyed by slug.
	// A run keeps its entry after it leaves Runs, until its note is closed.
	RowNotes map[string]RowNoteState `json:"row_notes,omitempty"`
	// RelayScanAt is the time from which the next scan of creel's log reads the posts to the hub's Slack program.
	// It is zero before the first scan.
	RelayScanAt time.Time `json:"relay_scan_at,omitzero"`
	// Starts is the per-task start record, keyed by slug.
	Starts map[string]StartState `json:"starts,omitempty"`
	// CountedLandings holds the slugs of the runs whose landing the tidy count has seen.
	CountedLandings map[string]bool `json:"counted_landings,omitempty"`
	// LandingsBaselined reports whether the landings already in the run records when the record was created were marked seen.
	LandingsBaselined bool `json:"landings_baselined,omitempty"`
	// LandedSinceTidy holds the slugs landed since the last board tidy.
	LandedSinceTidy []string `json:"landed_since_tidy,omitempty"`
	// Tidy is the board-tidy agent in flight, nil when none is.
	Tidy *TidyState `json:"tidy,omitempty"`
	// TidyWaits is the waits between tasks the last board tidy was given and those judged before that still stand.
	// It is keyed by the two slugs, `<task> on <dependency>`.
	TidyWaits map[string]TidyWaitState `json:"tidy_waits,omitempty"`
	// LandedSinceDescribe holds the slugs of the member landings the beam's description is not yet rewritten after.
	LandedSinceDescribe []string `json:"landed_since_describe,omitempty"`
	// Describe is the describer agent in flight, nil when none is.
	Describe *DescribeState `json:"describe,omitempty"`
	// DrivenDescribes is the description rewrite of each root-driven beam this dobby drives, keyed by slug.
	// An entry stands while it holds a landing to describe or an agent in flight.
	DrivenDescribes map[string]DrivenDescribeState `json:"driven_describes,omitempty"`
	// Piecers are the piecers in flight, and those whose stop still owes the orch its line.
	Piecers []PiecerState `json:"piecers,omitempty"`
	// LandNotices is the memory of the landing notices of the runs seen ahead of their Land row, keyed by slug.
	LandNotices map[string]LandNoticeState `json:"land_notices,omitempty"`
	// Watches is the run watch's memory, keyed by slug.
	// A run keeps its entry after it leaves Runs.
	Watches map[string]RunWatchState `json:"watches,omitempty"`
	// Land is the landing step taken in the current episode: a land request asked for or a notice posted.
	// It is nil when none was taken or the beam can no longer land.
	// It stays open to a retry when it holds only a posted refusal of Land.
	Land *LandState `json:"land,omitempty"`
	// DrivenLands is the landing step taken in the current episode of each root-driven beam this dobby lands, keyed by slug.
	// Each entry is kept and cleared as Land is for the dobby's own beam.
	DrivenLands map[string]LandState `json:"driven_lands,omitempty"`
	// ReadyHold is the episode in which the beam is flagged ready and the dobby starts no task, nil when the beam is not flagged ready.
	ReadyHold *ReadyHoldState `json:"ready_hold,omitempty"`
	// CatchUp is the catch-up from origin the dobby waits on, nil while none is owed or the last one succeeded.
	CatchUp *CatchUpWait `json:"catch_up,omitempty"`
	// FrontFault is the failure of the front settle step the dobby retries by itself, nil while there is none.
	FrontFault *FrontFaultState `json:"front_fault,omitempty"`
	// PushPeriod is the owed period of the push summary, nil outside one.
	// It lasts while anything is owed, and once a notice went out only while something is owed past the threshold.
	PushPeriod *PushPeriod `json:"push_period,omitempty"`
	// SlackReachWarned reports whether the current episode's warning that lym's Slack posts reach no operator went out.
	SlackReachWarned bool `json:"slack_reach_warned,omitempty"`
	// OrchSilence is the memory of the orch's current silence, zero while the orch answers.
	OrchSilence OrchSilenceState `json:"orch_silence,omitzero"`
	// TimingMedians are the phase medians the row-overrun bound was last computed from, nil before the first computation.
	TimingMedians *TimingMediansState `json:"timing_medians,omitempty"`
	// DryLanes holds the fast-lane projects whose dry notice went out in their current dry episode.
	DryLanes []string `json:"dry_lanes,omitempty"`
	// BudgetTold is who was told of each project whose budget has reached a limit, keyed by the project's slug.
	BudgetTold map[string]BudgetTold `json:"budget_told,omitempty"`
	// EvaluationsTold is the answers the orch was last told of for each project's goal, keyed by the project's slug.
	// A value is the evaluation's slug and the time it gave the answers.
	EvaluationsTold map[string]string `json:"evaluations_told,omitempty"`
	// OperatorHolds is who was told of each operator's step a goal project waits for.
	// It is keyed by the project's slug, then by that of the step's user note.
	OperatorHolds map[string]map[string]StepTold `json:"operator_holds,omitempty"`
	// Standstills is the current standstill of each goal project that has one, keyed by the project's slug.
	Standstills map[string]StandstillState `json:"standstills,omitempty"`
	// ParentsMoved maps the slug of each project whose checks are met to the evaluation after which its parent had moved.
	ParentsMoved map[string]string `json:"parents_moved,omitempty"`
	// SetupStepsTold holds the open setup steps the orch was told of.
	SetupStepsTold []string `json:"setup_steps_told,omitempty"`
	// GoalWork is where the work under the goal of the dobby's own beam stood, so auto and away go off once per end.
	GoalWork GoalWork `json:"goal_work,omitempty"`
	// GoalOnlyRead reports that the dobby recorded the work as going by reading the goal, with no level given to its beam.
	// A record without the key decodes as false, so its beam counts as given its level.
	GoalOnlyRead bool `json:"goal_only_read,omitempty"`
	// Triage is the prime's dobby's memory of the bug notes it listed for triage and of the ticks that read them.
	Triage TriageState `json:"triage,omitzero"`
	// CacheTrim is the prime's dobby's memory of its build cache trims.
	CacheTrim CacheTrimState `json:"cache_trim,omitzero"`
	// BoltSquash is the prime's dobby's memory of its daily squash attempts of the board branch.
	BoltSquash DailyJobState `json:"bolt_squash,omitzero"`
	// ArchiveTagExpiry is the prime's dobby's memory of its daily expiry attempts of the records store's archive tags.
	ArchiveTagExpiry DailyJobState `json:"archive_tag_expiry,omitzero"`
	// Logins is the prime's dobby's memory of the login notices it posted.
	Logins LoginsState `json:"logins,omitzero"`
	// EngineVersions is the version of each engine's program the prime's dobby last saw or told the orch of.
	EngineVersions map[string]string `json:"engine_versions,omitempty"`
	// FarmThreads is the prime's dobby's memory of the thread count of each farm.
	FarmThreads FarmThreadsState `json:"farm_threads,omitzero"`
	// LocksTold holds the long holds of a lock that the prime's dobby told the orch of and whose process still holds it.
	LocksTold []ToldLock `json:"locks_told,omitempty"`
	// ForeignWaits is the state, done or gone, each wait on another hub's entry last told the orch of.
	// It is keyed by the wait's depends_on value.
	ForeignWaits map[string]string `json:"foreign_waits,omitempty"`
	// ActionsTold is the prime's dobby's memory of what it told about each action that someone must hear of.
	// It is keyed by the action's slug.
	ActionsTold map[string]ActionTold `json:"actions_told,omitempty"`
	// ChoresTold maps each chore that is due and cannot act to the reason the orch was told.
	// A chore leaves it once nothing stops it.
	// A reason reads the same at every check while its cause stands.
	ChoresTold map[string]string `json:"chores_told,omitempty"`
	// RemindersSent holds the last reminder of each chore that sends mail, keyed by the chore's slug.
	RemindersSent map[string]SentReminder `json:"reminders_sent,omitempty"`
}

// ToldLock names one hold of a lock by its lock file, its holder's pid and the time the holder took it.
type ToldLock struct {
	Path  string    `json:"path"`
	PID   int       `json:"pid"`
	Since time.Time `json:"since"`
}

// PushPeriod is one stretch of time in which a push or a network wait stood owed.
// It lasts while anything is owed, and once a notice went out only while something is owed past the threshold.
// It outlasts a restart of dobby, so each thing owed is listed once while it stays owed.
type PushPeriod struct {
	// Since is when the earliest thing owed in the period became owed.
	Since time.Time `json:"since"`
	// Posted reports whether a notice of the period was posted, which owes an all-clear.
	Posted bool `json:"posted,omitempty"`
	// Listed holds the keys of the things still owed past the threshold that the period's notices named.
	Listed []string `json:"listed,omitempty"`
}

// ReadyHoldState is the memory of one episode of a beam flagged ready.
// Notified lists the members already named in a notice this episode, so a restarted dobby posts none twice.
type ReadyHoldState struct {
	Notified []string `json:"notified,omitempty"`
}

// LandState is the landing step a beam's dobby took, kept so a restarted dobby takes no second one.
// Refused reports that the landing was refused and the refusal was posted.
// The step stays open: the next tick asks again, as a refusal may only wait on the run, and posts nothing more.
// ReviewWait reports that the notice of a landing waiting for the operator's review was posted.
// The step stays open too: the landing is asked once a reading passes, and the wait's notice is not posted again.
// ParentElsewhere reports that the notice of a parent another machine owns was posted.
// The step stays open as well: the landing is asked once a reading passes with no owner,
// and the notice is not posted again.
type LandState struct {
	At              time.Time `json:"at"`
	Refused         bool      `json:"refused,omitempty"`
	ReviewWait      bool      `json:"review_wait,omitempty"`
	ParentElsewhere bool      `json:"parent_elsewhere,omitempty"`
}

// RunState is dobby's record of one run it drives.
type RunState struct {
	// FullPassOwed reports whether the next pass of the run must be a full pass.
	FullPassOwed bool `json:"full_pass_owed,omitempty"`
	// OwnedElsewhere reports whether the run reads as owned by another machine.
	OwnedElsewhere bool `json:"owned_elsewhere,omitempty"`
	// OwnerNoticeSent reports whether the owned-elsewhere notice went out.
	OwnerNoticeSent bool `json:"owner_notice_sent,omitempty"`
	// LastPassExit is when the last pass of the run exited.
	LastPassExit time.Time `json:"last_pass_exit,omitzero"`
	// FailingPassError is the error text of the failing pass and FailingPassCount the passes that failed in a row with it.
	FailingPassError string `json:"failing_pass_error,omitempty"`
	FailingPassCount int    `json:"failing_pass_count,omitempty"`
	// Noticed holds the failing-pass texts already noticed.
	Noticed []string `json:"noticed,omitempty"`
	// UnreadNoticed reports whether the notice that the run does not read went out in the current episode.
	UnreadNoticed bool `json:"unread_noticed,omitempty"`
	// PassPanic is the mark of a pass of the run that panicked or was given up, nil while no such pass halts the run.
	PassPanic *PassPanic `json:"pass_panic,omitempty"`
	// Notice is the memory of the run notices of the run's child.
	Notice RunNoticeState `json:"notice,omitzero"`
	// OperatorWait is the wait of the run's child on the operator, zero while it is in none.
	OperatorWait OperatorWaitState `json:"operator_wait,omitzero"`
	// HoldReminder is the memory of the hold over the run, or of the stop it stands at, that the orch is reminded of.
	HoldReminder HoldReminderState `json:"hold_reminder,omitzero"`
	// HaltEvent is the key of the halt whose event was recorded last, so a halt is recorded once.
	HaltEvent string `json:"halt_event,omitempty"`
	// Pause is the run's pause episode, nil while no pause covers the run and its lift owes no resume.
	Pause *PauseEpisode `json:"pause,omitempty"`
	// KnockOff is what the dobby posted to Slack of the run's halts and chased about the run.
	// It also records when a pause last covered and left the run.
	KnockOff KnockOffState `json:"knock_off,omitzero"`
	// Park is the memory of the run's park: its close and its resumes, zero while the run is not parked.
	Park ParkState `json:"park,omitzero"`
	// OperatorPosts are the knock-offs about the run that other senders posted to the hub's Slack program.
	// A held line is one, and each stands until its end event comes.
	OperatorPosts []OperatorPost `json:"operator_posts,omitempty"`
	// ChaseWaits are the waits the orch set on chases of the run's stalls, each keeping its stall quiet until its time.
	// Only RecordChaseWait writes them.
	ChaseWaits []ChaseWait `json:"chase_waits,omitempty"`
}

// StartState is dobby's record of one task it tries to start.
type StartState struct {
	// NextTry is the earliest time of the next start attempt.
	NextTry time.Time `json:"next_try,omitzero"`
	// Interval is the backoff between attempts.
	Interval time.Duration `json:"interval,omitempty"`
	// Noticed holds the refusal texts already noticed.
	Noticed []string `json:"noticed,omitempty"`
	// Refusal is the text of the last refused start.
	Refusal string `json:"refusal,omitempty"`
	// EntryFingerprint is the fingerprint of the board entry the last attempt read.
	EntryFingerprint string `json:"entry_fingerprint,omitempty"`
	// AccountWait is the wait for account room that holds the task's start, nil while no account refuses it.
	AccountWait *AccountWait `json:"account_wait,omitempty"`
	// BoardSynced reports whether the dobby synced the board for a start of the entry whose board push a held lock deferred.
	// It holds until a first pass of the entry exits any other way, and another such exit while it holds backs the start off.
	BoardSynced bool `json:"board_synced,omitempty"`
	// Starting reports whether the first pass of the task is in flight in the process that last recorded itself.
	Starting bool `json:"starting,omitempty"`
}

// AccountWait is a start held because no Claude account admits the task's session.
// It carries no backoff: the start is tried again on every tick.
type AccountWait struct {
	// Account is the account as views name it, such as `A [1]`.
	Account string `json:"account"`
	// Forecast is the account's forecast, such as `5h 82%, 7d 60%`.
	Forecast string `json:"forecast,omitempty"`
	// Reason is why no account admits the session.
	Reason string `json:"reason,omitempty"`
}

// TidyState is the board-tidy agent in flight.
type TidyState struct {
	StrandGUID string    `json:"strand_guid"`
	ReportPath string    `json:"report_path"`
	Deadline   time.Time `json:"deadline"`
	// Waits counts the waits between tasks the agent was given to judge.
	Waits int `json:"waits,omitempty"`
}

// DescribeState is the describer agent in flight.
// Landings are the member landings its draft covers, which leave the landings to describe once the agent settles.
// OwedLine is the line for the nearest live orch that the settled agent still owes, empty when none is owed.
// It is set once the draft is recorded or the deadline has passed.
// A post that fails is then retried without recording again.
type DescribeState struct {
	StrandGUID string    `json:"strand_guid"`
	DraftPath  string    `json:"draft_path"`
	Deadline   time.Time `json:"deadline"`
	Landings   []string  `json:"landings,omitempty"`
	OwedLine   string    `json:"owed_line,omitempty"`
}

// DrivenDescribeState is the description rewrite of one root-driven beam, kept as a beam's dobby keeps its own.
// Landed holds the member landings its description is not yet rewritten after, and Describe its agent in flight.
type DrivenDescribeState struct {
	Landed   []string       `json:"landed,omitempty"`
	Describe *DescribeState `json:"describe,omitempty"`
}

// ReadState reads the record at path under its lock and reports whether it was found.
// An absent file and a file that does not decode both read as not found; the latter logs one Warn.
// The autonomy level of the last recorded triage tick reads as the level its stamp names, and an unknown stamp stays.
func ReadState(path string) (State, bool, error) {
	current, found, err := state.ReadJSON[State](path, lockPath(path))
	if errors.Is(err, state.ErrDecode) {
		logger.Warn("dobbyengine: the state record does not decode and reads as absent", "path", path, "error", err)
		return State{}, false, nil
	}
	if tick := current.Triage.LastTick; tick != nil {
		if level, named := stopclass.ReadStampedLevel(string(tick.Level)); named {
			tick.Level = level
		}
	}
	return current, found, err
}

// UpdateState applies mutate to the record at path under the record's lock and writes the result.
// It keeps the keys the State type does not declare.
// A record that does not decode logs one Warn and is replaced by mutate's result over a fresh State.
func UpdateState(path string, mutate func(*State) error) error {
	err := state.UpdateJSON(path, lockPath(path), func(current State, _ bool) (State, error) {
		if err := mutate(&current); err != nil {
			return State{}, err
		}
		return current, nil
	})
	if !errors.Is(err, state.ErrDecode) {
		return err
	}
	logger.Warn("dobbyengine: the state record does not decode and is rewritten fresh", "path", path, "error", err)
	var fresh State
	if err := mutate(&fresh); err != nil {
		return err
	}
	return state.WriteJSON(path, lockPath(path), fresh)
}

// lockPath returns the path of the lock file that guards the record at path.
func lockPath(path string) string { return path + ".lock" }

// ownStartTicks returns this process's start ticks, taken from StartTicks when it is set.
func (deps Deps) ownStartTicks() string {
	if deps.StartTicks != nil {
		return deps.StartTicks()
	}
	ticks, _ := proc.StartTime(os.Getpid())
	return ticks
}
