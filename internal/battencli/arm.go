// arm.go arms a batten run's verbs: it resolves the run's location and run-id, seeds the run and wires its engine stack.
// It also holds the hooks that run before a run or a step and that fill the status answer.

package battencli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedtransient"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/state"
)

// resolveBattenRunID returns the run-id a verb addresses: args[0] when present, shedrun.SelfRunID otherwise.
// It also reports whether the operator supplied the argument, which tells an omitted argument from an explicit "self".
func resolveBattenRunID(args []string) (runID string, explicit bool) {
	if len(args) > 0 {
		return args[0], true
	}
	return shedrun.SelfRunID, false
}

// refuseSelfAddress refuses a self address before the auto-seed gate runs.
// Prime hosts many slug-addressed batten runs, so "self" has no run of its own to name there.
//
// An omitted argument is refused as a missing slug.
// Without it, a bare "lym batten run" would take the self default and write prime a seed with an empty params.slug.
// A typed "self" collides with shedrun.SelfRunID; shedrun.IsReserved catches it here.
// IsReserved checks only run-ids derived from a Board slug, so it does not catch an omitted argument.
func refuseSelfAddress(runID string, explicit bool) error {
	if !explicit {
		return fmt.Errorf(
			"battencli: no slug given; batten addresses a task worktree by slug, and prime has no run of its own to default to -- pass the slug: \"lym batten run <slug>\"",
		)
	}
	if shedrun.IsReserved(runID) {
		return fmt.Errorf("battencli: slug %q is reserved for addressing prime's own run and cannot name a task", runID)
	}
	return nil
}

// battenAutoSeedVerbs reports whether verb seeds a fresh run when no seed exists at the addressed run-id.
// Read-only verbs must not create a run as a side effect of being asked a question.
func battenAutoSeedVerbs(verb string) bool {
	switch verb {
	case "run", "step":
		return true
	default:
		return false
	}
}

// battenDriver returns flagVal, or shedrun.DriverGo when flagVal is empty.
// Batten has no bootstrap verb, so go is its only drivable default.
func battenDriver(flagVal string) string {
	if flagVal == "" {
		return shedrun.DriverGo
	}
	return flagVal
}

// refuseAdoptedSeed refuses a seed at runID that does not describe the run the operator asked batten to drive.
// A found seed is authoritative and never overwritten here; a disagreement is refused, not silently adopted.
//
// A seed with another recipe would leave one run directory driven by two recipes, depending on the verb typed.
// A driver the operator typed cannot take effect on a seeded run, so it is refused rather than dropped.
// A driver left at its cobra default carries no intent to contradict, so it is ignored.
// A typed --child-driver is refused against a seed that records a different child driver or none.
// An untyped one passes a seed that records none: the child then takes its recipe's driver_kind, then shed.driver_kind.
func refuseAdoptedSeed(seed shedrun.Seed, runID string, driverFlag string, driverSet bool, childDriverFlag string, childDriverSet bool) error {
	if seed.Recipe != shedrun.RecipeBatten {
		return fmt.Errorf(
			"battencli: run %q is already seeded with recipe %q, not %q; batten refuses to drive it -- drive it with \"lym shed run %s\", or delete its seed to re-seed it as a batten run",
			runID, seed.Recipe, shedrun.RecipeBatten, runID,
		)
	}
	if driverSet && driverFlag != seed.Driver {
		return fmt.Errorf(
			"battencli: run %q is already seeded with driver %q; --driver %q cannot change a seeded run's recorded driver",
			runID, seed.Driver, driverFlag,
		)
	}
	if childDriverSet {
		recorded, has := childDriverOf(seed)
		if !has {
			return fmt.Errorf(
				"battencli: run %q is already seeded with no child driver; --child-driver %q cannot be recorded on a seeded run -- delete the run's seed to re-seed it with the flag, or drop the flag to take %s",
				runID, childDriverFlag, childDriverFallback(),
			)
		}
		if childDriverFlag != recorded {
			return fmt.Errorf(
				"battencli: run %q is already seeded with child driver %q; --child-driver %q cannot change a seeded run's recorded child driver",
				runID, recorded, childDriverFlag,
			)
		}
	}
	return nil
}

// childDriverOf reports the child driver the seed records and whether it records one.
// An absent or empty params.child_driver records none.
func childDriverOf(seed shedrun.Seed) (driver string, recorded bool) {
	if driver, ok := seed.Params["child_driver"]; ok && driver != "" {
		return driver, true
	}
	return "", false
}

// childDriverFrom returns the driver of a child run.
// It is the child_driver the prime seed records when it records one.
// Otherwise it returns the result of resolveKind, error included.
func childDriverFrom(seed shedrun.Seed, found bool, resolveKind func() (string, error)) (string, error) {
	if found {
		if driver, recorded := childDriverOf(seed); recorded {
			return driver, nil
		}
	}
	return resolveKind()
}

// childDriverKind resolves the driver of a child run from the config layers under dirs.
// It reads shed.driver_kind, else llm, regardless of the child's recipe.
func childDriverKind(dirs configengine.Dirs, _ string) (string, error) {
	shed, err := sheddriver.LoadConfig(dirs)
	if err != nil {
		return "", err
	}
	return sheddriver.ResolveDriverKind(shed, sheddriver.Override{}), nil
}

// anchorParam is the seed param that holds the anchor a beam project's first pass names.
const anchorParam = "anchor"

// armSeed gates batten's auto-seed at runID for verb.
// It leaves a found seed untouched, and writes a missing seed for "run" and "step" only.
//
// A written seed carries recipe "batten", never the Board task's own type.
// A seed with that type would make "lym shed status <slug>" from prime use the wrong recipe on the wrong worktree.
//
// Its driver comes from --driver, which names batten's own process.
// Its child_driver comes from --child-driver only when it was typed.
// --child-driver names the driver that the task worktree's bootstrap honours, not batten's own;
// whether the child's recipe can run that driver is not checked here.
//
// It must run before wiring, because wiring reads the seed and a first run has none until then.
// Each successful return registers the run as batten, whether it found the seed or wrote it.
func (c *battenCLI) armSeed(location *lymcwd.Location, runID, verb string) error {
	if c.driverFlagSet {
		if err := shedrun.ValidateDriver(c.driverFlag); err != nil {
			return err
		}
		if err := refuseBattenOwnDriverLLM(c.driverFlag); err != nil {
			return err
		}
	}
	if c.childDriverFlagSet {
		if err := shedrun.ValidateDriver(c.childDriverFlag); err != nil {
			return err
		}
	}

	seed, found, err := shedrun.ReadSeed(location, runID)
	if err != nil {
		return err
	}
	if found {
		if err := refuseAdoptedSeed(seed, runID, c.driverFlag, c.driverFlagSet, c.childDriverFlag, c.childDriverFlagSet); err != nil {
			return err
		}
		c.registerSeededRun(location, runID, verb)
		return nil
	}

	if !battenAutoSeedVerbs(verb) {
		existing, listErr := shedrun.List(location)
		if listErr != nil {
			return listErr
		}
		return errors.New(shedrun.MissingSeedMessage("battencli", runID, existing, `run "lym batten run <slug>" first`))
	}

	driver := battenDriver(c.driverFlag)
	if err := shedrun.ValidateDriver(driver); err != nil {
		return err
	}
	if err := refuseBattenOwnDriverLLM(driver); err != nil {
		return err
	}

	// The run-id is the slug; no param repeats it.
	// child_driver is recorded only when the operator typed it;
	// Seed-Child resolves the rest from the child recipe's driver_kind, then shed.driver_kind.
	// anchor is recorded only by a first pass that names one, and Worktree-Create reads it back.
	var params map[string]string
	if c.childDriverFlagSet {
		params = map[string]string{"child_driver": c.childDriverFlag}
	}
	if c.firstPassAnchor != "" {
		if params == nil {
			params = map[string]string{}
		}
		params[anchorParam] = c.firstPassAnchor
	}
	// A cancel that began while the start was pulling the board writes no seed.
	if err := c.refuseCancelMarker(); err != nil {
		return err
	}
	if err := shedrun.WriteSeed(location, runID, shedrun.Seed{
		Recipe: shedrun.RecipeBatten,
		Driver: driver,
		Params: params,
	}); err != nil {
		return err
	}
	c.registerSeededRun(location, runID, verb)
	return nil
}

// refuseBattenOwnDriverLLM refuses driver when it is shedrun.DriverLLM and BootstrapVerb is empty.
// Do not read the bootstrap verb from `internal/shedcli`: importing it here would create an import cycle.
func refuseBattenOwnDriverLLM(driver string) error {
	if driver != shedrun.DriverLLM || BootstrapVerb != "" {
		return nil
	}
	return fmt.Errorf("battencli: batten has no bootstrap verb, so it cannot be driven by an LLM")
}

// arm returns the Spec for verb, for the run that cwd and args address.
// The run-id is args[0] when present and counts as explicit; otherwise it is shedrun.SelfRunID and does not.
// It first reconciles the hub's config after a binary change.
func (c *battenCLI) arm(cwd string, verb string, args []string) (shedverbs.Spec, error) {
	location, err := lymcwd.Resolve(cwd)
	if err != nil {
		// The error already names the missing git repository, so it needs no wrap.
		return shedverbs.Spec{}, err
	}

	// The reconcile must precede a config load, a run's seeding and the Worktree-Create row's fork from the prime.
	hubgeom.ReconcileBeforeLoad(location)

	runID, explicit := resolveBattenRunID(args)
	return c.armAt(location, runID, explicit, verb)
}

// armAt returns the Spec for verb, for a location that is already resolved and a runID.
// It wires the receiver over the prime's location, and seeds a missing run for "run" and "step".
//
// explicit reports whether the run-id was typed rather than defaulted.
// It is true for a run-id received already resolved.
//
// The hooks in the returned Spec close over the receiver, so the caller must keep that same receiver.
func (c *battenCLI) armAt(location *lymcwd.Location, runID string, explicit bool, verb string) (shedverbs.Spec, error) {
	// Every path below lies under the prime's location, also when the run is armed from a beam.
	prime, refusalErr := ResolveBattenPrime(location)
	if refusalErr != nil {
		return shedverbs.Spec{}, refusalErr
	}

	if refusalErr := refuseSelfAddress(runID, explicit); refusalErr != nil {
		return shedverbs.Spec{}, refusalErr
	}
	if verb == "run" || verb == "step" || verb == "goto" {
		if refusalErr := refuseOwnPair(location, prime, runID, verb); refusalErr != nil {
			return shedverbs.Spec{}, refusalErr
		}
	}
	location = prime

	c.location = location
	c.slug = runID
	c.caller = agentname.CallerLabel(os.Getenv(agentname.StrandNameEnv))
	// An in-process pass's gate is set ahead of the start's board pull and owner claim, so a pause holds those calls.
	if c.inProcess != nil {
		c.gateNetworkCalls(location, runID)
	}
	if c.owner.Machine == nil {
		c.owner = hubOwnerSeams(location, c.networkContext)
	}
	if c.guard.Marker == nil {
		c.guard = hubStartGuard(location, runID)
	}
	if c.runVerdict == nil {
		c.runVerdict = hubRunVerdict(c.networkContext, location, runID, c.actAside())
	}
	if verb == "run" && c.readopt.Add == nil {
		c.readopt = hubReadoptSeams(location, c.reconcileOptions, c.networkContext)
	}
	c.preDrive = c.preDriveCheck

	// The guard's reads are local and its refusals come before the board pull, the prime claim and every write below.
	if err := c.refuseAtStart(verb); err != nil {
		return shedverbs.Spec{}, err
	}

	// A start writes its seed below, so its owner check runs first.
	// A task another machine owns leaves no seed behind and no done motif run removed.
	if err := c.claimStart(verb); err != nil {
		return shedverbs.Spec{}, err
	}

	if err := c.armSeed(location, runID, verb); err != nil {
		return shedverbs.Spec{}, err
	}

	if err := c.wire(location, runID); err != nil {
		return shedverbs.Spec{}, err
	}

	if err := c.loadRouting(); err != nil {
		return shedverbs.Spec{}, err
	}

	return c.specFor(verb), nil
}

// loadRouting projects batten's recipe routing onto c.routing, with MaxBounces taken from c.shedPaths.
// Status then reports the bounce budget the engine enforces.
// It must run after wiring, which fills c.shedPaths.
func (c *battenCLI) loadRouting() error {
	routing, err := battenrecipe.Routing()
	if err != nil {
		return err
	}

	routing.MaxBounces = c.shedPaths.MaxBounces
	c.routing = routing
	return nil
}

// specFor fills a Spec from c's already-wired fields, with no resolution, no wire call and no I/O.
func (c *battenCLI) specFor(verb string) shedverbs.Spec {
	spec := shedverbs.Spec{
		StatusPath:     c.shedPaths.StatusPath,
		LockPath:       c.shedPaths.LockPath,
		StatusLockPath: c.shedPaths.StatusLockPath,

		MissingStatusWayForward: c.shedPaths.MissingStatusWayForward,
		PauseWayForward:         c.shedPaths.PauseWayForward,
		// The status file is durable, but its lock is ephemeral.
		// A machine that never stepped the slug, such as a fresh clone, has the file but not the lock's directory.
		// Creating that directory is not a write to the run.
		// It lets the read-only verbs read a status the pair carried here, which is why the status file is durable.
		EnsureStatusLockDir: true,
		StatusLabel:         "batten",
		DecodeErrPrefix:     "battencli:",
		RunBusyMessage:      fmt.Sprintf("battencli: another batten run already holds the run lock %q", c.shedPaths.LockPath),
		// A step can still find the lock busy when a race lands after the pre-step probe releases it;
		// the refusal then carries this text, not the engine's own error.
		// StepBusyKind keeps the refusal inside the closed refusal-kind vocabulary.
		StepBusyMessage: fmt.Sprintf("battencli: another batten run already holds the run lock %q", c.shedPaths.LockPath),
		StepBusyKind:    shedverbs.KindBusy,
		AbsentStatus: shedverbs.AbsentDisposition{
			// A slug that has never run on this machine is a determined answer, not an error.
			Refuse: false,
		},
		PauseAbsentMessage: fmt.Sprintf("battencli: no status file at %s; there is nothing running to pause -- run \"lym batten run <slug>\" first", c.shedPaths.StatusPath),
		Hooks: shedverbs.Hooks{
			PreRun:       c.battenPreRun,
			PreStep:      c.battenPreStep,
			StatusExtras: c.battenStatusExtras,
			PreGoto:      c.battenPreGoto,
		},
	}

	// "run" and "step" share this construction:
	// c.wire performs no fabric-open or origin-read work that a second construction would duplicate.
	if verb == "run" || verb == "step" {
		// The pre-drive check must also run once the run lock is held.
		// That matters for a resume whose status was already present.
		spec.BuildShed = func() (*shedengine.Shed, error) {
			shed, err := battenrecipe.New(c.env, c.shedPaths)
			if err != nil {
				return nil, err
			}
			shed.LockedCheck = c.preDrive
			machineName := c.machineName
			if machineName == nil {
				machineName = machinename.Name
			}
			name, err := machineName()
			if err != nil {
				return nil, fmt.Errorf("battencli: this machine's name is unknown, so the run cannot record which machine it ran on: %w; once the name reads, re-run lym batten run %s", err, c.slug)
			}
			shed.Machine = name
			return shed, nil
		}
	}

	spec.Caller = c.caller
	// Batten carries no agent friction directory, so FrictionDir stays empty.
	if c.location != nil {
		spec.ScratchDir = shedrun.ScratchDir(c.location, c.slug)
		spec.StepsDir = shedrun.StepsDir(c.location, c.slug)
		spec.RunID = shedrun.ResolveRunID(c.location, c.slug)
	}
	spec.Routing = c.routing
	spec.Hooks.InterruptPolicyFor = battenInterruptPolicy
	spec.Hooks.ConsumeAttempt = c.battenConsumeAttempt
	if c.location != nil {
		spec.Loop = battenLoopSpec(c.location, c.slug)
		// Each row runs in a step process of its own, which must set the park aside as the pass does.
		if c.resumeParked {
			spec.Loop.ChildFlags = []string{"--" + shedrun.ResumeParkedFlag}
		}
	}

	return spec
}

// battenInterruptPolicy returns the interrupt policy for a step that ended without an envelope at row.
// Run-Shed gets InterruptPolicyReinvoke, since its wait reattaches to the child run.
// Any other row, the empty name included, gets InterruptPolicyHandback.
func battenInterruptPolicy(row string) string {
	if row == battenrecipe.NameRunShed {
		return shedverbs.InterruptPolicyReinvoke
	}
	return shedverbs.InterruptPolicyHandback
}

// ArmAt returns the Spec for verb, for a location the caller has already resolved and a runID.
func ArmAt(location *lymcwd.Location, verb string, runID string) (shedverbs.Spec, error) {
	c := &battenCLI{reconcileOptions: fabricengine.RunStartReconcileOptions()}
	return c.armAt(location, runID, true, verb)
}

// checkRunStatus reports whether the run has a status file, and refuses a done slug and a cancelled one.
// Every other known state resumes silently.
// It is a read-only pre-flight check and never seeds an absent status file.
func (c *battenCLI) checkRunStatus() (found bool, err error) {
	st, found, err := state.ReadJSON[shedengine.Status](c.shedPaths.StatusPath, c.shedPaths.StatusLockPath)
	if err != nil {
		return false, errors.New("battencli: decode status file " + c.shedPaths.StatusPath + ": " + err.Error())
	}
	if !found {
		return false, nil
	}
	switch st.State {
	case shedengine.StateDone:
		return true, doneSlugRefusal(c.location, c.slug)
	case shedengine.StateCancelled:
		return true, cancelledRunRefusal(c.slug)
	case shedengine.StateRunning, shedengine.StateBlocked, shedengine.StateAwaiting, shedengine.StateFailed, shedengine.StatePaused:
		// Each of these resumes silently from the persisted current producer, with no re-seed, no prompt and no flag.
		// StateBlocked is the everyday path, since every operator-fixable refusal lands there.
		return true, nil
	default:
		return true, fmt.Errorf("battencli: unrecognized status state %q", st.State)
	}
}

// coveredRefusal is the refusal for a run that a live pause covers.
// A pass exits with its own code on it.
type coveredRefusal struct {
	err error
}

// Error implements error by returning the wrapped refusal's text unchanged.
func (r *coveredRefusal) Error() string { return r.err.Error() }

// Unwrap returns the wrapped refusal, for errors.Is and errors.As.
func (r *coveredRefusal) Unwrap() error { return r.err }

// continueRefusal is the refusal of a continue pass for a run that dobby may not continue.
// A pass exits with its own code on this refusal, and that code means a full pass is owed.
type continueRefusal struct {
	// reason says which condition of a continue pass the run does not meet.
	reason string
	// slug is the run, for the way forward.
	slug string
}

// Error implements error; its text names the unmet condition and the full pass that settles it.
func (r *continueRefusal) Error() string {
	return fmt.Sprintf("battencli: %q is not a run a continue pass may continue: %s; way forward: run `lym batten run %s`", r.slug, r.reason, r.slug)
}

// refuseContinuePass refuses a continue pass unless dobby may continue the run.
// Batten's status must read running at Run-Shed, and the task worktree must be present.
// The dobby state record of the parent worktree must name the run as driven, with no full pass owed.
// A gone task worktree owes a full pass, whose resume re-adopts a live pair.
func (c *battenCLI) refuseContinuePass() error {
	refuse := func(reason string) error { return &continueRefusal{reason: reason, slug: c.slug} }

	status, found, err := state.ReadJSON[shedengine.Status](c.shedPaths.StatusPath, c.shedPaths.StatusLockPath)
	if err != nil {
		return errors.New("battencli: decode status file " + c.shedPaths.StatusPath + ": " + err.Error())
	}
	// Each later fact is read only while the facts read so far admit the pass.
	facts := continuePassFacts{statusFound: found, state: status.State, producer: status.CurrentProducer}
	if continuePassReason(facts) == "" && c.readopt.Gone != nil {
		gone, err := c.readopt.Gone(c.slug)
		if err != nil {
			facts.goneError = err.Error()
		}
		facts.gone = gone
	}
	if continuePassReason(facts) == "" {
		run, reason := dobbyRunOf(c.location, c.slug)
		facts.undriven, facts.fullPassOwed = reason, run.FullPassOwed
	}
	if reason := continuePassReason(facts); reason != "" {
		return refuse(reason)
	}
	return nil
}

// dobbyRunOf returns slug's entry in the dobby state record of its parent worktree.
// reason says why the parent's dobby does not drive the run, and is empty when the record names it.
// A record that is absent, or does not name the run, reads as a run that dobby does not drive.
func dobbyRunOf(prime *lymcwd.Location, slug string) (run dobbyengine.RunState, reason string) {
	parent, err := parentWorktree(prime, slug)
	if err != nil {
		return dobbyengine.RunState{}, dobbyRunReason(dobbyRunFacts{parentError: err.Error()})
	}
	geometry, err := hubgeom.DobbyGeometry(prime, parent)
	if err != nil {
		return dobbyengine.RunState{}, dobbyRunReason(dobbyRunFacts{geometryError: err.Error()})
	}
	dobbyState, _, err := dobbyengine.ReadState(geometry.StatePath)
	if err != nil {
		return dobbyengine.RunState{}, dobbyRunReason(dobbyRunFacts{stateError: err.Error()})
	}
	run, named := dobbyState.Runs[slug]
	return run, dobbyRunReason(dobbyRunFacts{named: named})
}

// UndrivenReason says why the dobby of slug's parent worktree does not drive slug's run, over the hub of prime.
// It returns "" when that dobby's state record names the run as one it drives.
func UndrivenReason(prime *lymcwd.Location, slug string) string {
	_, reason := dobbyRunOf(prime, slug)
	return reason
}

// ResumeParkedRefusal returns the refusal of a --resume-parked pass of slug's run.
// reason says why the parent's dobby does not drive that run.
// The flag is the dobby's own; the way forward is the parked run's own.
// prefix leads the text, naming the refusing module.
func ResumeParkedRefusal(prefix, slug, reason string) error {
	return fmt.Errorf("%s: --%s is the dobby's own flag for a parked run it resumes, and %q is not such a run: %s; way forward: %s",
		prefix, shedrun.ResumeParkedFlag, slug, reason, runfsm.ParkedWayForward(slug))
}

// refuseResumeParked refuses a --resume-parked pass unless the parent's dobby drives the run.
func (c *battenCLI) refuseResumeParked() error {
	if reason := UndrivenReason(c.location, c.slug); reason != "" {
		return ResumeParkedRefusal("battencli", c.slug, reason)
	}
	return nil
}

// actAside returns what batten's own verbs set aside before the act rule decides.
// They resume a shed pause themselves, so a shed state of paused never makes them wait.
// A --resume-parked pass, the dobby's resume of a parked run, sets the park aside too.
func (c *battenCLI) actAside() runfsm.Aside {
	return runfsm.Aside{ShedPause: true, Park: c.resumeParked}
}

// hubRunVerdict returns a reader of the act rule's verdict for slug's run over the hub of the prime location.
// The verdict is judged over the run's tracked records and this machine's inputs, with aside set aside.
// A code-tip wait fetches the run's records and code refs from origin under network's context and is judged again.
func hubRunVerdict(network func() context.Context, location *lymcwd.Location, slug string, aside runfsm.Aside) func() (runfsm.Verdict, error) {
	read := func() (runfsm.Records, runfsm.Inputs, error) { return pairteardown.ReadRun(location, slug) }
	fetch := func() error {
		ctx := network()
		if err := fetchRunForCatchUp(ctx, location, slug); err != nil {
			return err
		}
		if err := gitrepo.NewContext(ctx, location.WorktreePath()).Fetch(); err != nil {
			return fmt.Errorf("%w: %v", dobbyengine.ErrOriginUnreachable, err)
		}
		return nil
	}
	return func() (runfsm.Verdict, error) { return judgeAfterCodeTipFetch(read, fetch, aside) }
}

// judgeAfterCodeTipFetch judges the run read returns, with aside set aside.
// A code-tip wait is read from the refs the last fetch left, which can keep a records branch origin has deleted,
// so it calls fetch and judges a fresh read; the fetch prunes such a branch's ref.
// A failed fetch keeps the first verdict, whose refusal names the way forward.
func judgeAfterCodeTipFetch(read func() (runfsm.Records, runfsm.Inputs, error), fetch func() error, aside runfsm.Aside) (runfsm.Verdict, error) {
	judge := func() (runfsm.Verdict, error) {
		records, inputs, err := read()
		if err != nil {
			return runfsm.Verdict{}, err
		}
		_, verdict := runfsm.Judge(records, inputs, aside)
		return verdict, nil
	}
	verdict, err := judge()
	if err != nil || verdict.Reason != runfsm.ReasonCodeTip {
		return verdict, err
	}
	if err := fetch(); err != nil {
		logger.Debug("battencli: the fetch before judging a code-tip wait again failed, so the wait stands", "error", err)
		return verdict, nil
	}
	return judge()
}

// refuseByAct asks the act rule whether this run may act and returns its refusal when it may not.
// The refusal keeps the meaning of the pass's exit code:
// a covering pause is a coveredRefusal,
// and a run another machine owns is an OwnedElsewhereError carrying the rule's text.
// Any other wait is a plain error.
// A landed run that still has a batten record is refused with the done-slug refusal.
// That refusal names the steps a re-run needs.
// A receiver with no verdict seam checks nothing.
func (c *battenCLI) refuseByAct() error {
	if c.runVerdict == nil {
		return nil
	}
	rerun := fmt.Sprintf("%q", "lym batten run "+c.slug)
	verdict, err := c.runVerdict()
	if err != nil {
		return fmt.Errorf("battencli: could not read the state of %s to decide whether it may act: %w; way forward: fix the cause, then run %s again", c.slug, err, rerun)
	}
	refusal := verdict.Refusal(c.slug, rerun)
	answer := actAnswerOf(verdict, refusal != nil)
	statusFound := false
	if answer.landedTerminal {
		_, statErr := os.Stat(c.shedPaths.StatusPath)
		statusFound = statErr == nil
	}
	switch actRefusalKindOf(answer, statusFound) {
	case actRefusalNone:
		return nil
	case actRefusalOwnedElsewhere:
		return &OwnedElsewhereError{Slug: c.slug, Owner: verdict.Owner, Subject: subjectOrSlug(verdict.AdoptSubject, c.slug), text: refusal.Error()}
	case actRefusalCovered:
		return &coveredRefusal{err: refusal}
	case actRefusalDoneSlug:
		return doneSlugRefusal(c.location, c.slug)
	}
	return refusal
}

// pausedExtras returns the status keys a live pause entry covering this run's slug adds:
// paused_since (the entry's time, RFC 3339) and paused_by (its scope).
// An uncovered run, a receiver without a location and an unreadable record add nothing;
// an unreadable geometry or record logs one Warn, so a status read never fails on the record.
func (c *battenCLI) pausedExtras() map[string]any {
	if c.location == nil {
		return nil
	}
	geometry, err := hubgeom.PauseGeometry(c.location)
	if err != nil {
		logger.Warn("battencli: pause geometry unreadable, status omits paused_since", "slug", c.slug, "cause", err)
		return nil
	}
	coverage, err := pauserecord.ReadCoverage(geometry.RecordPath, c.slug, time.Now())
	if err != nil {
		logger.Warn("battencli: pause record unreadable, status omits paused_since", "slug", c.slug, "cause", err)
		return nil
	}
	if !coverage.Covered {
		return nil
	}
	return map[string]any{
		"paused_since": coverage.Entry.PausedAt.Format(time.RFC3339),
		"paused_by":    coverage.Entry.Scope,
	}
}

// battenPreRun implements the PreRun hook for batten's spec:
// it refuses a run that may not start or resume, and seeds a fresh status when the status file is absent.
//
// Under --continue-pass it admits only a run that dobby already drives, and the pass is not a resume:
// it runs no catch-up, act rule, owner pre-flight or reopening.
// Any other pass catches up its own run before the act rule answers.
// Under --resume-parked such a pass refuses a run the parent's dobby does not drive, and sets the park aside.
//
// On such a pass a found status file resumes only after the owner pre-flight lets it.
// That pre-flight reconciles the run with origin,
// except for a run still at Worktree-Create, or at Worktree-Teardown whose pair is absent.
// A fresh start runs no reconcile.
// A resume then starts the run's pushers, with or without --no-reopen.
// It also reopens the terminal window when no client is attached and the window is not closed for good,
// unless --no-reopen is set.
//
// This seed-when-absent behaviour is batten's alone and must stay out of the generic body:
// loom refuses in exactly the situation batten seeds here, because only "lym loom start" may seed loom's status file.
func (c *battenCLI) battenPreRun(ctx context.Context) error {
	if c.continuePass {
		if err := c.admitContinuePass(); err != nil {
			return err
		}
	} else {
		if c.resumeParked {
			if err := c.refuseResumeParked(); err != nil {
				return err
			}
		}
		if err := c.catchUpRun(); err != nil {
			return err
		}
		if err := c.refuseByAct(); err != nil {
			return err
		}
	}
	found, err := c.checkRunStatus()
	if err != nil {
		return err
	}
	if found {
		if c.continuePass {
			return nil
		}
		if err := c.preflightRunOwner(); err != nil {
			return err
		}
		if c.startPusher != nil {
			c.startPusher()
		}
		if c.noReopen {
			return nil
		}
		status, _, err := state.ReadJSON[shedengine.Status](c.shedPaths.StatusPath, c.shedPaths.StatusLockPath)
		if err != nil {
			return errors.New("battencli: decode status file " + c.shedPaths.StatusPath + ": " + err.Error())
		}
		return c.reopenWindow(ctx, status)
	}

	// An absent status file is a fresh start, seeded here at the entry row: the run cannot walk without a status file.
	// A concurrently seeded status is left untouched rather than overwritten.
	// The pre-drive check and the marker clear run under the status lock,
	// so a refused seeding writes no status and clears no marker.
	return c.seedFreshStatus()
}

// seedFreshStatus seeds the absent status.
// Once it seeded one, it commits the Worktree-Create running row.
// The seeding writes that row without a shed transition, so nothing else would commit it;
// a run that found its status makes no such commit.
// The commit runs after the status lock is released.
func (c *battenCLI) seedFreshStatus() error {
	seeded := false
	err := state.UpdateJSON(c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, func(cur shedengine.Status, found bool) (shedengine.Status, error) {
		next, err := c.seedAbsentStatus(cur, found)
		seeded = err == nil && !found
		return next, err
	})
	if err != nil || !seeded || c.commitStatus == nil {
		return err
	}
	if err := c.commitStatus(battenrecipe.NameWorktreeCreate, string(shedengine.StateRunning)); err != nil {
		return seedCommitFailure{err}
	}
	return nil
}

// seedCommitFailure marks a failed commit of the seeded status, so a caller can tell it from a failed seeding:
// the status is durable, and the next run resumes it.
type seedCommitFailure struct{ error }

// Unwrap returns the commit's failure.
func (e seedCommitFailure) Unwrap() error { return e.error }

// preDriveRefusal marks the refusal of the pre-drive check,
// so a caller can tell it from a failed marker clear or write.
type preDriveRefusal struct{ error }

// Unwrap returns the check's refusal.
func (e preDriveRefusal) Unwrap() error { return e.error }

// seedAbsentStatus returns a found status as it is.
// For an absent one it runs the pre-drive check, clears the run markers and returns the Worktree-Create running status.
func (c *battenCLI) seedAbsentStatus(cur shedengine.Status, found bool) (shedengine.Status, error) {
	if found {
		return cur, nil
	}
	if c.preDrive != nil {
		if err := c.preDrive(); err != nil {
			return cur, preDriveRefusal{err}
		}
	}
	if err := battenshed.ClearRunMarkers(c.env.ScratchDir); err != nil {
		return cur, err
	}
	return shedengine.Status{
		CurrentProducer: battenrecipe.NameWorktreeCreate,
		State:           shedengine.StateRunning,
		History:         []shedengine.HistoryEntry{},
	}, nil
}

// preDriveCheck refuses a run that a cancel holds or that has no seed, and writes nothing.
// A run that passed the arm-time checks before a cancel began must still be refused.
// A cancel holds its lock from before it writes its intent until it ends.
func (c *battenCLI) preDriveCheck() error {
	cancelErr := c.refuseCancelLock()
	found := false
	if cancelErr == nil {
		var err error
		if _, found, err = shedrun.ReadSeed(c.location, c.slug); err != nil {
			return err
		}
	}
	switch preDriveStopOf(cancelErr != nil, found) {
	case preDriveStopCancel:
		return cancelErr
	case preDriveStopNoSeed:
		return fmt.Errorf("battencli: %s has no seed, so its run was cancelled or never started; way forward: run %s and \"lym batten run %s\" for a fresh start", c.slug, releaseCommand(c.slug), c.slug)
	}
	return nil
}

// doneSlugRefusal returns the refusal of every start of a slug whose run has already completed.
// It names the whole abandon path, not the run directory alone:
// a torn-down pair keeps its task branch locally and on the remote.
// So deleting only the run directory leads straight into the create row's leftover-branch refusal on the re-run.
// It also names the other way forward: giving the new task a different slug.
func doneSlugRefusal(location *lymcwd.Location, slug string) error {
	return fmt.Errorf(
		"battencli: %q has already completed; to run it again, run \"lym batten cleanup --apply\" from the prime, which removes its run directory %s, and delete the task branch its torn-down pair left behind, locally and on the remote (\"lym fabric cleanup --apply --remote\" removes any orphaned sibling branch), or give the new task a different slug",
		slug, shedrun.RunDir(location, slug),
	)
}

// battenPreStep implements the PreStep hook for batten's spec.
// It probes the run lock first, then asks the act rule, then decodes the status:
// a done slug is refused, a known state other than done resumes silently, and an absent status is seeded.
// Under --resume-parked it refuses a run the parent's dobby does not drive before the act rule answers.
//
// Without this hook, stepLocked's read gate would hit an absent status and hard-error.
// shedverbs/step.go reports that as kind: "producer", the one kind the loom driver retries,
// so a fresh slug's first step would loop rather than seed.
//
// Its refusal-kind mapping stays inside the closed set of shedverbs kinds.
// The run lock already held is shedverbs.KindBusy, and so is a seeding the pre-drive check refuses:
// the run is held by a cancel or no longer seeded, and the driver leaves it to its holder.
// A status decode failure, a failed marker clear or a failed status seed is shedverbs.KindUnseeded.
// Any other pre-producer failure is shedverbs.KindBootstrap:
// the unrecognized-state default and the done-slug refusal alike.
// shedverbs.KindOwnership is not used, since it reports a seeded status that belongs to another slug.
// Batten has no such check.
// shedverbs.KindProducer is shed.Step's own to emit, never this hook's.
//
// Every returned error passes through shedtransient.Mark, the bootstrap boundary of the Transient Stop Invariant.
// Only the owner pre-flight reaches a remote,
// so the mark is inert for every other sub-step.
func (c *battenCLI) battenPreStep(ctx context.Context) (string, error) {
	kind, err := c.battenPreStepUnmarked(ctx)
	return kind, shedtransient.Mark(err)
}

// battenPreStepUnmarked runs the pre-step work and returns its refusal kind with the error.
// The error carries no transient mark.
func (c *battenCLI) battenPreStepUnmarked(ctx context.Context) (string, error) {
	refused := func(stage preStepStage, err error) (string, error) { return preStepKindOf(stage), err }

	if err := os.MkdirAll(filepath.Dir(c.shedPaths.LockPath), 0o755); err != nil {
		return refused(preStepRunLockProbe, err)
	}
	probe, runLockFree, err := lock.TryAcquireWriteLock(c.shedPaths.LockPath)
	if err != nil {
		return refused(preStepRunLockProbe, err)
	}
	if runLockFree {
		_ = probe.Release()
	} else {
		return refused(preStepRunLockHeld, fmt.Errorf("battencli: another batten run already holds the run lock %q", c.shedPaths.LockPath))
	}

	if c.resumeParked {
		if err := c.refuseResumeParked(); err != nil {
			return refused(preStepActRule, err)
		}
	}
	if err := c.refuseByAct(); err != nil {
		return refused(preStepActRule, err)
	}

	st, found, err := state.ReadJSON[shedengine.Status](c.shedPaths.StatusPath, c.shedPaths.StatusLockPath)
	if err != nil {
		return refused(preStepStatusDecode, errors.New("battencli: decode status file "+c.shedPaths.StatusPath+": "+err.Error()))
	}
	if found {
		switch st.State {
		case shedengine.StateDone:
			return refused(preStepFoundStatus, doneSlugRefusal(c.location, c.slug))
		case shedengine.StateCancelled:
			return refused(preStepFoundStatus, cancelledRunRefusal(c.slug))
		case shedengine.StateRunning, shedengine.StateBlocked, shedengine.StateAwaiting, shedengine.StateFailed, shedengine.StatePaused:
			// These states resume silently; the owner pre-flight below judges them.
		default:
			return refused(preStepFoundStatus, fmt.Errorf("battencli: unrecognized status state %q", st.State))
		}
		if err := c.ownerPreflight(true, st); err != nil {
			return refused(preStepFoundStatus, err)
		}
		return "", nil
	}

	if err := c.seedFreshStatus(); err != nil {
		var checkRefused preDriveRefusal
		if errors.As(err, &checkRefused) {
			return refused(preStepSeedRefused, checkRefused.error)
		}
		var commitFailed seedCommitFailure
		if errors.As(err, &commitFailed) {
			return refused(preStepSeedCommit, commitFailed.error)
		}
		return refused(preStepSeed, err)
	}

	return "", nil
}

// maxStatusHistoryEntries caps the history entries the status envelope carries.
// The cap keeps a long run from burying the two ends that carry the run's meaning.
const maxStatusHistoryEntries = 20

// battenStatusExtras implements the StatusExtras hook for batten's spec:
// it returns batten's own found-envelope keys and no others.
//
// History is bounded to its most recent entries, always alongside the true history_length,
// so a bounded view is never mistaken for a short one.
// A blocked run also carries the producer's own recorded stuck reason, as stuck_reason.
// It serves the Run-Shed block through the budget arm, whose persisted error is only the fixed budget literal.
// A batten run stopped before its teardown while its child tapestry run is done also carries child_done_batten_halted:
// the flag names the step that closes it.
// A run a live pause covers also carries paused_since and paused_by.
// The slug's effective owner on the local Bolt rides along as owner_machine and owned_here;
// an unreadable board adds neither.
func (c *battenCLI) battenStatusExtras(st shedengine.Status) (map[string]any, error) {
	history, truncated := recentHistory(st.History)
	extras := map[string]any{
		"found":             true,
		"status_path":       c.shedPaths.StatusPath,
		"history":           history,
		"history_truncated": truncated,
	}
	scratchDir := BattenDir(c.location, c.slug)
	if st.State == shedengine.StateBlocked {
		if reason, found := readStuckReason(scratchDir, st.CurrentProducer); found {
			extras["stuck_reason"] = reason
		}
	}
	// Reported in every state: the operator usually asks after the run has finished;
	// the asking process is usually not the one that observed the shutdown.
	if session, found := readAbandonedSession(scratchDir); found {
		extras["abandonedSession"] = session
	}
	child, childFound := c.readChildStatus()
	if flag, flagged := haltedOverDoneChild(c.slug, st, child, childFound); flagged {
		extras[childDoneFlagKey] = flag
	}
	for key, value := range c.pausedExtras() {
		extras[key] = value
	}
	for key, value := range c.ownerExtras() {
		extras[key] = value
	}
	return extras, nil
}

// childDoneFlagKey is the status envelope key that flags a batten run stopped before its teardown:
// its child tapestry run is done.
const childDoneFlagKey = "child_done_batten_halted"

// haltedOverDoneChild returns the flag text and true when batten's own state st is failed, blocked or paused.
// It also requires that the child tapestry run status was found and is done.
// The flag names the batten run that closes the pair:
// resuming batten at the row it halted at lands the run through Land before Worktree-Teardown tears the pair down.
func haltedOverDoneChild(slug string, st, child shedengine.Status, childFound bool) (string, bool) {
	switch st.State {
	case shedengine.StateFailed, shedengine.StateBlocked, shedengine.StatePaused:
	default:
		return "", false
	}
	if !childFound || child.State != shedengine.StateDone {
		return "", false
	}
	return fmt.Sprintf("batten is %s while its child tapestry run is done; run \"lym batten run %s\" from the prime, which resumes batten at the row it halted at and lands the run through Land before Worktree-Teardown tears the pair down", st.State, slug), true
}

// readChildStatus returns the task worktree's own tapestry run status.
// Every failure to read it, an absent pair or status file included, answers found false;
// failing to read the child must never change batten's own status answer.
func (c *battenCLI) readChildStatus() (shedengine.Status, bool) {
	task, err := taskWorktreeLocation(c.location, c.slug)
	if err != nil {
		return shedengine.Status{}, false
	}
	child, found, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(task, shedrun.SelfRunID), shedrun.StatusLock(task, shedrun.SelfRunID))
	if err != nil || !found {
		return shedengine.Status{}, false
	}
	return child, true
}

// readAbandonedSession returns the session recorded under scratchDir as abandoned at a teardown's shutdown.
// It reports found == false when there is none.
// The record outlives the process that observed the shutdown, so a later read sees the same fact.
func readAbandonedSession(scratchDir string) (string, bool) {
	if scratchDir == "" {
		return "", false
	}
	data, err := os.ReadFile(battenshed.AbandonedSessionFile(scratchDir))
	if err != nil {
		return "", false
	}
	session := strings.TrimSpace(string(data))
	if session == "" {
		return "", false
	}
	return session, true
}

// recentHistory returns the most recent `maxStatusHistoryEntries` entries of history.
// It reports whether anything was dropped.
// A nil or short history is returned as-is with truncated == false.
func recentHistory(history []shedengine.HistoryEntry) (recent []shedengine.HistoryEntry, truncated bool) {
	if len(history) <= maxStatusHistoryEntries {
		return history, false
	}
	return history[len(history)-maxStatusHistoryEntries:], true
}

// readStuckReason returns the one-line stuck reason recorded for producer under scratchDir.
// It reports found == false when there is none.
// A missing or unreadable file is not reported:
// failing to find why something is stuck must never change the answer to whether it is stuck.
func readStuckReason(scratchDir, producer string) (string, bool) {
	if scratchDir == "" || producer == "" {
		return "", false
	}
	data, err := os.ReadFile(battenshed.StuckReasonFile(scratchDir, producer))
	if err != nil {
		return "", false
	}
	reason := strings.TrimSpace(string(data))
	if reason == "" {
		return "", false
	}
	return reason, true
}
