// deps.go declares this package's told-value surface: Deps, whose every field is told by the caller.
// It also declares the one-method resolver seam.

package landingshed

import (
	"context"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/mergeresolve"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// resolver is the one-method seam that merges and resolves conflicts.
// It is unexported so that the package's constructors stay the only way to obtain a resolver.
type resolver interface {
	// Resolve merges source into the current pair.
	// If the merge produces conflicts, a conflict-resolution session resolves them or hands them back.
	// A non-empty tip is the commit merged in place of source's own tip.
	Resolve(ctx context.Context, source, tip string) (mergeresolve.Result, error)
}

var _ resolver = (*mergeresolve.Resolver)(nil)

// newResolver builds the resolver over the task pair deps opens; its errors open with the constructor named caller.
// The conflict session it spawns is recorded under rowName, the recipe row the resolver serves.
func newResolver(deps Deps, caller, rowName string, refuseConflicts bool) (resolver, error) {
	fabricHandle, err := deps.OpenFabric()
	if err != nil {
		return nil, fmt.Errorf("landingshed: %s: open pair: %w", caller, err)
	}
	res, err := mergeresolve.New(mergeresolve.Deps{
		RefuseConflicts:    refuseConflicts,
		Fabric:             fabricHandle,
		Shuttle:            deps.Shuttle,
		WorktreeRoot:       deps.WorktreeRoot,
		ScratchDir:         deps.ScratchDir,
		StencilsDir:        deps.StencilsDir,
		DecisionRecordPath: deps.DecisionRecordPath,
		ParentName:         deps.ParentName,
		LanguageSkills:     deps.LanguageSkills,
		RowName:            rowName,
		ConflictSpec:       deps.Config.Conflict,
		Registry:           deps.Registry,
		Timeout:            time.Duration(deps.Config.ConflictTimeoutMin) * time.Minute,
	})
	if err != nil {
		return nil, fmt.Errorf("landingshed: %s: build resolver: %w", caller, err)
	}
	return res, nil
}

// Deps carries every told value the producers in this package need to construct and run.
// It derives nothing.
type Deps struct {
	// WorktreeRoot is the absolute root of the task worktree the producers run from.
	WorktreeRoot string
	// AnchorPath is the absolute anchor of the task worktree, where PATTERN.md lies before the worktree root.
	AnchorPath string
	// TaskBranch is the name of the task's own branch.
	// It is the pull request's head branch, and the branch merged into the parent pair.
	TaskBranch string
	// ParentBranch is the name of the branch this task's work merges toward.
	// It is the pull request's base branch, and the branch that both the merge-in and the parent-side merge target.
	ParentBranch string
	// DescriptionPath is the absolute path to the change description file itself, not a directory.
	// The caller resolves it, so this package does not need to know which producer wrote the file.
	DescriptionPath string
	// StencilsDir is the absolute directory the conflict-resolution stencil is read from.
	StencilsDir string
	// ParentName is the name of the session the conflict session escalates to.
	// Empty renders the no-parent variant.
	ParentName string
	// LanguageSkills are the hub's language skills the conflict session loads after its own.
	// Empty means none.
	LanguageSkills []string

	// ScratchDir is the told absolute scratch directory.
	// It is used only as the directory of the conflict-resolution and fixer reports.
	ScratchDir string
	// RecordsDir is the told absolute tracked directory that holds the fixer attempt records and the landing wait record.
	// The run's transition commit stages it, so a spent count and a landing wait reach the pair's records.
	RecordsDir string
	// KeptDir is the told absolute kept directory, which the run's status commit stages.
	// The landing fixer's and the fix review's reports are copied into it.
	//
	// Empty means no copy is kept.
	KeptDir string

	// PushSkipped is the told decision to push nothing, so a landing records no pending push.
	PushSkipped bool

	// EscalateJudgedFirst is the told decision whether a merge fixer's escalate halts with `EscalateStopPrefix`,
	// so the arbiter judges it before the orch, or with `LandingStopPrefix` as a hand-back.
	// It is true where the arbiter has a decision verb to settle the escalation.
	// It also decides an open conflict's way forward.
	// When set it is a recorded decision, or an edit of the task branch for content the task lacks; else it is the edit.
	EscalateJudgedFirst bool

	// OpenFabric opens the fabric over the task worktree's own pair.
	// OpenParentFabric opens the fabric over the parent branch's pair.
	// Opening lazily is required, since the constructor each one wraps stat-checks the paired layout.
	// Opening eagerly would fail before the run's own preflight has confirmed anything is wired.
	OpenFabric       func() (*fabricengine.Fabric, error)
	OpenParentFabric func() (*fabricengine.Fabric, error)

	// CommitStatus is the injected loop-owner closure that commits the product's own orchestration status file.
	// It runs immediately before the producers merge.
	// That file is rewritten on every producer transition but committed only once, at bootstrap,
	// so by the time the merge runs, it is a tracked, uncommitted modification.
	// The merge guard refuses any tracked modification on either side of the pair:
	// without this closure, the merge refuses on the run's own bookkeeping every time, and only a human can recover.
	// The pathspec and the commit message belong to the product whose status file it is.
	// Never name the status file in this package, which may not declare that location.
	//
	// Nil means no status file to commit.
	CommitStatus func() error
	// Reap ends the processes and removes the files a hardener campaign's sandbox hubs left in the task worktree.
	// It runs once, after the change description parses and before the parent lock is taken,
	// so the worktree's teardown meets no sandbox hub.
	// A returned error halts Finalize Stuck, naming the verb that clears the sandbox.
	//
	// Nil means the run leaves no sandbox.
	Reap func() error

	// Reconcile runs the origin reconcile over the run's own scope and returns its report.
	// The report is read before any action on the parent.
	// It runs either before the parent lock is taken or under the parent lock the run already holds.
	// A reconcile that judges the run ended or stopped is a Stuck.
	// An unreachable origin proceeds.
	// A returned error is returned from Call.
	//
	// Nil means no reconcile.
	Reconcile func() (fabriclayout.OriginReport, error)
	// RemoveFollowUp returns the step that settles the run's batten record.
	// A stopped reason whose way forward names `lym fabric remove` ends in that step instead of the resume.
	// The removal deletes the task worktree the resume runs in.
	// The reason of an ended run has the step added after the removal it names.
	// An empty answer keeps the resume of a stopped reason and adds nothing to an ended one.
	//
	// Nil means no follow-up.
	RemoveFollowUp func() string

	// Slug is the run's slug, which the adopt commands name.
	Slug string
	// AdoptSubject returns what `lym adopt` takes to move the run: the beam or `root`.
	// A returned error and an empty answer both read as the run's Slug.
	//
	// Nil means the run's slug.
	AdoptSubject func() (string, error)
	// ParentHoldsTaskWork reports whether the parent branch already holds the task's work.
	// A true answer marks the run as past its parent-side merge.
	// For a beam's merge task it is true only once the parent has the task's head as an ancestor.
	// It is read before the owner checks.
	// A parent holding the work skips both owner checks and the unreachable halt.
	// A returned error halts the run.
	//
	// Nil means the run is not past the merge.
	ParentHoldsTaskWork func() (bool, error)
	// ParentOwner reads who owns the parent, from the local board the origin reconcile left.
	// A returned error halts the run.
	//
	// Nil means the parent is owned here.
	ParentOwner func() (ParentOwnership, error)
	// OwnedElsewhere reads whether another machine owns the run now, from a board it pulls first.
	// owner is that machine and subject is what `lym adopt` takes to move the run.
	// It is read after the parent-side merge, before the landing is recorded or marked.
	// A returned error is returned from Call as a transient failure, so the landing is re-stepped once origin answers.
	//
	// Nil means the run is owned here.
	OwnedElsewhere func() (owner, subject string, elsewhere bool, err error)
	// HandOver hands the run over to owner, under a takeover entry naming owner and subject.
	// It ends the run's processes, archives its local tips and removes or leaves its pair as the caller's wiring decides.
	// The error it returns wraps `fabricengine.ErrHandedOver` once the run is handed over, and any other error is a failure.
	//
	// Nil is never called, since a nil OwnedElsewhere never answers elsewhere.
	HandOver func(owner, subject string) error
	// LandLocally records the run's landing with tip as its tip, and hands its push to the parent's pusher.
	// tip is the parent's head right after the parent-side merge.
	// On a pass whose merge commits, that head is the run's own landing commit.
	// On a re-run over a parent that already holds the run's work, it is the parent's head.
	// A standing landing of the run is rewritten with that tip.
	// It commits the run's status records, and holds that commit back from origin until the landing's push is made.
	// It runs after the parent-side merge, on every pass that lands, unless PushSkipped is set.
	// A returned error is returned from Call.
	//
	// Nil records no landing, and the run's status records are then still committed.
	LandLocally func(tip string) error
	// ParentAheadByOwed reports whether the local parent branch is ahead of origin by landing tips alone.
	// Each of those tips must be recorded as a push still owed.
	// Such a parent takes the landing as a level one does.
	// A returned error is returned from Call.
	//
	// Nil reads as no owed tip.
	ParentAheadByOwed func() (bool, error)
	// ParentPushState reads the state of the push the parent branch owes.
	//
	// Nil reads as no landing owed and none refused.
	ParentPushState func() (ParentPush, error)
	// OwedPushWayForward returns the way forward the failed push record of the parent branch's owed push words.
	// It is empty when no such record stands.
	//
	// Nil reads as no record.
	OwedPushWayForward func() (string, error)

	// LandBlockers reads what still works under the beam the run lands:
	// its open member entries and the local pairs forked from it.
	// It is read under the parent lock, right after the owner checks, and any remaining blocker halts the landing.
	// A returned error halts the run.
	//
	// Nil means no beam to check, which is the value for every recipe but pawl.
	LandBlockers func() ([]LandBlocker, error)
	// ParentWorktree is the name of the beam's parent worktree, where a cancel runs.
	// It is empty when no land blockers are wired.
	ParentWorktree string

	// Queue is the parent branch's landing queue.
	// With a nil Queue the run joins none and lands alone.
	// QueueRunID, RecordsHead, RecordsToHold, NewestLanding, MergesClean and Backstop are then not read.
	Queue *landingqueue.Store
	// QueueRunID returns the run id the run's queue entry holds.
	// It stays the same over the run's processes, and no other run of the same slug has it.
	QueueRunID func() (string, error)
	// RecordsHead returns the head of the run's records branch, which the run's queue entry holds.
	RecordsHead func() (string, error)
	// NewestLanding returns the newest commit that names the run on the local parent branch's first-parent history.
	// The bool reports whether one was found.
	NewestLanding func() (string, bool, error)
	// MergesClean reports whether merging ref into the task branch needs no conflict session.
	MergesClean func(ref string) (bool, error)
	// Backstop holds the reads and the write that finish the records of a move whose mover did not.
	Backstop landingqueue.BackstopSeams
	// DetachState reads whether the task worktree is detached from its branch, with its marker and dirty paths.
	//
	// Nil reads as not detached.
	DetachState func() (fabricengine.DetachState, error)

	// MemberDeps builds the seams of another queued run from the pair path its queue entry names.
	// A nil MemberDeps takes no batch: the run lands alone.
	// WriteLedgerLanding, FirstParent and Detach are then not read.
	MemberDeps func(pairPath string) (Deps, error)
	// WriteLedgerLanding records the landing of the run slug on the parent branch at tip.
	// The landing holds the records commit records back from origin.
	WriteLedgerLanding func(slug, tip, records string) error
	// RecordsToHold returns the records commit a landing of this run must hold, given its records commit:
	// the oldest one of its landings that origin lacks, or records.
	RecordsToHold func(records string) (string, error)
	// BuildChain writes one landing commit per link on base, over the task pair.
	// Every landing on the local parent reads it, a run landing alone with one link.
	BuildChain func(base string, links []fabricengine.ChainLink) (fabricengine.ChainResult, error)
	// FirstParent returns the first parent of commit, read over the task pair.
	FirstParent func(commit string) (string, error)
	// Detach checks commits out in the task worktree with a detached HEAD and puts it back on its branch.
	Detach DetachDeps

	// CommitParentRecords commits the parent pair's own run records.
	// It runs after the landing's merge of the parent branch and before the parent-side merge.
	// Sibling runs leave their status records uncommitted in the parent pair,
	// and the merge guard refuses any tracked modification there.
	// A clean subtree is a no-op, and a returned error is Stuck.
	//
	// Nil means "no parent run records to commit".
	CommitParentRecords func() error

	// MergeState probes the pair's merge state.
	// AbortMerge aborts the pair's parked fabric merge.
	// StopConflictSession stops every live conflict-session strand of the run.
	// Together they clear the merge-in that a producer's own earlier attempt left parked.
	// That clearing runs before the clean-tree check that precedes a fresh merge-in.
	// StopConflictSession returns an empty guid and a nil error when each strand stopped or none is live.
	// It returns the guid of the strand whose stop failed beside its error.
	// It returns an empty guid beside an error when the strand table could not be read.
	//
	// A nil MergeState skips the step, a nil AbortMerge aborts nothing, and a nil StopConflictSession stops nothing.
	MergeState          func() (fabriclayout.MidMergeState, error)
	AbortMerge          func() error
	StopConflictSession func() (guid string, err error)

	// MergeInBasePath is the file, in the run's scratch directory, that holds the task head a merge-in started from.
	// It is written before the merge-in, unless it already stands.
	// It is removed once RemoveLeftovers ran over it.
	MergeInBasePath string
	// RemoveLeftovers removes the ignored files left in the directories a merge-in deleted since the commit base.
	// It returns the paths of the removed files.
	// It runs before the clean check of every merge of the parent, and after the merge, while the base file stands.
	// A returned error ends that merge step in an error, and the base file stays.
	//
	// An empty MergeInBasePath or a nil RemoveLeftovers removes nothing.
	RemoveLeftovers func(base string) ([]string, error)

	// TaskHead returns the task branch's local HEAD SHA.
	TaskHead func() (string, error)

	// MarkTaskDone marks the task's board entry done.
	// It runs only under PushSkipped, after the run's records are committed.
	// It returns once the mark is made.
	// A returned error is returned from Call, so the landing is re-stepped and the mark is written again.
	// landingshed names no board path, so the board wiring lives in the closure.
	//
	// Nil means "no board to update", and the step fails safe by leaving the board untouched.
	MarkTaskDone func() error

	// RecordLanding records commit as the run's landing commit, so the dobby driving the run can name it.
	// It is the commit that brought the run's work to the parent, also when an earlier call or a batch landed it.
	// It is empty when that commit is unknown, and the parent's head for a run that brought the parent nothing.
	// emptyDiff reports that the landing changed no code path against the parent head merged into the task worktree,
	// and that none of the run's work then reached the parent branch.
	// A landing whose work is the history it merges is not empty.
	// It runs after the parent-side merge and before the push is handed on.
	// A failure is only logged; nil records nothing.
	RecordLanding func(commit string, emptyDiff bool) error
	// SettleBaselines sets the cost baselines of the hub's test packages from what the run's gate measured.
	// It is for work that has landed in commit, the parent commit that holds the work.
	// For a run that landed alone it is its landing commit, or the parent's head when the parent already held the work.
	// For a batch it is the last landing commit of the batch.
	// landed are the tasks of that batch, the run's own included, which the same gate covered;
	// it is empty for a run that landed alone.
	// It runs at every landing that is recorded.
	// It only logs a failure; nil settles nothing.
	SettleBaselines func(commit string, landed []string) error
	// RecordLandedSize records the size of the diff the run landed.
	// The diff runs from the parent head merged into the task worktree to the landing commit.
	// When an earlier call or a batch made the landing, it runs from the landing commit's first parent instead.
	// The finalize step calls it after recording the landing and before it hands the push on.
	// It only logs a failure; nil records nothing.
	// It is not called when no such base is known.
	RecordLandedSize func(from, to string) error

	// FindLanding finds the commit that landed the run on the parent branch from keptTip, the last commit of the task.
	// It reads the task pair's code repository and writes nothing.
	// Nil keeps no landing commit for a landing the finalize step did not make itself.
	FindLanding func(keptTip string) (fabricengine.LandingSearch, error)
	// CommitTime returns the committer time of the commit sha, which the index row holds as the landing time.
	// Nil writes no index row.
	CommitTime func(sha string) (time.Time, error)
	// IndexRowBase returns the index row with the fields the finalize step does not know:
	// the board handle and title, the recipe, the drift verdict and the kept records.
	// Every source is durable, so a resumed landing answers the same.
	// Nil writes no index row.
	IndexRowBase func() (shedrun.IndexRow, error)

	// ConfigChanges returns the task's changes to its own per-worktree config files since its fork point.
	// It runs before the landing's own first merge of the parent into the task, for the changes and their base.
	// That base is the fork point or the parent tip an earlier merge brought in.
	// It runs again under the parent lock, before any merge there, for the parent's current values.
	// The result is only reported as a notice: landing never carries those files to the parent.
	// A returned error is logged and reported as a notice, never a stop.
	//
	// Nil means "no config changes to report".
	ConfigChanges func() (fabriclayout.ConfigChanges, error)

	// ApplyLocalPattern writes the changes of local PATTERN entries the task declared, the entries no commit carries.
	// It runs after the parent-side merge and before the push is handed on, on every pass that lands,
	// so a second call must leave what the first wrote.
	// A returned error is logged and reported as a notice, never a stop: the code has landed.
	//
	// Nil means "no local PATTERN entries to write".
	ApplyLocalPattern func() error

	// Notify queues one single-line notice about the landing under way for the hub's orchestrator.
	// It runs once, when a gate under the parent lock failed with no failed run and is about to run again.
	// A failure is only logged, since no landing depends on the notice.
	// landingshed names no orchestrator path, so the delivery wiring lives in the closure.
	//
	// Nil means "no one to notify".
	Notify func(line string) error
	// NotifyLanded queues one single-line notice of work the landed run leaves the hub's orchestrator.
	// It runs at Done, when the config changes or the local PATTERN write produced a line.
	// The notice must outlive the removal of the run's worktree, which can come before the orchestrator reads it.
	// A failure is only logged, since no landing depends on the notice.
	//
	// Nil means "no one to notify".
	NotifyLanded func(line string) error
	// WokeRecently reports whether the machine woke from a sleep so recently that its network may still be coming back.
	// While it does, no notice of a gate that failed with no failed run goes out.
	//
	// Nil means "it did not".
	WokeRecently func() bool

	// GateKey is the key of the hub's gate.yaml the row runs after a merge-in:
	// `finalize` for Finalize.
	// It is set on each row's own copy of Deps and read as set, with no default for an empty one.
	GateKey string
	// VerifyCommand returns the call of the named gate key.
	// For the Finalize row, that call runs in the task worktree after a merge-in.
	// A darn run with a tree-scoped diff returns the tree-scoped command in its place.
	// The clean-tree checks around the merge-in run whether or not a command is wired.
	// On a fresh run, Deps is built before the command's source exists.
	// So the source must be read each time the gate runs, never once at construction.
	// A refusal of the gate config is the returned error, carrying its own way forward.
	//
	// Nil means "no verify wiring":
	// the gate never runs and nothing is logged.
	// An empty returned string means the source carries no command for the key, which skips the gate with a warning.
	VerifyCommand func(gateKey string) (string, error)
	// BaseCommand returns the command whose verified-tree entry every landing pass keeps.
	// That keeps a pass from pruning the entry the next review round diffs from.
	// It is read at each gate call.
	// Nil, or an empty answer, names none.
	BaseCommand func() (string, error)
	// GateTiers returns the tier numbers the named gate key runs, in order.
	// Told, and required wherever a failure record is written:
	// a nil lookup would panic on a failing log with no tier summary line.
	GateTiers func(gate string) ([]int, error)
	// GateRunsWhole reports whether the named gate key has scope all, the one scope whose call may be narrowed to the diff.
	// It is read at each narrowing decision.
	// Nil, or an error, keeps the gate's call as it is.
	GateRunsWhole func(gate string) (bool, error)
	// GateNarrowingTrusted reports whether a gate narrowed to the import graph may judge a change of the given paths.
	// The paths are worktree-relative, and the hub's gate config rules.
	// A change the config ranks high risk is not trusted.
	// It is read at each narrowing decision the key's scope allows.
	// Nil, false or an error keeps the gate's call as it is.
	GateNarrowingTrusted func(paths []string) (bool, error)
	// FailingTests parses a failed verify's log into the failing tests the failure record names.
	// It is told so this package stays free of the module that owns the log format.
	// Nil records no tests.
	FailingTests func(log string) []verifytree.FailedTest
	// TraceFailure traces a failed verify's log, run at head, to the plan cards that hold the failing code.
	// The failure record's cards, later range and untraced locations come from the trace.
	// It is told so this package stays free of the plan and quarry modules.
	// Nil traces nothing, as for a run with no plan.
	// A trace error is logged and leaves the record without the fields.
	// It is set for a tapestry run and nil for a darn run.
	TraceFailure func(log, head string) (verifytree.FailureTrace, error)
	// VerifyDir is the told directory of `internal/verifytree`'s verified-tree record, running marker and verify log.
	// Every plan-verify site of the worktree shares it, so a pass at one site lets the next skip.
	// Told, never derived, per the Told-Geometry Invariant.
	VerifyDir string
	// VerifyHold is the told pause hold of the post-merge verifies.
	// It holds a verify while a pause covers the run, and stops its command past the grace end.
	// Nil holds nothing.
	VerifyHold *verifytree.PauseHold
	// GateConfig is the told reader of the hub's gate config, read before each verify.
	// A verify is skipped on an earlier pass only while that config declares what it declared then.
	// Nil skips on the same command and tree alone.
	GateConfig func() (gateslot.Config, error)

	// Shuttle is the told session-runner seam of the conflict resolver.
	Shuttle mergeresolve.Shuttle

	// EnginesRun returns the names of the engines the task's sessions ran under.
	// The names pick the credit block's engine lines.
	// For Finalize, it is read once per Call, before any parent-side mutation.
	// For PR-Review, it is read each time the pull request's body is set.
	// A returned error is returned from Call.
	//
	// Nil means "no engine ran", so the credit block carries no engine line.
	EnginesRun func() ([]string, error)

	// DriftVerdict returns the task's regression check as a markdown section.
	// It is appended to the change description's body in the pull request and the landing commit.
	// An empty answer carries no section, and a returned error is returned from Call.
	//
	// Nil means "no regression check".
	DriftVerdict func() (string, error)

	// Rulings returns the section that lists every call made on the run once its task's scope closed.
	// It goes after the regression check.
	// An empty answer carries no section, and a returned error is returned from Call.
	//
	// Nil means "no ruling".
	Rulings func() (string, error)

	// Registry is the resolved model-spec registry for the conflict spec's alias.
	Registry modelspec.Registry
	// Config is the loaded landing.yaml configuration.
	Config Config

	// Lock is the parent lock's told seams.
	Lock ParentLockDeps
	// ReadParentTips reads the parent branch's local and upstream tips over the task pair, fetching first when fetch is true.
	ReadParentTips func(fetch bool) (fabriclayout.ParentTips, error)
	// ChangedPaths returns the sorted paths that differ between from and to, over the task pair.
	ChangedPaths func(from, to string) ([]string, error)
	// PathsAt returns the paths of paths that commit's tree holds, over the task pair.
	PathsAt func(commit string, paths []string) ([]string, error)
	// MergeBase returns the best common ancestor of the task pair's HEAD and ref.
	MergeBase func(ref string) (string, error)
	// MergeRecordPath is the told merge record file, in the run's scratch directory.
	MergeRecordPath string
	// AutorunApproval reads the operator's approval of the task's autorun files, reporting whether one is recorded.
	// Finalize halts a change that adds or changes an autorun file unless that approval still holds.
	//
	// Nil checks no autorun file.
	AutorunApproval func() (AutorunApproval, bool, error)

	// FixerSeats is the seat runner the merge fixer session runs on, which `*seatengine.Engine` satisfies.
	FixerSeats fixerSeats
	// DecisionRecordPath is the run's decision record.
	DecisionRecordPath string
	// PlanDir is the run's plan directory; empty for a darn run, which has none.
	PlanDir string
	// LineChange reads the paths, line count and added lines of the change between two commits of the task pair.
	LineChange func(from, to string) (fabriclayout.LineChange, error)
	// CodeFileAt reads the file at a slash-separated repository-relative path in a commit of the task pair.
	// It reports false when the commit holds no such file.
	CodeFileAt func(commit, path string) ([]byte, bool, error)
	// IsTestFile reports whether a slash-separated repository-relative path is a test file of the run's language.
	IsTestFile func(path string) bool
	// RowEntry answers the current entry of the named row from the run's status history.
	// That lets a row's attempt record keep one identity across its resumes.
	RowEntry func(row string) (int, error)
	// TaskRemoteTip reads the task branch's remote-tracking tip, `origin/<task branch>`, without a fetch.
	// It answers "" when there is none.
	// A changed tip shows that some writer moved that ref during a fixer session, which need not be the session.
	TaskRemoteTip func() (string, error)
	// IsAncestor reports whether the commit sha is ref or one of its ancestors, over the task pair.
	IsAncestor func(sha, ref string) (bool, error)

	// PullRequest is the PR-Review row's told seams.
	PullRequest PullRequestDeps

	// Gather is the told seams of the wait before the parent lock, in which the run gathers a landing batch.
	Gather GatherDeps

	// Hold is the told seams of what on the board holds the run's landing.
	Hold HoldDeps
}

// HoldDeps carries the told seams through which Finalize reads and shows what holds the run's landing.
type HoldDeps struct {
	// Actions names the board's actions that hold the run's landing, each by handle and slug, none when nothing does.
	// An error holds the landing too, since a hold may stand behind it.
	// Nil reads as none.
	Actions func() ([]string, error)
	// ShowStatus makes the run's board status show detail after its row, and restores the status for an empty detail.
	ShowStatus func(detail string) error
}

// GatherDeps carries the told seams of Finalize's wait for other runs to join its landing batch.
type GatherDeps struct {
	// Runs reads the hub's in-flight runs on this machine, the caller's own among them.
	// A run whose records cannot be read is left out.
	// Nil waits for none, so the run goes to the parent lock at once.
	Runs func() ([]GatherRun, error)
	// Now reads the clock the wait's deadline and the estimates run on.
	Now func() time.Time
	// Sleep waits d or returns the context's error once ctx ends first.
	Sleep func(ctx context.Context, d time.Duration) error
}

// GatherRun is one in-flight run as the batch wait reads it.
type GatherRun struct {
	// Slug is the run's slug, as its landing queue entry names it.
	Slug string
	// ParentBranch is the branch the run lands on.
	ParentBranch string
	// Rows are the row names of the run's recipe, in order.
	Rows []string
	// Current names the row the run is at; empty means its first row.
	Current string
	// LastReviewRow names the last row of the run's recipe in a review segment, empty when the recipe has none.
	LastReviewRow string
	// Running reports whether the run is running, rather than paused, halted, failed or done.
	Running bool
	// Held reports whether an action holds the run's landing.
	Held bool
	// History is the run's status history, oldest entry first.
	History []shedengine.HistoryEntry
}

// DetachDeps carries the told seams of a detached checkout of the task worktree.
type DetachDeps struct {
	// WriteMarker records that the worktree is detached from the task branch by the landing itself.
	WriteMarker func() error
	// RemoveMarker removes that record; an absent one is no error.
	RemoveMarker func() error
	// Checkout checks commit out with a detached HEAD.
	Checkout func(commit string) error
	// Tree returns the tree SHA of commit.
	// Nil reads no tree, so a gate run over a detached commit is never skipped for an earlier pass in this process.
	Tree func(commit string) (string, error)
	// Discard puts each changed tracked file of the detached worktree back to the commit checked out.
	// It returns the paths it put back.
	Discard func() ([]string, error)
	// Restore checks the task branch out again, leaving the branch where it points.
	Restore func() error
}

// PullRequestDeps carries the told seams the PR-Review row decides and opens the run's pull request through.
// The row treats every field as required but the ones `optionalPullRequestSeams` names.
type PullRequestDeps struct {
	// RecordPath is the run's pull-request record file, tracked with the run's records.
	// RecordLockPath is the advisory lock that guards it.
	RecordPath     string
	RecordLockPath string
	// CommitRecord commits the record's file, or its removal, to the pair's records and starts their push.
	CommitRecord func() error
	// Mode reads `beam.pull_request` for the landing run through the per-task lookup.
	// The run's own worktree files and entry values apply first, then the board's project chain up to the prime.
	// After those comes the template.
	// A returned error is a lookup that failed, and it names the file to fix.
	Mode func() (string, error)
	// Origin reads the facts about the task pair's origin that a pull request needs.
	Origin func() (Origin, error)
	// API opens the GitHub calls for the repository the origin URL names.
	API func(originURL string) (pullrequest.API, error)
	// PushTask pushes the task branch to its origin and returns once the push has finished.
	PushTask func() error
	// CommitsMissing lists the task commits not reachable from merged, the head GitHub merged.
	CommitsMissing func(merged, task string) ([]string, error)
	// TaskHasCommits reports whether the task branch holds a commit the local parent branch lacks, read by git.
	TaskHasCommits func() (bool, error)
	// DirtyPaths lists the task worktree's uncommitted paths.
	DirtyPaths func() ([]string, error)
	// MailAgent posts line to the creel strand named strandName.
	MailAgent func(strandName, line string) error
	// Sessions starts and stops the interactive session the operator works the pull request with.
	// `*shuttleengine.Runner` satisfies it.
	Sessions prSessions
	// SessionLive reports whether the strand guid names is live.
	SessionLive func(guid string) (bool, error)
	// RegisterSession registers the process of the session's pane under the run, so a teardown ends it.
	RegisterSession func(guid string) error
	// PauseCovered reports whether a pause covers the run at the time of the call.
	PauseCovered func() (bool, error)
	// Now reads the wait's clock.
	// Sleep waits d or returns the context's error once ctx ends first.
	Now   func() time.Time
	Sleep func(ctx context.Context, d time.Duration) error
	// RecordChanges opens a watch on the record file and returns a channel that delivers a value after a change to it.
	// It also returns the function that ends the watch.
	// A nil channel, as when no watch can be opened, leaves the wait on its timer.
	RecordChanges func() (changes <-chan struct{}, stop func())
	// BeamRecord reads the pull request the beam's landing record holds and reports whether it holds one.
	// A non-nil BeamRecord marks the landing as a beam's, and is nil on every run but a beam's.
	BeamRecord func() (pullRequest BeamPullRequest, recorded bool, err error)
	// DropBeamRecord drops the pull request from the beam's landing record and commits the landing directory.
	// It is nil on every run but a beam's.
	DropBeamRecord func() error
}

// ParentPush is the state of the push a parent branch owes.
type ParentPush struct {
	// Owed reports whether a landing on the parent still waits for its push.
	Owed bool
	// Refused reports whether a refused push of the parent stands, which no retry clears.
	Refused bool
	// WayForward is the way forward of the refused push, empty without one.
	WayForward string
}

// ParentOwnership is who owns the parent a run lands on.
type ParentOwnership struct {
	// Slug is the parent pair's slug, empty when the parent is the prime.
	Slug string
	// Owner is the machine that owns the parent, empty when no other machine does.
	Owner string
	// Here reports whether this machine may land on the parent.
	Here bool
}

// ParentLockDeps carries the told seams the parent lock guard takes the lock through.
type ParentLockDeps struct {
	// Store is the parent lock store.
	// Nil means no lock is wired, and the guard takes none.
	Store *parentlock.Store
	// Owner returns the identity the lock is taken in: the run, and the process that holds the lock while the run is away.
	Owner func() (parentlock.Owner, error)
	// WaitPath is the run's wait record file.
	WaitPath string
	// PauseRequested reports whether the operator asked for the wait to end.
	// The request comes with a `--after` naming the row waiting in the parent lock's queue.
	// Nil reads as never.
	PauseRequested func() (bool, error)
	// Sleep waits d or returns the context's error once ctx ends first.
	// Nil waits on a real timer.
	Sleep func(ctx context.Context, d time.Duration) error
}
