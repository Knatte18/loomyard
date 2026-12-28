// Package battencli drives one task worktree's whole lifecycle as a single Shed run from the hub's prime worktree.
// `Command` returns the cobra command tree of `lym batten`.
// The package is outside the Fabric Vocabulary Invariant's owner set.
// So no identifier, literal, or comment in it, or in `internal/battenshed` or `internal/battenrecipe`,
// may name either side of the pair.
// Write "the task worktree", "the pair", or "the hub's prime worktree" instead.
//
// "lym batten run <slug>" is one pass: it runs the run to its next halt or yield and exits.
// `RunPassInProcess` runs a pass inside the caller's own process, and `StartFirstPass` starts a first pass detached.
// A pass started by hand runs in a process of its own and afterwards makes sure the parent worktree's dobby is live.
// It brings up a dobby that is down, with its orch, and never brings up the dobby alone.
//
// `lym batten goto` and `lym batten cancel` record one event in the hub's event record once their effect is done.
// Each takes `--why` for the reason recorded with it.
//
// "lym batten cleanup [--apply]" removes done runs' records and scratch, and aged orphan scratch.
// Without --apply it is a dry run.
// `ClearMotifRun` removes one slug's records the same way, only if its run is done and its child recipe is motif.
// A promoted Sketch starts over the motif run that made it, with no hand step.
//
// "lym batten cancel <slug> [--remove]" ends a run for good from the prime, in any state.
// A second cancel finishes an interrupted one.
// Without --remove, the pair is kept.
// "lym batten cancel <slug> --remove" is the step before the slug runs again.
// With --remove the pair and its task branches are removed.
// The task branch's tip is archived before the branch is deleted, unless the parent branch contains that tip.
// The envelope's `archive_handed_off` is true when a background child archives any such tip after the cancel returns.
// `archive_tags` is then empty, and otherwise lists the tags of the tips the cancel deleted itself.
// A cancelled beam project is ended like a task, its dobby with its run, and then its orch and watcher are stopped.
// `lym beam create <slug>` starts the run again.
// With --remove the beam's life ends too: the project's beam flag is cleared and its members are untouched.
//
// A beam project runs as a task does, with the pawl recipe's own rows past Worktree-Create.
// A fresh start claims the slug's board entry as it seeds the run's status, before the pair exists,
// so the board's run lock starts at that claim and the entry takes no draft from then on.
// A task set to draft before the claim stays one: the start gives way, with no status and no pair.
// The Worktree-Create row claims the entry once more and records this machine as its owner.
// A pair is forked from the entry's parent beam, or from the prime outside a beam.
// A machine starts, resumes and claims only what it owns.
// "lym batten status" reports the slug's effective owner as `owner_machine`,
// and whether this machine holds it as `owned_here`.
//
// "lym batten overview" is a hidden pane verb that draws a window's dobby section and its orch section.
// The package also offers the reads of what a worktree's dobby drives.
// `DobbyRuns` also acts on each run this machine owns: it starts the pair's pusher and settles the run's code tip.
// `DobbyViewReader` builds the dobby's view from outside its process and acts on no run.
package battencli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/selfreportconfig"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/spf13/cobra"
)

// battenCLI carries the state of one batten command tree.
// Every batten verb hangs off this receiver.
type battenCLI struct {
	// location is the resolved location of the hub's prime worktree.
	location *lymcwd.Location
	// env is the assembled environment of the run's recipe.
	env shedrecipe.Env
	// shedPaths carries the values the run's Shed reads itself.
	shedPaths shedbuild.ShedPaths
	// slug is the task slug read from the command's own arguments.
	slug string
	// caller is the recorded caller label, classified from the strand variable.
	// It is empty on a hand-populated receiver, which records none.
	caller string
	// routing is the recipe's producer-graph projection recorded for the run.
	// It is zero on a hand-populated receiver, which reports no progress.
	routing shedengine.Routing
	// untilStop, when non-nil, replaces the shared --until-stop drive of the run verb.
	// It makes the run verb testable without a detached loop.
	untilStop func(ctx context.Context, attempt string) ([]byte, error)
	// recordsDeps, when non-nil, replaces the calls that commit the run's records.
	// It makes the run verb testable without a git pair.
	recordsDeps func() commitStatusDeps
	// spec is what the verbs read at run time.
	// It is always non-nil after construction,
	// and is filled in place, since the verbs hold the pointer before the pre-run first runs.
	spec *shedverbs.Spec
	// driverFlag carries the --driver value of "run" and "step".
	// Empty means "unset", which resolves to the Go driver.
	driverFlag string
	// childDriverFlag carries the --child-driver value.
	// The auto-seeded seed records it as params.child_driver, and only when childDriverFlagSet is true.
	// Empty means "unset": the child then takes its recipe's driver_kind, then shed.driver_kind.
	childDriverFlag string
	// driverFlagSet records whether the operator typed --driver, rather than cobra filling in the default.
	// The value alone cannot carry that distinction, since the default is itself a legal driver name.
	driverFlagSet bool
	// childDriverFlagSet records whether the operator typed --child-driver.
	childDriverFlagSet bool
	// parentOwner names the machine, other than this one, that owns the worktree parent on the board.
	// The empty parent is the prime. The result is empty when no other machine owns it.
	// Nil selects the board's owners through the owner seams.
	parentOwner func(parent string) (string, error)
	// landingHeld reports whether the landing hold of the worktree parent stands, the prime never being held.
	// Nil reads the local board's entry of parent.
	landingHeld func(parent string) (bool, error)
	// passSpawn starts `<lym> <args>` detached in its own process group, with dir as its working directory.
	// It returns the started process's pid. Nil selects the default spawn.
	passSpawn func(dir string, args []string) (int, error)
	// dobbyLive reports whether the dobby described by the geometry is running; nil selects the default read.
	dobbyLive func(dobbyengine.Geometry) (bool, error)
	// pairStart brings up the worktree named parent, together with its dobby and its orch.
	// Nil selects the default bring-up over this receiver's prime worktree.
	pairStart func(parent string) error
	// reconcile runs the run-scope origin reconcile of a slug that is being resumed.
	// It is never nil on a receiver that resumes a run.
	reconcile func(slug string) (fabriclayout.OriginReport, error)
	// catchUp runs the catch-up from origin over this pass's own run, before a pass that is not a continue pass resumes.
	// Nil reads as no catch-up, which only a hand-populated receiver has.
	catchUp func() (dobbyengine.CatchUpReport, error)
	// detachNotice posts line, the notice of the run's detached code worktree, to the run's parent.
	// It reports whether the line was posted.
	// Nil posts nothing, which only a hand-populated receiver has.
	detachNotice func(line string) (posted bool, err error)
	// codeDetached reports whether the run's code worktree is detached by hand, for a pass that runs no catch-up.
	// Nil reads nothing, which only a hand-populated receiver has.
	codeDetached func() (bool, error)
	// readopt carries the seams that re-make a live pair whose task worktree is gone.
	// A receiver that skips the arm leaves it zero, which reads as no re-adoption.
	readopt readoptSeams
	// backoffSleep sleeps for one delay of the backoff that the create of a pair waits out before it reads origin again.
	// Nil sleeps for the delay.
	backoffSleep func(time.Duration)
	// reconcileOptions bounds the run-scope origin reconcile of a resume and of a gone pair's re-adoption.
	// The zero value makes one attempt, which a hand-populated receiver keeps.
	reconcileOptions fabricengine.ReconcileOptions
	// continuePass carries the hidden --continue-pass value of "run".
	// The pass is one that dobby schedules into a run it already drives,
	// so the pre-run skips the resume's origin reconcile, the Open-Window re-run and the pause refusal.
	continuePass bool
	// noReopen carries "run"'s hidden --no-reopen value, which skips only the Open-Window re-run.
	noReopen bool
	// resumeParked carries the hidden --resume-parked value of "run" and "step": the dobby's resume pass of a parked run.
	// It sets the park aside in the act check, and the pass hands it to Run-Shed and the child's start.
	resumeParked bool
	// owner carries the seams of the owner checks.
	// The arm fills it with the hub's owner seams when it is zero.
	// A receiver that skips the arm keeps it zero, which reads as no owner check.
	owner ownerSeams
	// resolveAccount resolves the Claude account row of the worktree slug, which the hub of the given prime location holds.
	// Its last argument is whether a worktree that already holds a row keeps it.
	// The wiring fills it, and its refusal stops the create.
	resolveAccount func(prime *lymcwd.Location, slug string, keepRow bool) error
	// dropAccountRow removes the Claude account row the slug still holds, before a new worktree takes the slug.
	// The wiring fills it, and its error stops the create.
	dropAccountRow func(prime *lymcwd.Location, slug string) error
	// guard carries the pre-run's refusals of a cancel under way, a dirty source and a left pair.
	// The arm fills it with the hub's start guard when its Marker is nil.
	// A hand-populated receiver leaves it zero, which checks nothing.
	guard startGuard
	// motifRunClearPending records that the start replaces a done motif run.
	// That run is removed once the owner check passes.
	motifRunClearPending bool
	// beam carries the Worktree-Create reads of a beam project's run.
	// The hub's landing seams fill it. A hand-populated receiver leaves it zero, which reads every entry as a task.
	beam landingSeams
	// beamHold reads the board entry of the beam that a member's pair was made under:
	// its status, and whether its run holds the entry, which keeps the member from joining.
	// Nil reads the local board.
	beamHold func(beam string) (status string, held bool, err error)
	// firstPassAnchor is the anchor the first pass records as the seed's anchor param; empty records none.
	firstPassAnchor string
	// preDrive re-reads the cancel's lock and the seed when an absent status is seeded, under the shed's run lock.
	// Nil checks nothing, which only a hand-populated receiver has.
	preDrive func() error
	// commitStatus is the run's status-commit seam for the Worktree-Create row a fresh start seeds.
	// Nil commits nothing, which only a hand-populated receiver has.
	commitStatus func(producer, st string) error
	// runVerdict reads the act rule's verdict for the slug's run, with a shed pause set aside:
	// batten's own verbs resume that pause themselves.
	// The arm fills it over the run's records.
	// Nil checks nothing, which only a hand-populated receiver has.
	runVerdict func() (runfsm.Verdict, error)
	// clientAttached reports whether any client is attached to the task worktree's reed session.
	// Nil reads as no reopening, which only a hand-populated receiver has.
	clientAttached func() (bool, error)
	// machineName reads this machine's name for the shed being built.
	// Nil selects the default read.
	machineName func() (string, error)
	// startPusher starts the prime's pusher and the run's pair's, which a resume does before the run acts.
	// Nil starts nothing, which only a hand-populated receiver has.
	startPusher func()
	// pusherStart is the pusher start startPusher runs for each worktree.
	// Nil selects the default start.
	pusherStart func(runpusher.Target) (bool, error)
	// inProcess carries a pass that runs inside its caller's process, as a dobby runs each pass; nil for a pass in its own.
	inProcess *inProcessPass
}

// battenRunText carries the Use, Short and Long text of batten's own run verb.
var battenRunText = shedverbs.VerbText{
	Use:      "run [<run-id>]",
	Audience: clihelp.AudienceOperator,
	Short:    "run one pass of a task worktree's whole lifecycle run, to its next halt or yield",
	Long: `run drives the pair's create/run/teardown lifecycle one pass, to its next
halt or yield: done, blocked, paused, or a yield while the child's own run goes
on. A run is one pass after another, started by its parent worktree's dobby or
by hand; after its pass, run makes sure that dobby is live. Invoked against a
slug with no persisted status, it starts a fresh run. Invoked against one
already in progress, it resumes
silently from the persisted current producer -- there is no re-seed flag,
because every operator-fixable refusal this task raises lands as blocked,
which is the everyday resume path. The dobby of the run's parent worktree
removes a done run's record once its landing and run watch are settled.
Before it drives anything it asks whether the run may act:
a covering pause, a paused run, a cancel under way and another machine's
ownership each refuse it, naming the way forward. A slug whose done record still stands refuses,
naming "lym batten cleanup --apply" and the leftover branches to delete,
unless it is the done motif run of a task whose recipe the board resolves to raddle, which the start removes.

The Go driver meets an unexpected stop with its rule table and a cold tackler
agent before the orch sees it; a second run for the slug is refused while the
first holds the driver lock.

An omitted run-id refuses by name rather than defaulting to "self".

The Open-Window, Seed-IDE, Open-IDE and Close-Window rows are Command rows,
each run only when its gate is on. Close-Window runs once the task's own run is
done, before Land, and by default detaches every terminal from the task
worktree's reed session; ` + battenKeyName("close_window") + ` gates it. Land first copies the
task's friction notes into the hub's friction directory when the task's
` + frictionModelName() + ` is set and ` + selfreportconfig.KeyName() + ` is not off.
No Close-IDE row exists: VS Code's command line cannot close a window. The
battenshed package doc covers row settings and window reopening.

Example:
  lym batten run some-slug`,
}

// battenVerbTexts carries the Use, Short and Long text of batten's shedverbs-driven verbs.
//
// Every Use string reads "[<run-id>]", not "<slug>".
// An omitted positional is a legal cobra parse that reaches a named refusal, not an arity error,
// so the run-id is documented as optional even though "self" always refuses for batten.
var battenVerbTexts = shedverbs.VerbTexts{
	Status: shedverbs.VerbText{
		Use:      "status [<run-id>]",
		Audience: clihelp.AudienceOperator,
		Short:    "report a task worktree's persisted lifecycle status",
		Long: `status reports a slug's persisted lifecycle status: the current producer, the
state, the error field, "pause_reason" (why a paused run is paused), the activity, and the history, plus the resolved
status path so an operator can find the file. A slug with no seed at all
refuses, listing the seeded run-ids; a seeded slug whose status file is
absent -- hand-seeded, or never stepped yet -- is reported as a determined
answer on the success envelope, not as an error. While a pause covers the
slug, the envelope also carries "paused_since" (when the pause began, RFC
3339) and "paused_by" (the pause's scope); an uncovered slug carries neither.
A running run whose child run has an agent waiting on a dialog carries
"waiting", which names the child's row, the agent and the minutes waited.

With --watch, it performs the same read once as a pre-flight, then tails
the file and never exits, printing a line only when the composed activity
actually changes rather than once per poll.

The run-id positional is required in practice, even though cobra accepts
its absence: prime hosts many slug-addressed batten runs, so an omitted
run-id refuses by name rather than defaulting to "self".

Example:
  lym batten status some-slug
  lym batten status some-slug --watch`,
	},
	Pause: shedverbs.VerbText{
		Use:      "pause [<run-id>]",
		Audience: clihelp.AudienceOperator,
		Short:    "request a pause at a task worktree's next lifecycle producer boundary",
		Long: `pause sets a request the running lifecycle consumes at its next producer
boundary. It does not kill anything -- the machine itself clears the flag
in the persist that records the paused state.

--by <label> records a free-text caller label, such as operator or the orch's
strand name, beside the request. The label is recorded in the paused run's
pause_reason; shed is reserved for lym's own automatic steps and refused.

A paused run stays held until "lym batten run <slug>" resumes it: the dobby
gives it no pass, even when its work already reached its parent.

The run-id positional is required in practice, even though cobra accepts
its absence: prime hosts many slug-addressed batten runs, so an omitted
run-id refuses by name rather than defaulting to "self".

Example:
  lym batten pause some-slug`,
	},
	Step: shedverbs.VerbText{
		Use:         "step [<run-id>]",
		Audience:    clihelp.AudienceOperator,
		SharesTrace: true,
		Short:       "drive a task worktree's lifecycle one producer forward",
		Long: `step drives the pair's create/run/teardown lifecycle exactly one producer
forward from its persisted current producer, seeding a fresh run first when
none is persisted yet -- the single-producer primitive an external
supervisor drives one call at a time.
With --until-stop, step runs the step loop to the run's next stop, the entry
"lym batten run" drives.

After a step that succeeds, the printed trace_file may be gone. Its lines are
then in trace-shared-<day>-batten-step-<slug>.log in the same directory, under
the trace id in the old file's name.

The run-id positional is required in practice, even though cobra accepts
its absence: prime hosts many slug-addressed batten runs, so an omitted
run-id refuses by name rather than defaulting to "self".

Example:
  lym batten step some-slug`,
	},
	Goto: shedverbs.VerbText{
		Use:      "goto [<run-id>]",
		Audience: clihelp.AudienceOperator,
		Short:    "move a halted lifecycle onto a named row, paused, keeping its spent budget",
		Long: `goto moves a halted lifecycle onto the row named by --to and leaves it
paused. It keeps the segment's spent bounce budget, and resets only what the
target row needs to run: the error, the transient mark, a pending resume label
and the pause conditions. It records a "goto" history entry and itself as the
run's pause reason. A bounce-budget-exhausted halt is lifted only by
"lym batten run", never by goto. It refuses while a driver holds the run lock and on a done run,
and never re-opens a finished run. goto moves a halted run only back, to a row at or before its current row (strictly before when the run is awaiting), and refuses a running run.
Worktree-Teardown is reachable only once the child run is done.

A paused run stays held until "lym batten run <slug>" resumes it: the dobby
gives it no pass, even when its work already reached its parent.

The run-id positional is required in practice, even though cobra accepts
its absence: prime hosts many slug-addressed batten runs, so an omitted
run-id refuses by name rather than defaulting to "self".

Example:
  lym batten goto some-slug --to Run-Shed`,
	},
}

// Command returns the cobra command tree for the batten module.
func Command() *cobra.Command {
	return newBattenCLI().command()
}

// newBattenCLI returns a receiver whose resume runs the run-scope origin reconcile under the run-start bounds.
func newBattenCLI() *battenCLI {
	c := &battenCLI{spec: &shedverbs.Spec{}, reconcileOptions: fabricengine.RunStartReconcileOptions()}
	c.reconcile = func(slug string) (fabriclayout.OriginReport, error) {
		return reconcileRun(c.location, slug, false, c.reconcileOptions)
	}
	return c
}

// runCmd builds the run verb, without its flags.
func (c *battenCLI) runCmd() *cobra.Command {
	return &cobra.Command{
		Use:   battenRunText.Use,
		Short: battenRunText.Short,
		Long:  battenRunText.Long,
		Annotations: map[string]string{
			clihelp.AudienceAnnotation:       battenRunText.Audience,
			clihelp.RunProcessAnnotation:     clihelp.AnnotationEnabled,
			clihelp.WaitingProcessAnnotation: clihelp.AnnotationEnabled,
		},
		RunE: func(cmd *cobra.Command, _ []string) error { return c.driveRun(cmd) },
	}
}

// command builds the batten command tree over c.
func (c *battenCLI) command() *cobra.Command {
	parent := &cobra.Command{
		Use:   "batten",
		Short: "drive one task worktree's whole lifecycle as a single Shed run",
		Long: `batten drives one task worktree's whole lifecycle -- create, seed the task
worktree's own run, run it to a terminal state, and tear down -- as a single
Shed run over a per-slug status.json. "run" starts or resumes that run for a
slug; "step" drives it exactly one producer forward; "status" reports its
current state; "pause" requests a pause at the run's next producer boundary;
"goto" moves a halted run onto a named row, paused, keeping its spent budget;
"lock list" and "lock release" show and free the hub's parent locks.

"cleanup" takes no slug and, as a dry run unless given --apply, removes the
records and scratch of every done run, and the scratch of aged orphans.

"cancel" ends one slug's run for good, whatever its state: it ends the run's
processes and strands, leaves its board claim draft and keeps its record with the cancel's
finish, and with --remove also removes its pair and task branches and deletes its record.

Every verb runs from the hub's prime worktree and from any beam: they refuse when
invoked from a task worktree that is not a beam, from the pair's fabric sibling, or
from ` + fabriclayout.BoltDirName + `.

Example:
  lym batten run some-slug
  lym batten step some-slug
  lym batten status some-slug
  lym batten pause some-slug
  lym batten goto some-slug --to Run-Shed
  lym batten lock list
  lym batten cleanup --apply
  lym batten cancel some-slug --remove`,
		// RunE is set so that bare "lym batten" lists its subcommands.
		// It also makes "lym batten bogus" emit a JSON error envelope instead of falling through to cobra's plain-text help.
		RunE:              clihelp.GroupRunE,
		PersistentPreRunE: c.resolvePersistentPreRun,
	}

	runVerb := c.runCmd()
	verbs := shedverbs.Verbs(battenVerbTexts, c.spec)
	stepVerb, statusVerb, pauseVerb, gotoVerb := verbs[0], verbs[1], verbs[2], verbs[3]
	// MaximumNArgs(1), not ExactArgs(1), so that "lym batten run" with no argument is no arity error.
	// The omitted run-id then becomes a "self" address, which the verb refuses by name.
	// That refusal reads more clearly than cobra's count error.
	runVerb.Args = cobra.MaximumNArgs(1)
	stepVerb.Args = cobra.MaximumNArgs(1)
	statusVerb.Args = cobra.MaximumNArgs(1)
	pauseVerb.Args = cobra.MaximumNArgs(1)
	gotoVerb.Args = cobra.MaximumNArgs(1)

	// --driver names the process the operator typed; batten has no bootstrap verb, so "llm" is refused there.
	// --child-driver names the driver the task worktree's own bootstrap will honour.
	// That is a fact about the worktree's recipe, not batten's, so both "go" and "llm" are accepted.
	runVerb.Flags().StringVar(&c.driverFlag, "driver", shedrun.DriverGo, "the run's own driver (batten has no bootstrap verb, so \"llm\" is refused)")
	runVerb.Flags().StringVar(&c.childDriverFlag, "child-driver", "", "the driver the task worktree's own inner run uses; unset, "+childDriverFallback())
	runVerb.Flags().BoolVar(&c.continuePass, "continue-pass", false, "run the continue pass dobby schedules into a run it already drives: skip the origin reconcile, the Open-Window re-run and the pause refusal, and refuse a run that is not one dobby may continue")
	runVerb.Flags().BoolVar(&c.noReopen, "no-reopen", false, "skip the Open-Window re-run of a resumed run")
	_ = runVerb.Flags().MarkHidden("continue-pass")
	_ = runVerb.Flags().MarkHidden("no-reopen")
	runVerb.Flags().BoolVar(&c.resumeParked, shedrun.ResumeParkedFlag, false, "run the dobby's resume pass of a parked run: set the park aside, pass the flag to the child's start, and refuse a run the parent's dobby does not drive")
	_ = runVerb.Flags().MarkHidden(shedrun.ResumeParkedFlag)
	stepVerb.Flags().StringVar(&c.driverFlag, "driver", shedrun.DriverGo, "the run's own driver (batten has no bootstrap verb, so \"llm\" is refused)")
	stepVerb.Flags().StringVar(&c.childDriverFlag, "child-driver", "", "the driver the task worktree's own inner run uses; unset, "+childDriverFallback())
	stepVerb.Flags().BoolVar(&c.resumeParked, shedrun.ResumeParkedFlag, false, "run one step of the dobby's resume pass of a parked run, as run's flag does for the whole pass")
	_ = stepVerb.Flags().MarkHidden(shedrun.ResumeParkedFlag)

	parent.AddCommand(runVerb, stepVerb, statusVerb, pauseVerb, gotoVerb, lockCommand(), c.cleanupCmd(), c.cancelCmd(), c.overviewCmd())

	return parent
}

// resolvePersistentPreRun arms the command's run from the working directory and the command's own arguments.
// It arms nothing for the batten group command, whose bare listing and unknown-subcommand error need no git repository.
// It arms nothing for `cleanup`, `cancel`, `overview` or the lock group either.
func (c *battenCLI) resolvePersistentPreRun(cmd *cobra.Command, args []string) error {
	if cmd.Name() == "batten" || cmd.Name() == "cleanup" || cmd.Name() == "cancel" || cmd.Name() == "overview" || inLockGroup(cmd) {
		return nil
	}

	ctx := cmd.Context()
	out := cmd.OutOrStdout()

	// Recorded here because arm never sees the *cobra.Command.
	// Changed reports false for a flag the command does not declare, so status and pause are unaffected.
	c.driverFlagSet = cmd.Flags().Changed("driver")
	c.childDriverFlagSet = cmd.Flags().Changed("child-driver")

	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		output.Err(out, err.Error())
		clihelp.Abort(ctx, 1)
		return nil
	}

	armed, err := c.arm(cwd, cmd.Name(), args)
	if err != nil {
		// arm's own lymcwd.Resolve error is already self-describing (it is `lymcwd.ErrNotAGitRepo`),
		// and its non-prime refusal already names both worktrees.
		// Both pass through bare rather than doubling text on top of them.
		output.Err(out, err.Error())
		code := 1
		if cmd.Name() == "run" {
			code = passExitCode(err)
		}
		clihelp.Abort(ctx, code)
		return nil
	}
	*c.spec = armed
	return nil
}

// startFirstPass runs the pre-checks of a plain run and starts `lym batten run <slug>` detached.
// The pass runs in the prime's anchor directory.
// It makes sure the parent worktree's dobby is live.
// Seeding a fresh status stays inside the started pass.
// The envelope names the started pass's pid and the parent worktree whose dobby drives the run.
// A failure to start that dobby is only a warning on the envelope.
func (c *battenCLI) startFirstPass(cmd *cobra.Command) error {
	ctx := cmd.Context()
	out := cmd.OutOrStdout()

	if err := c.refuseByAct(); err != nil {
		clihelp.SetExit(ctx, output.Err(out, err.Error()))
		return nil
	}
	if _, err := c.checkRunStatus(); err != nil {
		clihelp.SetExit(ctx, output.Err(out, err.Error()))
		return nil
	}
	if err := c.preflightRunOwner(); err != nil {
		clihelp.SetExit(ctx, output.Err(out, err.Error()))
		return nil
	}

	passArgs := []string{"batten", "run", c.slug}
	if c.driverFlagSet {
		passArgs = append(passArgs, "--driver", c.driverFlag)
	}
	if c.childDriverFlagSet {
		passArgs = append(passArgs, "--child-driver", c.childDriverFlag)
	}
	spawnPass := c.passSpawn
	if spawnPass == nil {
		spawnPass = spawnDetachedPass
	}
	pid, err := spawnPass(c.location.AnchorPath(), passArgs)
	if err != nil {
		clihelp.SetExit(ctx, output.Err(out, fmt.Sprintf("battencli: could not start the first pass of %q: %v; way forward: run `lym batten run %s` in a terminal instead", c.slug, err, c.slug)))
		return nil
	}

	fields := map[string]any{"pid": pid}
	if parent, err := parentWorktree(c.location, c.slug); err == nil {
		fields["parent_worktree"] = parent
	}
	if err := c.ensureDobby(); err != nil {
		logger.Warn("battencli: the first pass is started but its parent's dobby is not", "slug", c.slug, "error", err.Error())
		fields["warning"] = err.Error()
	}
	clihelp.SetExit(ctx, output.Ok(out, fields))
	return nil
}

// spawnDetachedPass starts `<lym> args...` as a detached process in its own process group.
// It sets dir as the child's working directory and returns its pid.
// The child's output is discarded, and the child is reaped in the background while this process lives.
// In a test binary it starts nothing, since forking the running binary there would re-run the test suite.
func spawnDetachedPass(dir string, args []string) (int, error) {
	if testing.Testing() {
		return 0, errors.New("battencli: pass not spawned under test")
	}
	executable, err := selfexec.LymBinary()
	if err != nil {
		return 0, fmt.Errorf("locate the lym executable: %w", err)
	}
	cmd := exec.Command(executable, args...)
	cmd.Dir = dir
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		logger.Warn("battencli: spawn pass failed", "exe", executable, "args", args, "dir", dir, "error", err)
		return 0, err
	}
	logger.Info("battencli: spawned pass", "exe", executable, "args", args, "dir", dir, "pid", cmd.Process.Pid)
	proc.Reap(cmd)
	return cmd.Process.Pid, nil
}

// parentWorktree returns the name of the worktree slug's run is the child of:
// the beam slug's pair was forked from, or the prime's name for a run with none.
func parentWorktree(prime *lymcwd.Location, slug string) (string, error) {
	parent, err := hubgeom.ParentOf(prime, slug)
	if err != nil {
		return "", err
	}
	if parent == "" {
		return prime.WorktreeName, nil
	}
	return parent, nil
}

// driverWorktree returns the name of the worktree whose dobby drives slug's run, the prime's name for the prime.
// It is the parent worktree, or for a run under a root-driven beam the worktree above that beam.
func driverWorktree(prime *lymcwd.Location, slug string) (string, error) {
	driver, err := hubgeom.DriverOf(prime, slug)
	if err != nil {
		return "", err
	}
	if driver == "" {
		return prime.WorktreeName, nil
	}
	return driver, nil
}

// ensureParentDobby makes sure the dobby that drives slug's run is running, so the run is driven on.
// That dobby is the parent worktree's, or for a run under a root-driven beam the dobby of the worktree above that beam.
// A dobby that is down is brought up with its orch, never alone, so its notices have a reader.
// Nothing is started while another machine owns the parent worktree, or while the parent beam's landing hold stands.
// ownerElsewhere must return the other machine that owns the worktree parent, or an empty string when none does.
// live must report whether the dobby of the given geometry runs,
// and start must bring up the worktree driver, its dobby with its orch.
func ensureParentDobby(prime *lymcwd.Location, slug string, ownerElsewhere func(parent string) (string, error), landingHeld func(parent string) (bool, error), live func(dobbyengine.Geometry) (bool, error), start func(driver string) error) error {
	parent, err := parentWorktree(prime, slug)
	if err != nil {
		return fmt.Errorf("battencli: resolve the parent worktree of %q: %w; way forward: fix the cause, then run `lym batten run %s` again", slug, err, slug)
	}
	driver, err := driverWorktree(prime, slug)
	if err != nil {
		return fmt.Errorf("battencli: resolve the worktree whose dobby drives %q: %w; way forward: fix the cause, then run `lym batten run %s` again", slug, err, slug)
	}
	startWay := "run `lym beam start " + driver + "` to start it"
	adopt := "lym adopt " + driver
	if driver == prime.WorktreeName {
		startWay = "run `lym beam start root` to start it"
		adopt = "lym adopt root"
	}
	owner, err := ownerElsewhere(parent)
	if err != nil {
		return fmt.Errorf("battencli: read the owner of the worktree %q: %w; way forward: %s", parent, err, startWay)
	}
	if owner != "" {
		return fmt.Errorf("battencli: machine %q owns the worktree %q whose dobby drives %q, so no dobby is started here and the run stays undriven; way forward: run `%s` from this machine's prime", owner, driver, slug, adopt)
	}
	held, err := landingHeld(parent)
	if err != nil {
		return fmt.Errorf("battencli: read whether the landing hold of %q stands: %w; way forward: %s", parent, err, startWay)
	}
	if held {
		return fmt.Errorf("battencli: the landing hold of %q stands, so no dobby is started and the run stays undriven; way forward: read the landing with `lym batten status %s`", parent, parent)
	}
	geometry, err := hubgeom.DobbyGeometry(prime, driver)
	if err != nil {
		return fmt.Errorf("battencli: %w; way forward: %s", err, startWay)
	}
	running, err := live(geometry)
	if err != nil {
		return fmt.Errorf("battencli: read whether the dobby of %q is live: %w; way forward: %s", driver, err, startWay)
	}
	if running {
		return nil
	}
	if err := start(driver); err != nil {
		return fmt.Errorf("battencli: start the dobby and orch of %q: %w; way forward: %s", driver, err, startWay)
	}
	return nil
}

// ensureDobby makes sure the dobby that drives the slug's run is running.
func (c *battenCLI) ensureDobby() error {
	ownerElsewhere := c.parentOwner
	if ownerElsewhere == nil {
		ownerElsewhere = c.otherMachineOwning
	}
	landingHeld := c.landingHeld
	if landingHeld == nil {
		landingHeld = func(parent string) (bool, error) { return hubgeom.LandingHeld(c.location, parent) }
	}
	live := c.dobbyLive
	if live == nil {
		live = dobbyengine.Live
	}
	start := c.pairStart
	if start == nil {
		start = func(driver string) error { return orchcli.BeamUpWorktree(c.location, driver) }
	}
	return ensureParentDobby(c.location, c.slug, ownerElsewhere, landingHeld, live, start)
}

// otherMachineOwning returns the local board's owner of the parent worktree when another machine owns it.
// It returns an empty string otherwise.
// The prime is read from the prime owner, and any other worktree from its effective owner.
// With a nil `owner.Machine` seam, every worktree reads as owned by no other machine.
func (c *battenCLI) otherMachineOwning(parent string) (string, error) {
	if c.owner.Machine == nil {
		return "", nil
	}
	identity, err := c.thisIdentity()
	if err != nil {
		return "", err
	}
	owners, err := c.owner.Read()
	if err != nil {
		return "", err
	}
	slug := parent
	if parent == c.location.WorktreeName {
		slug = ""
	}
	ownership, err := owners.OwnershipOf(slug, identity, c.owner.ParentOf)
	if err != nil || !ownership.Elsewhere {
		return "", err
	}
	return ownership.Owner, nil
}

// FirstPassOptions carries what a first pass records into the run it starts.
type FirstPassOptions struct {
	// Anchor is the directory the run's pair is anchored at, relative to the repository root.
	// A first pass records it as the seed's anchor param, so it rides in the run record and a resume keeps it;
	// empty records none.
	Anchor string
}

// StartFirstPass starts `lym batten run <slug>` as a detached first pass against the prime worktree at location.
// It returns the envelope the start prints, decoded into a map.
// The pass is then driven on by its parent worktree's dobby.
// The envelope's ok is false for a refused start, and its error then names the way forward.
func StartFirstPass(location *lymcwd.Location, slug string, opts FirstPassOptions) (map[string]any, error) {
	c := newBattenCLI()
	c.firstPassAnchor = opts.Anchor
	armed, err := c.armAt(location, slug, true, "run")
	if err != nil {
		return nil, err
	}
	*c.spec = armed

	cmd := &cobra.Command{Use: "run", RunE: func(cmd *cobra.Command, args []string) error { return c.startFirstPass(cmd) }}
	var out bytes.Buffer
	clihelp.Execute(cmd, &out, []string{})
	var envelope map[string]any
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		return nil, fmt.Errorf("battencli: the first pass of %q printed no envelope: %q: %w", slug, out.String(), err)
	}
	return envelope, nil
}
