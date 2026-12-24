// sharedbootstrap.go holds the bootstrap helpers that `start`, `step` and `resume` share.
// Every helper here is lock-agnostic: none acquires or releases loomengine.LoomBootstrapLock,
// so no helper may assume any one lock window.

package loomcli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/friction"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/statuspane"
)

// bootstrapStage names the sub-step of the session bootstrap where a failure occurred.
// A caller classifies the failure from it without re-running the sub-steps.
type bootstrapStage int

const (
	// bootstrapStageNone is the zero value, meaning no failure occurred.
	bootstrapStageNone bootstrapStage = iota
	// bootstrapStageOrigin means the failure occurred on the origin record:
	// reading or writing it, or resolving the parent branch from it.
	bootstrapStageOrigin
	// bootstrapStageSeed means the failure occurred while writing loom's shedrun.Seed or while seeding the status file.
	// An existing seed or status file that already agrees with this run is not a failure.
	// A seed that disagrees with an existing one fails here, as does any other write error.
	// A first start also fails here, before the status file is seeded, when its stored-record check fails or refuses it.
	bootstrapStageSeed
	// bootstrapStageOwnership means the failure occurred while verifying the seeded status file's owner.
	// The status file must belong to this task's own slug.
	bootstrapStageOwnership
	// bootstrapStageCommit means the failure occurred while committing into the fabric.
	// It covers the seed, the status file, the origin record, and the friction directory.
	bootstrapStageCommit
)

// seedAndCommitBootstrap resolves the parent branch and writes loom's own seed.
// It seeds the status file when absent and verifies that its seed belongs to this task.
// It then commits the seed, the status file, the origin record, and the friction directory into the fabric.
// The friction directory is committed only when it holds tracked or untracked content.
//
// On success it returns the resolved parent branch, the run's effective driver, bootstrapStageNone,
// and a nil error.
// On failure it returns two empty strings, the stage that failed, and the error unwrapped.
//
// The effective driver is read from any already-recorded seed.
// It is never taken from a flag.
// It falls back to the shed.driver_kind the loaded config resolves to (llm by default) only when no seed exists yet.
// An operator who wants a driver on one run pre-seeds it with "lym shed seed self --recipe tapestry --driver go".
func (c *loomCLI) seedAndCommitBootstrap(slug, parentFlag string) (string, string, bootstrapStage, error) {
	// Step 1: only a legacy worktree, created before the provenance record existed, gets that record written here.
	recorded, found, err := fabricengine.ReadOrigin(c.location)
	if err != nil {
		return "", "", bootstrapStageOrigin, err
	}
	parent, writeOrigin, err := resolveParentBranch(recorded, found, parentFlag)
	if err != nil {
		return "", "", bootstrapStageOrigin, err
	}
	if writeOrigin {
		// The Mutation Record Invariant covers fabric verb outcomes, not loom's own result.
		// The recorder is therefore discarded rather than surfaced in the envelope.
		originRec := fabricengine.NewMutations("")
		if err := fabricengine.WriteOrigin(originRec, c.location, slug, fabriclayout.Origin{ParentBranch: parent}); err != nil {
			return "", "", bootstrapStageOrigin, err
		}
	}

	// Step 1b: loom's own seed, the run's identity, comes before the status file it seeds next.
	// The status file must never exist without a seed beside it.
	// The existing seed, if any, is read first so that its recorded driver survives this write unchanged.
	// Writing a byte-identical seed is already idempotent, so a re-run needs no sentinel handling of its own.
	// The parent in this seed is the run's recorded startup choice, not the durable record.
	// fabriclayout.Origin.ParentBranch, written above, stays the durable record.
	existingSeed, seedFound, err := shedrun.ReadSeed(c.location, shedrun.SelfRunID)
	if err != nil {
		return "", "", bootstrapStageSeed, err
	}
	seedRecipe := resolveSeedRecipe(existingSeed, seedFound)
	configDirs := fabricengine.ConfigDirs(c.location)
	shedConfig, err := sheddriver.LoadConfig(configDirs)
	if err != nil {
		return "", "", bootstrapStageSeed, err
	}
	driver := loomcore.SeedChoice(existingSeed.Driver, seedFound, sheddriver.ResolveDriverKind(shedConfig, sheddriver.Override{}))
	if err := shedrun.WriteSeed(c.location, shedrun.SelfRunID, loomSeedFor(seedRecipe, parent, driver)); err != nil {
		if errors.Is(err, shedrun.ErrDisagreeingSeed) {
			err = loomcore.DisagreeingSeedRefusal(shedrun.ErrDisagreeingSeed, loomcore.DisagreeingSeed{
				SeedPath:    shedrun.SeedFile(c.location, shedrun.SelfRunID),
				Recipe:      existingSeed.Recipe,
				Driver:      existingSeed.Driver,
				Params:      existingSeed.Params,
				Parent:      parent,
				ParentParam: loomshed.SeedParentParam,
			})
		}
		return "", "", bootstrapStageSeed, err
	}

	// Step 1c: a first start of a recipe that builds only from a stored decision record refuses an entry that holds none.
	// The stat of the status file judges this check alone: seeding still goes through loomshed.Seed's lock below,
	// and a refused start writes no status file.
	if err := c.refuseMissingStoredRecord(slug, seedRecipe, driver, parent); err != nil {
		return "", "", bootstrapStageSeed, err
	}

	// Step 2: the already-seeded sentinel ErrSeedExists is the only tolerated error, so that a re-run works.
	// Never stat before seeding: that reintroduces the race that the seeder's single lock closes.
	// seedErr is kept because step 2b needs to tell a first seed from an ErrSeedExists re-entry.
	// Only here is that distinction visible.
	seedErr := loomshed.Seed(c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, slug, parent)
	if seedErr != nil && !errors.Is(seedErr, loomshed.ErrSeedExists) {
		return "", "", bootstrapStageSeed, seedErr
	}
	// An already-present status file must belong to this task.
	// `lym fabric add` run from a task worktree forks the whole pair, `_lym` task state included,
	// and the driver would otherwise silently resume the inherited task's run under the wrong slug.
	if err := loomengine.VerifySeedOwnership(c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, slug); err != nil {
		return "", "", bootstrapStageOwnership, err
	}

	// Step 2b runs after the ownership check, because a first seed deletes the once-per-task friction directory,
	// and a status file that belongs to another task must never have its friction notes cleared by this worktree.
	// Without this step, a run that spawns no driver would have its friction directory left uncreated.
	ensureFrictionDirAfterSeed(c.frictionDir, seedErr)

	// Step 2c: a re-entry keeps the identity record already there for the run's cost report.
	wroteRunUsage := seedErr == nil && c.writeRunUsage(seedRecipe, slug)

	// Step 2d: a re-entry keeps the stencil pins already there,
	// so a later resume can name each stencil the run may render that changed since the run started.
	if seedErr == nil {
		c.writeStencilPins()
	}

	// Step 3: the commit into the fabric happens on every invocation,
	// whether or not this invocation wrote the origin record.
	// The origin record's path is always included.
	// A prior invocation may have written it to disk and crashed before committing it,
	// and on the next call the record is present, so it is not written again while it is untracked.
	// The status file and the seed are included on every call for the same reason, since writing the seed is idempotent.
	// The stencil pins record is included whenever it is on disk, not only when this call wrote it:
	// a first seed whose commit failed or died left it untracked, and a re-entry must commit it.
	// Committing a clean path is a no-op, so the ordinary path pays nothing.
	// The commit must precede any producer call.
	// The run's first precondition check scans the fabric, including untracked files.
	// An uncommitted path fails that check.
	// The scan does not exclude the origin record, the status file or the seed as never tracked.
	// The friction directory is committed whenever it holds tracked or untracked content.
	// A task worktree can branch from a fabric that carries committed notes, such as a beam pawl run's halt note.
	// The first-seed clear in ensureFrictionDirAfterSeed deletes those notes;
	// left uncommitted, that deletion would fail the precondition scan.
	// Probing on every invocation self-heals a clear whose commit crashed.
	// A resume's notes stay on disk and are committed here too.
	// The probe is skipped under SkipGit, where the commit is a no-op and the fabric's git may be unusable.
	syncOptions := fabricengine.EnvSyncOptions()
	withFriction := false
	if c.frictionDir != "" && !syncOptions.SkipGit {
		withFriction, err = fabricengine.AnchoredPathHasContent(c.location, loomengine.LoomFrictionDirRel())
		if err != nil {
			return "", "", bootstrapStageCommit, err
		}
	}
	commitPaths := bootstrapCommitPaths(c.location, withFriction)
	if wroteRunUsage {
		// The record is committed with the seed so the run's first precondition scan finds no untracked file;
		// the status commits carry the usage directory after it.
		commitPaths = append(commitPaths, shedrun.UsageDirRel())
	}
	commitRec := fabricengine.NewMutations("")
	commitMsg := fmt.Sprintf("loom: seed session bootstrap for %s", slug)
	if _, _, err := fabricengine.CommitAnchoredPaths(commitRec, c.location, commitPaths, commitMsg, syncOptions); err != nil {
		return "", "", bootstrapStageCommit, err
	}

	return parent, driver, bootstrapStageNone, nil
}

// writeRunUsage writes the run's identity record into its usage directory and reports whether it wrote one.
// The record holds what could be read of the board entry and the run profiles.
// A failure is only logged.
func (c *loomCLI) writeRunUsage(recipe, slug string) bool {
	var entry boardengine.Task
	found := false
	board, err := boardengine.OpenHub(c.location.HubPath)
	if err == nil {
		entry, found, err = board.GetTask(slug)
	}
	if err != nil {
		logger.Warn("loom: could not read the run's board entry for its usage record; recording it without the entry", "slug", slug, "error", err)
		entry, found = boardengine.Task{}, false
	}
	profile := entry.Profile
	profiles, err := runprofile.Load(fabricengine.ConfigDirs(c.location))
	if err == nil {
		profile, err = profiles.TaskProfile(entry.Profile, recipe, entry.Discussed)
	}
	if err != nil {
		logger.Warn("loom: could not read the run profiles for its usage record; recording it with the entry's own profile", "recipe", recipe, "error", err)
		profile = entry.Profile
	}
	if err := shedrun.WriteRunUsage(shedrun.UsageDir(c.location), runUsageRecord(recipe, entry, found, profile)); err != nil {
		logger.Warn("loom: could not write the run's usage record", "slug", slug, "error", err)
		return false
	}
	return true
}

// runUsageRecord builds the run's identity record for its cost report.
// profile is the one the run takes, resolved from the entry and the run profiles.
// stored_record is true when the entry is flagged discussed, so the run starts from a stored record.
// An absent entry records an empty profile and no stored record.
func runUsageRecord(recipe string, entry boardengine.Task, found bool, profile string) shedrun.RunUsageRecord {
	record := shedrun.RunUsageRecord{Recipe: recipe}
	if !found {
		return record
	}
	record.Profile = profile
	record.StoredRecord = entry.Discussed
	return record
}

// refuseMissingStoredRecord refuses the first start of the run of slug when a needed stored record is missing.
// It is missing when the recipe builds only from a stored decision record and the board entry holds none.
// An entry the board lacks holds none, so it is refused too.
// A run with a status file passes, since the run itself guards an entry that lost its record later.
// A recipe that writes a record of its own passes too.
// driver and parent are the run's recorded driver and parent branch, which the re-seed of the way forward keeps.
func (c *loomCLI) refuseMissingStoredRecord(slug, recipe, driver, parent string) error {
	facts := loomcore.StoredRecordFacts{
		NoRecordRefusal: noStoredRecordStartRefusal(slug, shedrun.SeedFile(c.location, shedrun.SelfRunID), driver, parent),
	}
	_, statErr := os.Stat(c.shedPaths.StatusPath)
	facts.StatusExists = statErr == nil
	if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
		facts.StatusProbeErr = statErr
	}
	facts.NeedsRecord, facts.NeedsRecordErr = loomrecipe.NeedsStoredRecord(recipe)
	if facts.ReadsBoard() {
		board, err := boardengine.OpenHub(c.location.HubPath)
		if err != nil {
			facts.BoardOpenErr = err
		} else {
			_, facts.RecordFound, facts.RecordReadErr = board.DecisionRecord(slug)
		}
	}
	return loomcore.StoredRecordStartRefusal(facts)
}

// noStoredRecordStartRefusal renders the refusal of a first start that lacks a stored record.
// The recipe needs that record and the entry slug holds none.
// The run's recipe comes from the seed at seedPath, which a board edit does not change,
// so the way forward runs the task as motif, whose Discussion stores the record, in both of its cases:
// a pair batten made is cancelled and run again from the prime with its entry's recipe set to motif;
// any other pair re-seeds as motif, keeping its driver and parent, and starts again.
func noStoredRecordStartRefusal(slug, seedPath, driver, parent string) error {
	return fmt.Errorf("loom: %s; way forward: run the task as %s, which discusses it first. "+
		"For a pair batten made, from the hub's prime worktree: \"lym batten cancel %s --remove\", "+
		"\"lym board upsert '{\"slug\":\"%s\",\"recipe\":\"%s\"}'\" "+
		"(a bug or enhancement entry also needs \"motif_reason\":\"<reason>\" in that payload), "+
		"\"lym board set-status '{\"slug\":\"%s\",\"status\":null}'\", then \"lym batten run %s\". "+
		"For any other pair, from its task worktree: \"rm '%s'\", "+
		"\"lym shed seed self --recipe %s --driver %s --param %s=%s\", then \"lym loom start\"",
		loomrecipe.NoStoredRecordRefusal(slug), shedrun.RecipeMotif,
		slug, slug, shedrun.RecipeMotif, slug, slug,
		seedPath, shedrun.RecipeMotif, driver, loomshed.SeedParentParam, parent)
}

// resolveSeedRecipe returns the recipe a run records when it is seeded:
// the recorded seed's own when one exists, tapestry otherwise.
func resolveSeedRecipe(existing shedrun.Seed, found bool) string {
	return loomcore.SeedChoice(existing.Recipe, found, shedrun.RecipeTapestry)
}

// loomSeedFor builds the shedrun.Seed that records a run's recipe, driver and parent branch.
// The caller passes the recipe and the driver to record; this function never chooses them.
// The parent branch is the seed's sole param.
// The seed records no parent agent.
func loomSeedFor(recipe, parent, driver string) shedrun.Seed {
	return shedrun.Seed{
		Recipe: recipe,
		Driver: driver,
		Params: map[string]string{loomshed.SeedParentParam: parent},
	}
}

// bootstrapCommitPaths returns the anchor-relative paths the bootstrap commits in location's worktree.
// withFriction must be set only when the friction directory matches tracked or untracked content;
// the stencil pins record is named when its file is on disk.
func bootstrapCommitPaths(location *lymcwd.Location, withFriction bool) []string {
	_, pinsErr := os.Stat(shedrun.StencilPinsFile(location, shedrun.SelfRunID))
	return loomcore.BootstrapCommitPaths(loomcore.BootstrapPaths{
		Status:             shedrun.StatusRel(location, shedrun.SelfRunID),
		Seed:               shedrun.SeedRel(location, shedrun.SelfRunID),
		Origin:             fabriclayout.OriginRecordRel(),
		Friction:           loomengine.LoomFrictionDirRel(),
		FrictionHasContent: withFriction,
		StencilPins:        shedrun.StencilPinsRel(location, shedrun.SelfRunID),
		StencilPinsOnDisk:  pinsErr == nil,
	})
}

// ensureFrictionDirAfterSeed performs the once-per-task clear-and-create split of the friction directory.
// seedErr is what loomshed.Seed returned.
// On a genuine first seed (seedErr is nil), the friction directory is cleared and then recreated.
// A fresh task has no notes worth preserving.
// On a loomshed.ErrSeedExists re-entry (any other seedErr value), the directory is only ensured to exist.
// A resume's notes are the ones most worth reading, and they stay on disk.
// Both operations are skipped when frictionDir is empty.
// A failure is only logged.
func ensureFrictionDirAfterSeed(frictionDir string, seedErr error) {
	if frictionDir == "" {
		return
	}
	if seedErr == nil {
		if err := os.RemoveAll(frictionDir); err != nil {
			logger.Warn("loom: failed to clear the friction directory on first seed; continuing", "dir", frictionDir, "error", err)
		}
	}
	friction.EnsureDir(frictionDir)
}

// errStatusStrandNotReplaced marks a failed replace of the status strand.
// It costs the operator the status pane, not the run.
var errStatusStrandNotReplaced = errors.New("could not replace the status strand")

// ensureStatusStrand keeps, replaces or adds the worktree's status strand.
// The caller has brought reed up and holds the bootstrap lock.
//
// A failed replace is non-fatal: it returns an error wrapping errStatusStrandNotReplaced and the cause.
func (c *loomCLI) ensureStatusStrand() error {
	statusResult, err := c.reed.Status()
	if err != nil {
		return err
	}
	build, buildErr := statuspane.CurrentBuild()
	if buildErr != nil {
		// Without an identity nothing can be proven current, so a live strand is replaced.
		logger.Warn("loom: could not identify the running lym build; a live status strand will be replaced", "cause", buildErr)
	}
	sidecarPath := statusSidecarPath(c.location)
	strandAction, staleGUID := resolveStatusStrandAction(statusResult.Strands, statuspane.ReadSidecar(sidecarPath), build)
	if strandAction == statusStrandKeep {
		return nil
	}
	exe, err := selfexec.LymBinary()
	if err != nil {
		return err
	}
	addSpec := c.statusStrandSpec(exe)
	var strand reedengine.Strand
	if strandAction == statusStrandReplace {
		// A replace goes through ReplaceStrand so the status strand keeps its top slot.
		strand, err = c.reed.ReplaceStrand(staleGUID, addSpec)
		if err != nil {
			return fmt.Errorf("%w %s: %w", errStatusStrandNotReplaced, staleGUID, err)
		}
	} else {
		strand, err = c.reed.AddStrand(addSpec)
		if err != nil {
			return err
		}
	}
	if buildErr == nil {
		if err := statuspane.WriteSidecar(sidecarPath, strand.GUID, build); err != nil {
			logger.Warn("loom: could not record the status strand's build; the next status-pane restore will replace it", "cause", err)
		}
	}
	return nil
}

// statusStrandSpec builds the spec for adding or replacing the status strand.
// The spec runs the checklist pane command of the lym binary at exe.
// Its window is titled with the worktree's console title, the recipe standing where the slug does.
func (c *loomCLI) statusStrandSpec(exe string) reedengine.AddSpec {
	return statusStrandAddSpec(statusStrandCmd(shell.ForGOOS(), exe), statusWindowTitle(c.location, c.recipe))
}

// statusWindowTitle returns the name of the status strand's window for a run of recipe in the worktree at location.
// The name is the recipe with the worktree's console title parts, such as `T4 [ly:P3] tapestry`,
// as the hub's shortname and the board stand at the call.
// A part the hub or board does not give is left out, so the recipe stands alone when none is given.
// The prime is never titled as the orch.
func statusWindowTitle(location *lymcwd.Location, recipe string) string {
	return boardengine.RecipeWindowTitle(location.HubPath, location.WorktreeName, recipe)
}

// wireLanding assembles Env.Landing.
// A detached task worktree is armed too, so a run's resume reaches the restore of it.
func (c *loomCLI) wireLanding() error {
	handle, err := fabricengine.Open(c.location)
	if err != nil {
		return err
	}
	taskBranch, parentBranch, err := landingBranches(handle, c.location)
	if err != nil {
		return err
	}
	c.env.Landing = landingDeps(
		c.location,
		c.recipe,
		c.runDeps.Geom,
		taskBranch,
		parentBranch,
		fabricengine.EnvSyncOptions().SkipPush,
		c.registry,
		c.runner,
		c.landingCfg,
		c.parentName,
		c.languageSkills,
		driverWaitMark(c.reed.Status, c.reed.SetWaitMark),
		conflictSessionStopper(c.reed.Status, c.runner.StopStrand),
		c.verifySource(),
		parentLockDeps(c.location, c.runID, c.shedPaths.StatusPath, c.shedPaths.StatusLockPath),
	)
	slug := seedSlug(c.location.WorktreeName)
	registerPane := func(pid int) error {
		return runproc.Register(fabriclayout.RunProcDir(c.location.HubPath), slug, runproc.ChildRecord(pid, runproc.RoleSession, nil))
	}
	c.env.Landing.PullRequest.SessionLive = reedengine.SessionLiveness(c.reed.Status)
	c.env.Landing.PullRequest.RegisterSession = reedengine.SessionRegistrar(c.reed.Status, registerPane)
	// The sampler's row wakes on its record's file event.
	if recipeHasEngine(c.recipe, samplerSessionEngine) {
		c.env.Sampler.Sessions = c.runner
		c.env.Sampler.SessionLive = reedengine.SessionLiveness(c.reed.Status)
		c.env.Sampler.RegisterSession = reedengine.SessionRegistrar(c.reed.Status, registerPane)
		c.env.Sampler.Watch = openRecordWatch(shedrun.SamplerRecord(c.location, c.runID))
	}
	// The fixer runs on the seat engine wire already built, so no second engine is constructed.
	c.env.Landing.FixerSeats = c.env.Seats
	// A pawl run's land check names the beam's parent worktree as where a cancel runs, read from the beam's origin record.
	if c.recipe == shedrun.RecipePawl {
		prime, err := primeOfHub(c.location)
		if err != nil {
			return err
		}
		parentWorktree, err := beamParentWorktree(prime, seedSlug(c.location.WorktreeName))
		if err != nil {
			return err
		}
		c.env.Landing.ParentWorktree = parentWorktree
	}
	return nil
}

// buildLoomShed returns this run's shed, with Env.Landing assembled.
func (c *loomCLI) buildLoomShed() (*shedengine.Shed, error) {
	if err := c.wireLanding(); err != nil {
		return nil, err
	}

	// A loop's step child adopts its trace id from LYM_TRACE_ID.
	// This tie names the step the loop runs, so the watchdog can stop that step's runs.
	c.runner.SetStepTie(shuttleengine.StepTie{StepsDir: shedrun.StepsDir(c.location, c.runID), TraceID: logger.TraceID()})
	// Beam-Await wakes on a land request's file event, which only a running shed needs a watch for.
	// The wiring also runs for status and pause, so the watch is opened here instead.
	if c.recipe == shedrun.RecipePawl {
		c.env.Pawl.Watch = openLandRequestWatch(c.env.Pawl.Paths)
	}
	return c.newShed()
}
