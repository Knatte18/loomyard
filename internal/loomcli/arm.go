// arm.go holds loomcli's run arming, which returns the shedverbs.Spec a verb runs with.
// ArmAt takes an already-resolved Location and run-id, and the lym shed path enters through it.
// The shed path leaves the --parent value empty, so it writes no provenance record.

package loomcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/arbiterstop"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/friction"
	"github.com/Knatte18/loomyard/internal/frictionengine"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedtransient"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"gopkg.in/yaml.v3"
)

// genericShedVerb reports whether verb is one of the generic subcommands that shedverbs.Verbs returns:
// run, step, status, pause and goto.
// Loom's own hand-written verbs (start, validate-discussion, validate-plan and validate-description) are not generic.
// They never reach the seed-presence check in resolveRunID.
func genericShedVerb(verb string) bool {
	switch verb {
	case "run", "step", "status", "pause", "goto":
		return true
	default:
		return false
	}
}

// resolveRunID records on c the run-id the verb addresses: args[0] when present, shedrun.SelfRunID otherwise.
// It records the run-id for every verb, not only the generic ones.
// The wiring then builds every shedrun path from c.runID rather than from shedrun.SelfRunID.
//
// For the generic verbs alone (genericShedVerb), it also refuses when no seed exists at that run-id.
// shedrun.ReadSeed reports not found from seed.json's absence alone.
// A status file with no seed beside it therefore takes the same refusal.
// "lym loom start" is not a generic verb, so it never reaches this refusal.
// It is the verb that bootstraps the seed the generic verbs need.
//
// It does no I/O beyond shedrun.ReadSeed and shedrun.List.
// Both are filesystem reads under location.AnchorPath() and spawn no git process.
// So a test can drive it with a hand-built *lymcwd.Location and no git repository.
func (c *loomCLI) resolveRunID(location *lymcwd.Location, verb string, args []string) error {
	runID := shedrun.SelfRunID
	// insert-card's and remove-card's first positional is a card position.
	if len(args) > 0 && verb != "insert-card" && verb != "remove-card" {
		runID = args[0]
	}
	c.runID = runID

	if !genericShedVerb(verb) {
		return nil
	}

	_, found, err := shedrun.ReadSeed(location, runID)
	if err != nil {
		return err
	}
	if found {
		return nil
	}

	existing, err := shedrun.List(location)
	if err != nil {
		return err
	}
	// A driverless seed gives status, pause and goto nothing to act on.
	// The bootstrap's seed-agreement check reads and writes only the self seed.
	// So only run and step on the self run-id get the seed-without-driver remedy.
	remedy := `run "lym loom start" first to bootstrap this task`
	if (verb == "run" || verb == "step") && runID == shedrun.SelfRunID {
		remedy = `run "lym loom start" first to bootstrap this task, or seed it without a driver with "lym shed seed self --recipe tapestry --driver go --param ` + loomshed.SeedParentParam + `=<parent-branch>" (<parent-branch> is the pair's recorded parent branch) and then run "lym loom step"`
	}
	// Rendered through shedrun.MissingSeedMessage, the renderer every seed refusal shares.
	// This refusal therefore words identically to the others.
	// KindlessRefusal keeps it kind-less on step too:
	// resolvePersistentPreRun reports it through shedverbs.ReportArmError.
	return shedverbs.KindlessRefusal{Err: errors.New(shedrun.MissingSeedMessage("loom", runID, existing, remedy))}
}

// resolveRecipe records on c the recipe the addressed run's seed names.
// When the run has no seed yet, the recipe is shedrun.RecipeTapestry.
// It runs once, right after the run-id is resolved.
// Every verb, the lightweight ones included, therefore reads the same recipe.
// Only the seed's recipe is read here; the driver choice stays with the verb that selects the driving surface.
func (c *loomCLI) resolveRecipe(location *lymcwd.Location) error {
	seed, found, err := shedrun.ReadSeed(location, c.runID)
	if err != nil {
		return err
	}
	c.recipe = resolveSeedRecipe(seed, found)

	return nil
}

// recipeService says how `lym loom` stands to a recipe name.
type recipeService int

const (
	// recipeServed marks a recipe `lym loom` serves: one declaring the loom contract.
	recipeServed recipeService = iota
	// recipeNotLoom marks an embedded recipe `lym loom` does not serve.
	recipeNotLoom
	// recipeUnknown marks a name that selects no embedded recipe.
	recipeUnknown
)

// serviceOfRecipe reports how `lym loom` stands to recipe, an empty name reading as tapestry.
func serviceOfRecipe(recipe string) recipeService {
	served, err := loomrecipe.IsLoom(recipe)
	switch {
	case err != nil:
		return recipeUnknown
	case !served:
		return recipeNotLoom
	default:
		return recipeServed
	}
}

// reseedWayForward is the way forward of a seed that records a recipe name no embedded recipe carries.
const reseedWayForward = `remove the run's seed.json and seed the run again with "lym loom start" or "lym shed seed <run-id> --recipe <recipe>"`

// shedVerbsWayForward is the way forward of a run of an embedded recipe `lym loom` does not serve.
const shedVerbsWayForward = `drive the run with the lym shed verbs, "lym shed status <run-id>", "lym shed step <run-id>" and "lym shed goto <run-id>"`

// refuseUnservedRecipe refuses a run whose recipe `lym loom` does not serve, and answers nil for one it does.
// It names the lym shed verbs for an embedded recipe that loom does not serve.
// It names the re-seed for a name that selects no embedded recipe.
func refuseUnservedRecipe(recipe string) error {
	switch serviceOfRecipe(recipe) {
	case recipeNotLoom:
		return fmt.Errorf("loom: run recipe %q is not a loom recipe, and lym loom serves loom runs only; way forward: %s", recipe, shedVerbsWayForward)
	case recipeUnknown:
		return fmt.Errorf("loom: run recipe %q names no recipe this lym knows; way forward: %s", recipe, reseedWayForward)
	default:
		return nil
	}
}

// planVerbs are the `lym loom` verbs that act on the run's plan.
var planVerbs = []string{"validate-plan", "insert-card", "remove-card", "restore-renumber"}

// verbRowEngines maps each verb that needs a recipe row to the engine of that row:
// every plan verb to Plan-Write, validate-parts to Parts-Write and join-parts to Parts-Plan-Write.
var verbRowEngines = func() map[string]string {
	engines := map[string]string{"validate-parts": partsWriteEngine, "join-parts": partsPlanWriteEngine}
	for _, verb := range planVerbs {
		engines[verb] = planWriteEngine
	}

	return engines
}()

// refuseVerbOffRecipe refuses a verb whose row the run's recipe lacks, and answers nil for every verb that needs none.
// A plan verb on a recipe with no Plan-Write row has no plan.
// validate-parts on a recipe with no Parts-Write row has no parts file.
// join-parts on a recipe with no Parts-Plan-Write row has no parts to join.
func refuseVerbOffRecipe(verb, recipe string) error {
	engine, needsRow := verbRowEngines[verb]
	if !needsRow {
		return nil
	}
	hasRow, err := loomrecipe.HasEngine(recipe, engine)
	if err != nil {
		return err
	}
	if hasRow {
		return nil
	}
	switch engine {
	case partsWriteEngine:
		return fmt.Errorf("loom: %s does not apply to this run, whose %q recipe has no Parts-Write row and so writes no parts file; way forward: none is needed, since there is nothing to check, and a run with a plan checks it with \"lym loom validate-plan\"", verb, recipe)
	case partsPlanWriteEngine:
		return fmt.Errorf("loom: %s does not apply to this run, whose %q recipe has no Parts-Plan-Write row and so no parts to join; way forward: none is needed, and a run with a plan edits it with \"lym loom insert-card\" and \"lym loom remove-card\"", verb, recipe)
	}

	return fmt.Errorf("loom: %s does not apply to this run, whose %q recipe has no Plan-Write row and so no plan; way forward: none is needed, since the run's scope is its decision record, which \"lym loom validate-discussion\" checks", verb, recipe)
}

// arm is the entry point of loom's own subtree:
// the `lym loom` pre-run reaches it for every verb it arms, so cwd is resolved once per invocation.
// It resolves cwd into a *lymcwd.Location and hands it, with the raw positional args, to armAt.
// A verb that acts on the worktree's files also accepts a cwd below the anchor or in the records sibling.
// It keeps cwd as the caller's directory, so a relative path it is given names a file from where the caller stands.
func (c *loomCLI) arm(cwd string, verb string, args []string) (shedverbs.Spec, error) {
	return c.armServing(cwd, verb, args, true)
}

// armServing is arm with the loom-only recipe refusals on or off.
// A caller that arms the engine stack for a run of any recipe passes servesLoomOnly false.
func (c *loomCLI) armServing(cwd string, verb string, args []string, servesLoomOnly bool) (shedverbs.Spec, error) {
	location, err := cwdResolver(verb)(cwd)
	if err != nil {
		// lymcwd's resolve errors are already self-describing, the "not a git repository" sentinel among them;
		// pass them through bare rather than doubling that same text on top of them.
		return shedverbs.Spec{}, err
	}
	// Recorded before armAt so a refusal from any later arming stage finds the location set.
	c.location = location
	c.loomPath = servesLoomOnly

	spec, err := c.armAt(location, verb, args)
	if err == nil && verbActsOnWorktreeFiles(verb) {
		c.cwd = cwd
	}
	return spec, err
}

// verbActsOnWorktreeFiles reports whether the named loom subcommand acts only on files of the worktree's code checkout.
// Such a verb runs from the anchored directory, any directory below it, or anywhere in the worktree's records sibling.
// From each it acts on the same checkout:
// a session anchored at the records sibling reaches the code it edits without changing directory.
func verbActsOnWorktreeFiles(name string) bool {
	return name == "lint-comments"
}

// verbReadsOnlyRunRecords reports whether the named loom subcommand reads only the run's records and takes no path.
// Its answer is the same from every directory of the worktree or its records sibling, so it runs from any of them.
func verbReadsOnlyRunRecords(name string) bool {
	return name == shuttleengine.OutputPathsVerb || name == validateDescriptionVerb
}

// cwdResolver returns the resolver that turns the cwd of the named loom subcommand into its worktree's location.
// A verb that acts on the code checkout's files resolves from the anchored directory, below it or the records sibling.
// A verb that reads only the run's records resolves from any directory of the worktree or its records sibling.
// Every other verb resolves from the anchored directory alone.
func cwdResolver(verb string) func(cwd string) (*lymcwd.Location, error) {
	switch {
	case verbActsOnWorktreeFiles(verb):
		return lymcwd.ResolveWithin
	case verbReadsOnlyRunRecords(verb):
		return lymcwd.ResolveInside
	default:
		return lymcwd.Resolve
	}
}

// armAt resolves and records the addressed run-id.
// It refuses a generic verb that addresses a run-id with no seed.
// It wires the receiver's engine stack:
// through wireLightweight when verb is a lightweight verb, and through the full wire otherwise.
// It returns the filled Spec.
//
// The caller passes in a location that is already resolved, so armAt performs no lymcwd.Resolve of its own.
//
// The hooks in the returned Spec close over c's fields, so c must be the value the caller holds.
//
// On the `lym loom` path (loomPath), it refuses a recipe that `lym loom` does not serve.
// It also refuses a plan verb on a recipe with no plan, right after the recipe is resolved.
//
// The seed-presence refusal runs before either wiring call has touched the filesystem,
// so a refused verb writes nothing to disk.
//
// The wiring takes location.AnchorPath() as its cwd.
// Under the strict cwd gate that equals the cwd the location was resolved from.
func (c *loomCLI) armAt(location *lymcwd.Location, verb string, args []string) (shedverbs.Spec, error) {
	c.caller = agentname.CallerLabel(os.Getenv(agentname.StrandNameEnv))
	if err := c.resolveRunID(location, verb, args); err != nil {
		return shedverbs.Spec{}, err
	}
	if err := c.resolveRecipe(location); err != nil {
		return shedverbs.Spec{}, err
	}
	// Only the `lym loom` subtree serves loom runs alone;
	// the refusals come before any wiring, so a refused verb writes nothing.
	if c.loomPath {
		if err := refuseUnservedRecipe(c.recipe); err != nil {
			return shedverbs.Spec{}, shedverbs.KindlessRefusal{Err: err}
		}
		if err := refuseVerbOffRecipe(verb, c.recipe); err != nil {
			return shedverbs.Spec{}, shedverbs.KindlessRefusal{Err: err}
		}
	}

	cwd := location.AnchorPath()
	if verbUsesLightweightWiring(verb) {
		if err := c.wireLightweight(location, cwd); err != nil {
			return shedverbs.Spec{}, err
		}
	} else if err := c.wire(location, cwd); err != nil {
		return shedverbs.Spec{}, err
	}

	if err := c.loadRouting(); err != nil {
		return shedverbs.Spec{}, err
	}

	return c.specFor(verb), nil
}

// loadRouting projects the run's recipe routing onto c.routing.
// It takes MaxBounces from c.shedPaths, so status reports the same bounce budget the engine enforces.
// It runs after wiring, which fills c.shedPaths, and it is the one place the routing can return an error.
// The spec built afterwards only copies the routing.
func (c *loomCLI) loadRouting() error {
	routing, err := c.recipeRouting()
	if err != nil {
		return err
	}

	routing.MaxBounces = c.shedPaths.MaxBounces
	c.routing = routing

	return nil
}

// recipeRouting returns the recipe-keyed routing of the run's recipe, with loom.yaml's review bounce budgets applied.
func (c *loomCLI) recipeRouting() (shedengine.Routing, error) {
	budgets, err := c.reviewBudget()
	if err != nil {
		return shedengine.Routing{}, err
	}

	return loomrecipe.Routing(c.recipe, budgets)
}

// newShed builds the shed of the run's recipe over c.env and c.shedPaths.
// The rows loom.notify_parent_on names mail the run's parent when the run reaches them,
// and a name that is no row of the recipe is refused.
// Its restore puts a detached task worktree back on its branch before any row runs.
func (c *loomCLI) newShed() (*shedengine.Shed, error) {
	shed, err := loomrecipe.New(c.recipe, c.env, c.shedPaths)
	if err != nil {
		return shed, err
	}
	shed.Restore = resumeRestore(c.location, c.runID)
	if len(c.cfg.NotifyParentOn) == 0 {
		return shed, nil
	}
	paths := rowNoticePaths{
		status:     c.shedPaths.StatusPath,
		statusLock: c.shedPaths.StatusLockPath,
		record:     shedrun.RowNoticeRecord(c.location, c.runID),
	}
	if err := watchRows(shed, c.cfg.NotifyParentOn, c.recipe, paths, c.env.NotifyParent); err != nil {
		return nil, err
	}
	return shed, nil
}

// resumeRestore returns the restore a resume of the run runID of the worktree l makes before any row.
// A clean detached task worktree with a detach marker is checked out on the marker's branch.
// A dirty one, and one with no marker, is an error naming the way forward at every row but Finalize.
// At Finalize the restore returns nil for them, and that row stops on them itself.
func resumeRestore(l *lymcwd.Location, runID string) func() error {
	return func() error {
		detach, err := fabricengine.RestoreDetached(l)
		if err != nil {
			return err
		}
		if detach.Restored {
			logger.Info("loomcli: the detached task worktree is back on its branch", "branch", detach.Branch, "from", detach.Commit)
		}
		if !detach.Detached || detach.Restored {
			return nil
		}
		status, _, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(l, runID), shedrun.StatusLock(l, runID))
		if err != nil {
			return err
		}
		if status.CurrentProducer == loomshed.NameFinalize {
			return nil
		}
		if len(detach.Dirty) > 0 {
			return fmt.Errorf("the task worktree is detached with uncommitted paths: %s; way forward: clean them in the task worktree, then `lym loom resume`", strings.Join(detach.Dirty, ", "))
		}
		return fmt.Errorf("the task worktree is detached at %s with no detach marker; way forward: check the task branch out in the task worktree, then `lym loom resume`", detach.Commit)
	}
}

// The engine names of the recipe rows loomcli's wiring keys on, and the tree-scope verify_source value.
const (
	planWriteEngine       = "PlanWrite"
	partsWriteEngine      = "PartsWrite"
	partsPlanWriteEngine  = "PartsPlanWrite"
	darnWriteEngine       = "DarnWrite"
	driftBaselineEngine   = "DriftBaseline"
	samplerSessionEngine  = "SamplerSession"
	treeScopeVerifySource = "tree_scope"
)

// recipeHasEngine reports whether some row of the named recipe runs engine.
// A recipe that selects no embedded recipe reads as the tapestry recipe, for a caller that has no error to return.
func recipeHasEngine(recipe, engine string) bool {
	has, err := loomrecipe.HasEngine(recipe, engine)
	if err != nil {
		has, _ = loomrecipe.HasEngine(shedrun.RecipeTapestry, engine)
	}

	return has
}

// recipeIsLoom reports whether the named recipe declares the loom contract.
// A recipe that selects no embedded recipe reads as the tapestry recipe, for a caller that has no error to return.
func recipeIsLoom(recipe string) bool {
	isLoom, err := loomrecipe.IsLoom(recipe)
	if err != nil {
		isLoom, _ = loomrecipe.IsLoom(shedrun.RecipeTapestry)
	}

	return isLoom
}

// verifySource returns the verify source of the run's recipe:
// darn.yaml's for a recipe whose verify_source is tree_scope, and the hub's gate-call source otherwise.
// A pawl run sets verify_source to plan and reads no plan.
// Its Finalize therefore runs the `finalize` gate key over the merged tree.
// That run is always whole, since Finalize never narrows a beam's landing on its parent.
// A recipe that selects no embedded recipe reads as the tapestry recipe.
func (c *loomCLI) verifySource() verifySource {
	source, err := loomrecipe.VerifySource(c.recipe)
	if err == nil && source == treeScopeVerifySource {
		return darnVerifySource(c.location, recipeTrees(c.location, c.recipe))
	}

	return planVerifySource(c.location)
}

// reviewBudget returns the per-segment review bounce budgets the routing projection reports.
// The full wiring has already loaded loom.yaml, motif.yaml and arras.yaml into c.cfg.
// That holds for a recipe with a Plan-Review row.
// Once loaded, c.cfg holds a hard cap of at least 1, and the run-wide budget may be 0, so the check tests the cap.
// The lightweight wiring loads no config, so this method reads the files itself.
// An unreadable loom.yaml, motif.yaml or arras.yaml degrades to the templates' defaults with a warning;
// the lightweight verbs (status, pause) must not refuse over a config they otherwise never read.
// A hardener run's map also holds the Harden-Review budget, hardener.max_bounces.
func (c *loomCLI) reviewBudget() (map[string]int, error) {
	budgets, err := c.loomReviewBudget()
	if err != nil || !recipeHasEngine(c.recipe, hardenFixEngine) {
		return budgets, err
	}
	return withHardenBudget(budgets, c.recipe, fabricengine.ConfigDirs(c.location))
}

// loomReviewBudget returns the loom review segments' bounce budgets, read as reviewBudget describes.
func (c *loomCLI) loomReviewBudget() (map[string]int, error) {
	if c.cfg.Review.HardMaxBounces > 0 {
		return loomSegmentBudgets(c.cfg), nil
	}

	dirs := fabricengine.ConfigDirs(c.location)
	cfg, err := loomengine.LoadConfig(dirs, "loom")
	if err == nil {
		cfg, err = c.withTapestry(dirs, cfg)
	}
	if err == nil {
		return loomSegmentBudgets(cfg), nil
	}
	logger.Warn("loom: could not read loom.yaml, motif.yaml or arras.yaml for the review bounce budget; reporting the template default", "error", err)

	var template loomengine.Config
	if err := yaml.Unmarshal([]byte(loomengine.ConfigTemplate()), &template); err != nil {
		return nil, err
	}
	var motifTemplate loomengine.MotifConfig
	if err := yaml.Unmarshal([]byte(loomengine.MotifConfigTemplate()), &motifTemplate); err != nil {
		return nil, err
	}
	template.Discussion = motifTemplate.Discussion
	var tapestryTemplate loomengine.TapestryConfig
	if err := yaml.Unmarshal([]byte(loomengine.TapestryConfigTemplate()), &tapestryTemplate); err != nil {
		return nil, err
	}

	return loomSegmentBudgets(template.WithTapestry(tapestryTemplate)), nil
}

// specFor fills a Spec from c's already-wired fields, performing no resolution, no wire call, and no I/O of its own.
// Tests call it directly against a hand-populated receiver, so their leaf-command tests never spawn git.
func (c *loomCLI) specFor(verb string) shedverbs.Spec {
	spec := shedverbs.Spec{
		StatusPath:          c.shedPaths.StatusPath,
		LockPath:            c.shedPaths.LockPath,
		StatusLockPath:      c.shedPaths.StatusLockPath,
		EnsureStatusLockDir: true,

		MissingStatusWayForward: c.shedPaths.MissingStatusWayForward,
		StatusLabel:             "loom",
		DecodeErrPrefix:         "loom:",
		// Both busy messages are passthrough:
		// loom's run reports the bare ErrShedBusy sentinel text as an ordinary error envelope,
		// and step reports err.Error() verbatim alongside its own kind.
		RunBusyMessage:  "",
		StepBusyMessage: "",
		StepBusyKind:    shedverbs.KindBusy,
		AbsentStatus: shedverbs.AbsentDisposition{
			Refuse:        true,
			RefuseMessage: "loom: no status file at " + c.shedPaths.StatusPath + "; run \"lym loom start\" first to bootstrap this task",
		},
		PauseAbsentMessage: "loom: no status file at " + c.shedPaths.StatusPath + "; there is nothing running to pause -- run \"lym loom start\" first to bootstrap this task",
		// The landing halts and the decision halt go to the orch on tapestry and darn runs alike.
		// So both use the one predicate.
		HandBack: arbiterstop.HandsBack,
		Hooks: shedverbs.Hooks{
			PreRun:             c.loomPreRun,
			PostRun:            c.loomPostRun,
			PreStep:            c.loomPreStep,
			PostStep:           c.loomPostStep,
			AfterStep:          c.loomAfterStep,
			InterruptPolicyFor: loomshed.InterruptPolicyFor,
			StatusExtras:       c.loomStatusExtras,
			BarePause:          c.loomBarePause,
			Waiting:            reviewWaitingFor(c.location),
		},
	}

	spec.FrictionDir = c.frictionDir
	spec.Caller = c.caller
	// The nil guard keeps the untagged tests working: they call specFor on a hand-populated receiver with no location.
	if c.location != nil {
		spec.ScratchDir = shedrun.ScratchDir(c.location, c.runID)
		spec.StepsDir = shedrun.StepsDir(c.location, c.runID)
		spec.RunID = shedrun.ResolveRunID(c.location, c.runID)
		spec.Loop = loopSpecFor(c.location, c.runID, c.loopExecutable(), c.stepIdleTimeout, agentActivityFor(c.location, c.runID, c.shuttleCfg))
		spec.Loop.OnWatchdogKill = watchdogKillNote(c.stopStepRuns, spec.StepsDir)
		spec.Loop.OnStepOrphaned = orphanedStepNote(c.stopStepRuns, spec.StepsDir)
		spec.Loop.ReconcileOrphanedSteps = orphanedStepsNote(c.stopOrphanedStepRuns, spec.StepsDir)
		locks := &parentlock.Store{Dir: parentlock.Dir(fabriclayout.BoltDir(c.location.HubPath))}
		self := selfLockOwner(c.location, c.runID)
		spec.Loop.OnExit = loopLockExit(locks, self)
		covered := pauseCovered(c.location)
		keep := finalizeKeepsLock(c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, verifytree.Dir(c.location.AnchorPath()))
		spec.Loop.OnWake = builtOnFirstCall(func() func() {
			return loopIdleRelease(locks, self, readAgentStates(c.location, c.shuttleCfg), c.landingCfg.IdleRelease(),
				func() bool { return covered(c.location.WorktreeName) }, keep)
		})
		spec.Hooks.AfterInterrupt = c.loomAfterInterrupt
		spec.Hooks.ConsumeAttempt = c.loomConsumeAttempt
		spec.GotoGuard = c.gotoGuardEndingFixers(c.settledGuard())
		spec.GotoAdmitRunning = c.parkedGotoAdmission()
		spec.GotoAdmitted = c.gotoAdmitted()
	}
	if recipeIsLoom(c.recipe) {
		// A fixer escalate halt goes to the arbiter first on a loom run, so a driver's build re-launch leaves it alone.
		spec.RestepHold = landingshed.EscalateHalt
	}
	spec.Routing = c.routing

	// BuildShed is filled per verb, never left generic.
	// step's BuildShed is c.buildLoomShed, which calls wireLanding and then c.newShed.
	// run's BuildShed is c.newShed, because loomPreRun already calls wireLanding;
	// a buildLoomShed-backed BuildShed would run wireLanding a second time, opening the fabric and reading origin twice.
	// status and pause leave BuildShed nil, since neither ever calls it.
	switch verb {
	case "step":
		spec.BuildShed = c.buildLoomShed
	case "run":
		spec.BuildShed = c.newShed
	}

	return spec
}

// ArmAt resolves the shed spec for a verb at a Location the caller has already resolved.
// It takes a Location rather than a working directory, because a caller reads a seed before it knows the recipe:
// resolving the anchor a second time would cost another "git rev-parse" on every call.
// The runID is passed as the verb's only argument and is recorded as given,
// so it must already be resolved and non-empty.
func ArmAt(location *lymcwd.Location, verb string, runID string) (shedverbs.Spec, error) {
	c := newLoomCLI()
	return c.armAt(location, verb, []string{runID})
}

// loomPreRun implements the PreRun hook for loom's spec: it runs run's whole pre-flight in order.
// Each step's error is returned, and the generic body reports it on the error envelope.
func (c *loomCLI) loomPreRun(ctx context.Context) error {
	// run drives its rows over the in-process reed engine and runner, which no broker request stands in for.
	if tenting.Inside() {
		return shuttleengine.NoBrokerRequest("lym loom run reaches reed's tmux server")
	}
	// The shared bootstrap of "lym loom start" and "lym loom step" seeds the status file.
	// It owns the commit-before-precondition ordering that seeding needs.
	if _, err := os.Stat(c.shedPaths.StatusPath); err != nil {
		return errors.New("loom: no status file at " + c.shedPaths.StatusPath + "; run \"lym loom start\", or \"lym loom step\" after a driverless seed, first to seed the status file")
	}
	// The status file must belong to this task:
	// a worktree forked from a task worktree inherits the old task's `_lym` state,
	// and the phase machine would silently resume the inherited run under the wrong slug.
	if err := loomengine.VerifySeedOwnership(c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, seedSlug(c.location.WorktreeName)); err != nil {
		return err
	}

	// The observation runs here, next to the read that VerifySeedOwnership performs above.
	// It is guarded on Tier 2 being on, so a disabled run pays for neither a lock probe nor a status decode.
	c.noteCrashResumeAtEntry("run")

	// Ensure the reed substrate before the first producer call: the rows beneath run spawn agents into reed panes.
	// Without a live session, the run gets several producers deep and then hard-errors.
	// Up is idempotent, and "lym loom start" calls it too.
	if _, err := c.reed.Up(); err != nil {
		return err
	}

	if err := c.wireLanding(); err != nil {
		return err
	}

	// Ensure the friction directory before the run starts, and never clear it here:
	// run requires an already-seeded task (VerifySeedOwnership above),
	// so a run-only invocation is by definition a resume.
	friction.EnsureDir(c.frictionDir)

	return nil
}

// noteCrashResumeAtEntry observes the run at entry for the named verb, `run` or `step`.
// When the observation is a crash-resume, it writes the `loom-crash-resume` friction note.
// It does nothing with Tier 2 off, and a note write failure only warns,
// so it never changes the verb's exit or envelope.
func (c *loomCLI) noteCrashResumeAtEntry(verb string) {
	entry := observeEntry(c.frictionDir != "", c.shedPaths.LockPath, c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, loomengine.LoomHandoffVoucher(c.location), loomengine.LoomHandoffVoucherLock(c.location))
	if !loomengine.DetectCrashResume(entry) {
		return
	}
	if err := writeCrashResumeNote(c.frictionDir, entry, verb, logger.TraceFile()); err != nil {
		logger.Warn("loom: could not write the crash-resume note", "dir", c.frictionDir, "error", err)
	}
}

// loomPostRun implements the PostRun hook for loom's spec.
// It returns the envelope's "friction" key on every outcome, including the hard-error arm.
// PostRun therefore runs unconditionally, and the key is never silently dropped from a RunPaused envelope.
// `run` merges the key onto both its error envelope and its success envelope.
// The key reports skipped on every outcome, since no run reflects its friction notes.
// A RunBlocked run, and a non-nil runErr behind a `failed` status, each write a halt note here.
// RunDone, RunAwaiting, RunPaused and any other runErr write nothing.
func (c *loomCLI) loomPostRun(ctx context.Context, result shedengine.Result, runErr error) map[string]any {
	frictionStatus := frictionengine.StatusSkipped
	switch {
	case runErr != nil:
		if n, ok := c.failedHalt(runErr); ok {
			frictionStatus = c.reflectHalt(n)
		}
	case result.Outcome == shedengine.RunBlocked:
		frictionStatus = c.reflectHalt(haltNote{
			Producer:  result.HaltedProducer,
			State:     shedengine.StateBlocked,
			Reason:    blockedReason(result.HaltReport, result.Reason),
			History:   result.History,
			TraceFile: logger.TraceFile(),
		})
	}
	return map[string]any{"friction": frictionStatus}
}

// loomPreStep implements the PreStep hook for loom's spec.
// It runs the early run-lock probe, then step's bootstrap, then reed Up,
// and it pairs each returned error with its refusal kind.
//
// Up is needed because the producers under step spawn agents into reed panes.
// Step never adds or removes the status strand:
// removal needs the driver, which step must not read,
// and an unconditional removal would strip the band from a halted go run an operator steps by hand.
//
// On success it takes the entry observation (noteCrashResumeAtEntry), after the busy probe, the bootstrap and reed Up and still before shed.Step, so a refused step never spends the handoff voucher and the previous step's completed aftermath matches it rather than reading as a crash.
//
// Every returned error passes through shedtransient.Mark, the bootstrap boundary of the Transient Stop Invariant.
// No bootstrap sub-step makes a remote call today (the seed-and-commit stage commits without pushing),
// so the mark is inert now and held in place for a future remote one.
func (c *loomCLI) loomPreStep(ctx context.Context) (string, error) {
	kind, err := c.loomPreStepUnmarked(ctx)
	return kind, shedtransient.Mark(err)
}

// loomPreStepUnmarked runs the step bootstrap: the run-lock probe, the seed and commit, and bringing reed up.
// It returns the refusal kind with the error, and the caller applies the transient mark.
func (c *loomCLI) loomPreStepUnmarked(ctx context.Context) (string, error) {
	// The MkdirAll runs before the probe because a fresh worktree does not have the lock's parent directory yet.
	// internal/lock opens the run lock with O_CREATE but never creates a parent directory itself.
	// A missing-parent error must stay an error and must not read as "lock free":
	// that would turn a filesystem fault into a false green light on the check against a second driver.
	if err := os.MkdirAll(filepath.Dir(c.shedPaths.LockPath), 0o755); err != nil {
		return shedverbs.KindBootstrap, err
	}
	// Without this early probe, step would seed, commit and bring up reed against a task a live driver owns.
	probe, runLockFree, err := lock.TryAcquireWriteLock(c.shedPaths.LockPath)
	if err != nil {
		return shedverbs.KindBootstrap, err
	}
	if runLockFree {
		_ = probe.Release()
	} else {
		// If the status file is unreadable or missing, currentProducer stays empty,
		// and the refusal names the command with a placeholder for the producer.
		var currentProducer string
		if st, found, err := state.ReadJSON[shedengine.Status](c.shedPaths.StatusPath, c.shedPaths.StatusLockPath); err == nil && found {
			currentProducer = st.CurrentProducer
		}
		return shedverbs.KindBusy, errors.New("loom: a driver already holds the run lock; run \"" + c.pauseAfterCommand(currentProducer) + "\" to request a pause at the end of the current producer")
	}

	slug := seedSlug(c.location.WorktreeName)
	// step spawns no driver, so nothing could act on the driver this call returns, and it is discarded.
	_, _, stage, err := c.seedAndCommitBootstrap(slug, c.parentFlag)
	if err != nil {
		return stepKindForBootstrapStage(stage), err
	}

	bootstrapLockPath := loomengine.LoomBootstrapLock(c.location)
	if err := os.MkdirAll(filepath.Dir(bootstrapLockPath), 0o755); err != nil {
		return shedverbs.KindBootstrap, err
	}
	bootstrapLock, err := lock.AcquireWriteLock(bootstrapLockPath)
	if err != nil {
		return shedverbs.KindBootstrap, err
	}
	if _, err := c.reed.Up(); err != nil {
		_ = bootstrapLock.Release()
		return shedverbs.KindBootstrap, err
	}
	// Released immediately, before the producer call: the lock must never be held across a minutes-long LLM row.
	_ = bootstrapLock.Release()

	// Last, so a step this hook refuses, busy or at the bootstrap, neither observes nor consumes the handoff voucher.
	c.noteCrashResumeAtEntry("step")

	return "", nil
}

// loomPostStep implements the PostStep hook for loom's spec: it records the handoff voucher
// after a successful shed.Step and before the envelope is written.
// A completed step's persisted aftermath is byte-identical to a driver that died mid-run,
// and the voucher is the one thing that lets the next run's entry observation tell the two apart.
// So the call must stay between the Step call and the envelope.
// A step that returns an error also records the handoff voucher, for what it left on disk.
// A step refused as busy does not record one.
func (c *loomCLI) loomPostStep(res shedengine.StepResult) {
	recordHandoffVoucher(loomengine.LoomHandoffVoucher(c.location), loomengine.LoomHandoffVoucherLock(c.location), len(res.History), res.State)
}

// pauseAfterCommand returns the `lym loom pause --after` command that halts the run at the end of currentProducer.
// The command names the run-id too when the run is not the worktree's own.
// An empty currentProducer is filled with the placeholder "<current_producer>".
func (c *loomCLI) pauseAfterCommand(currentProducer string) string {
	if currentProducer == "" {
		currentProducer = "<current_producer>"
	}
	command := "lym loom pause --after " + currentProducer
	if c.location != nil {
		if runID := shedrun.ResolveRunID(c.location, c.runID); runID != shedrun.SelfRunID {
			command += " " + runID
		}
	}
	return command
}

// loomBarePause implements the BarePause hook for loom's spec:
// a flagless pause does not stop a tapestry run, so it refuses and names both ways forward.
func (c *loomCLI) loomBarePause(st shedengine.Status) error {
	slug := "<slug>"
	if c.location != nil {
		slug = c.location.WorktreeName
	}
	return errors.New("loom: a bare pause no longer stops a run; way forward: run \"lym tender pause " + slug + "\" to stop its agents now, or \"" + c.pauseAfterCommand(st.CurrentProducer) + "\" to halt it at its next producer boundary")
}

// loomStatusExtras implements the StatusExtras hook for loom's spec: loom's own status keys
// (pause_requested, slug, parent), decoded from st.Product only when non-empty, and no others.
// A run that a live pause covers also carries paused_since and paused_by.
// A run whose live driver waits out a network failure also carries waiting: the row, the failure class and the start.
func (c *loomCLI) loomStatusExtras(st shedengine.Status) (map[string]any, error) {
	var product loomengine.Status
	if len(st.Product) > 0 {
		if err := json.Unmarshal(st.Product, &product); err != nil {
			// Returned verbatim, with no re-prefixing: the generic body reports the hook's whole string as-is.
			return nil, errors.New("loom: decode status file " + c.shedPaths.StatusPath + "'s product payload: " + err.Error())
		}
	}
	extras := map[string]any{
		"pause_requested": st.PauseRequested,
		"slug":            product.Slug,
		"parent":          product.Parent,
	}
	for key, value := range c.pausedExtras() {
		extras[key] = value
	}
	if c.location != nil {
		wait, standing, driverGone, err := sheddriver.ReadDriveWait(shedrun.DriveWaitRecord(c.location, c.runID), shedrun.DriverLock(c.location, c.runID))
		switch {
		case err != nil:
			logger.Warn("loomcli: the wait record is unreadable, status omits waiting", "cause", err)
		case standing && !driverGone:
			extras["waiting"] = wait
		}
	}
	return extras, nil
}
