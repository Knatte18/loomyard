// darnwiring.go holds the wiring of tree-scoped and darn runs: the verify source, the `verify_source: tree_scope` reader,
// the Darn-Write row's seams, the writer's table and the agent rows' record check.
// A tapestry run needs none of it but the merge base readers `pairMergeBase` and `taskMergeBase` build.

package loomcli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/darnengine"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gatecli"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hardenshed"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/summaryparser"
)

// darnVerifySource returns the darn recipe's verify source.
// Its command for the gate key a landing row names is that key's call over the touched trees' targets
// when the task diff is wholly under the hub's configured trees, which trees reads.
// That call runs the guard tests too where one of those trees has no target.
// It runs the guard tests alone where none has one.
// It is empty for a diff that changes no file while a tree is configured.
// Otherwise it is the key's call alone.
// The command resolves at each call, so an edit between steps is seen.
// Its base command, the fix rows' own, is the call of the `code-burler-fix` gate key, at a tree-scoped site too.
func darnVerifySource(l *lymcwd.Location, trees func() (map[string]string, error)) verifySource {
	dirs := fabricengine.ConfigDirs(l)
	treeScope := darnTreeScope(l, trees)
	call := gateCallSource(dirs)
	return verifySource{
		command: func(gateKey string) (string, error) {
			command, scoped, err := treeScope(gateKey)
			if err != nil {
				return "", err
			}
			if scoped {
				return command, nil
			}
			return call(gateKey)
		},
		baseCommand:          func() (string, error) { return call("code-burler-fix") },
		gateTiers:            gateTiersLookup(dirs),
		gateRunsWhole:        gateRunsWholeLookup(dirs),
		gateNarrowingTrusted: gateNarrowingTrustedLookup(dirs),
	}
}

// pairMergeBase returns the reader of the task's branch point.
// It is the run's merge record's merged tip when that record names one.
// Otherwise it is the task branch's merge base with its recorded parent branch,
// or with origin's default branch for a review pair.
// Each call reads afresh, so a merge made after bootstrap is read as it stands.
func pairMergeBase(l *lymcwd.Location) func() (string, error) {
	mergeBase := parentMergeBase(l)
	recordPath := landingshed.MergeRecordPath(loomengine.LoomScratchDir(l))
	return func() (string, error) {
		return landingshed.BranchPoint(recordPath, mergeBase)
	}
}

// parentMergeBase returns the reader of the task branch's merge base with its recorded parent branch.
// Each call reads the parent branch afresh,
// so a parent that moved after bootstrap is read as it stands.
// A review pair forks from no branch of the hub, so its merge base is with origin's default branch.
func parentMergeBase(l *lymcwd.Location) func() (string, error) {
	return func() (string, error) {
		parent, err := readRecordedParentBranch(l)
		if err != nil {
			return "", err
		}
		origin, _, err := fabricengine.ReadOrigin(l)
		if err != nil {
			return "", err
		}
		if origin.Review {
			if parent, err = fabricengine.OriginDefaultRef(l); err != nil {
				return "", err
			}
		}
		handle, err := fabricengine.Open(l)
		if err != nil {
			return "", err
		}
		return handle.MergeBase(parent)
	}
}

// darnTreeScope returns the tree scope reader of a recipe whose verify scope follows a tree map.
// The reader returns the tree-scoped command and true for a task diff wholly under the trees that trees reads;
// otherwise it returns ("", false, nil).
// The diff runs from the pair's merge base to HEAD, and a rename counts at both its paths.
// The command is the call of the row's gate key followed by the touched trees' targets,
// so it runs that key's tiers over those targets in place of the key's scope.
// When a touched tree has no target, the command also carries `--guards`, in a hub whose gate takes that flag.
// For a scoped diff whose trees contribute no target, the command is the key's call with `--guards-only`.
// So the guard tests that may read the changed files, such as documents, still run.
// A diff that changes no file answers an empty command, which runs nothing.
// Each call reads the tree map afresh, so an edit between steps is seen.
func darnTreeScope(l *lymcwd.Location, trees func() (map[string]string, error)) func(gateKey string) (string, bool, error) {
	mergeBase := taskMergeBase(l)
	gateConfig := gateConfigSource(fabricengine.ConfigDirs(l))
	return func(gateKey string) (string, bool, error) {
		treeScope, err := trees()
		if err != nil {
			return "", false, err
		}
		if len(treeScope) == 0 {
			return "", false, nil
		}
		base, err := mergeBase()
		if err != nil {
			return "", false, err
		}
		handle, err := fabricengine.Open(l)
		if err != nil {
			return "", false, err
		}
		paths, err := handle.ChangedPathsBothSides(base, "HEAD")
		if err != nil {
			return "", false, err
		}
		touched, scoped := darnengine.TreeScopedTargets(darnengine.Config{TreeScope: treeScope}, paths)
		treeScoped := loomcore.ClassifyTreeScope(loomcore.TreeScopeFacts{
			ChangedPaths: len(paths), Scoped: scoped, Targets: touched.Targets, Untargeted: touched.Untargeted,
		})
		switch treeScoped {
		case loomcore.TreeScopeOff:
			return "", false, nil
		case loomcore.TreeScopeNothing:
			return "", true, nil
		}
		gateCfg, err := gateConfig()
		if err != nil {
			return "", false, err
		}
		keyCall, err := gateCfg.GateCall(gateKey)
		if err != nil {
			return "", false, err
		}
		if treeScoped == loomcore.TreeScopeGuards {
			return gateslot.GuardsOnlyCall(keyCall), true, nil
		}
		command := loomcore.TreeScopedCommand(keyCall, touched.Targets)
		if treeScoped == loomcore.TreeScopeTargetsAndGuards {
			command = gateCfg.WithGuards(command)
		}
		return command, true, nil
	}
}

// latestDarnOutcome returns the latest Darn-Write history entry of the status file at statusPath,
// whose lock is at statusLockPath.
// Goto and skipped entries record no spawn that did work, so they are passed over.
// A reroute entry ends the search as not found: the work before it was set aside when the run switched its profile.
// The returned `FindingsPath` is findingsPath when the entry is a Stuck
// and that file exists and was not last written before the entry's spawn began, and empty otherwise.
// An absent status file, or a history with no Darn-Write entry besides the passed-over ones, reports not found.
func latestDarnOutcome(statusPath, statusLockPath, findingsPath string) (loomshed.DarnOutcome, bool, error) {
	st, found, err := state.ReadJSON[shedengine.Status](statusPath, statusLockPath)
	// A run directory not yet created fails the lock open with not-exist;
	// that is an absent status file too.
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return loomshed.DarnOutcome{}, false, err
	}
	if err != nil || !found {
		return loomshed.DarnOutcome{}, false, nil
	}
	for i := len(st.History) - 1; i >= 0; i-- {
		entry := st.History[i]
		if entry.Producer == loomshed.NameDarnWrite && entry.Outcome == shedengine.OutcomeReroute {
			break
		}
		if !recordsDarnSpawn(entry) {
			continue
		}
		latest := loomshed.DarnOutcome{Outcome: entry.Outcome}
		if entry.Outcome != shedengine.Stuck {
			return latest, true, nil
		}
		info, err := os.Stat(findingsPath)
		if err == nil {
			if !fileWrittenBeforeSpawn(info.ModTime(), entry.StartedAt) {
				latest.FindingsPath = findingsPath
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return loomshed.DarnOutcome{}, false, err
		}
		return latest, true, nil
	}

	return loomshed.DarnOutcome{}, false, nil
}

// recordsDarnSpawn reports whether entry records a Darn-Write spawn that did work.
func recordsDarnSpawn(entry shedengine.HistoryEntry) bool {
	return entry.Producer == loomshed.NameDarnWrite &&
		entry.Outcome != shedengine.OutcomeGoto && entry.Outcome != shedengine.OutcomeSkipped
}

// fileWrittenBeforeSpawn reports whether a file last written at modTime is older than the spawn that began at startedAt.
// A start time that is empty or not RFC 3339 cannot be compared, so the file is not counted older.
func fileWrittenBeforeSpawn(modTime time.Time, startedAt string) bool {
	started, err := time.Parse(time.RFC3339, startedAt)
	return err == nil && modTime.Before(started)
}

// discussionRecordCheck returns the check of the decision record for a run of recipe.
// The check also reads the support log and the committed history of the record that recipe keeps.
// It reads on demand and opens nothing at build time.
func discussionRecordCheck(l *lymcwd.Location, recipe string) func() ([]discussionparser.Finding, error) {
	return func() ([]discussionparser.Finding, error) {
		return loomshed.ValidateDiscussion(loomshed.DiscussionCheck{
			RecordPath:     loomengine.DiscussionDecisionRecord(l),
			SupportLogPath: loomengine.DiscussionSupportLog(l),
			History:        recordHistory(l, runRecordOf(l, recipe)),
		})
	}
}

// darnDeps assembles the Darn-Write row's seams for location and the run addressed by runID, whose recipe is recipe.
// switchTo is the profile the run goes on under once its writer hands the task back, empty for none.
// Every closure reads or writes on demand and opens nothing at build time.
func darnDeps(l *lymcwd.Location, runID, recipe, switchTo string) loomshed.DarnDeps {
	mergeBase := taskMergeBase(l)
	return loomshed.DarnDeps{
		RecordPath:              loomengine.DiscussionDecisionRecord(l),
		SupportLogPath:          loomengine.DiscussionSupportLog(l),
		StopMarkerPath:          shedrun.StopMarker(l, runID),
		ConditionStopMarkerPath: shedrun.ConditionStopMarker(l, runID),
		ProfileSwitchMarkerPath: shedrun.ProfileSwitchMarker(l, runID),
		SwitchProfileTo:         switchTo,
		SwitchProfile:           switchRunProfile(l, runID, recipe, switchTo),
		EarlierSwitch:           earlierProfileSwitch(l),
		CommittedRecord: func() (bool, error) {
			_, found, err := fabricengine.CommittedAnchoredFile(l, loomengine.DiscussionDecisionRecordRel())
			return found, err
		},
		Commit: func() error { return commitDescription(l) },
		LatestOutcome: func() (loomshed.DarnOutcome, bool, error) {
			return latestDarnOutcome(shedrun.StatusFile(l, runID), shedrun.StatusLock(l, runID), shedrun.GateFindingsFile(l, runID, loomshed.NameDarnWrite))
		},
		BranchCommits: func() ([]string, error) {
			base, err := mergeBase()
			if err != nil {
				return nil, err
			}
			handle, err := fabricengine.Open(l)
			if err != nil {
				return nil, err
			}
			return handle.CommitLog(base, "HEAD")
		},
		ForgetWriterCommit: func() error { return shedrun.ForgetWriterCommit(l, runID) },
		RecordWriterCommit: func() error {
			recorded, err := shedrun.ReadWriterCommit(l, runID)
			if err != nil || recorded != "" {
				return err
			}
			handle, err := fabricengine.Open(l)
			if err != nil {
				return err
			}
			head, err := handle.HeadSHA()
			if err != nil {
				return err
			}
			return shedrun.WriteWriterCommit(l, runID, head)
		},
		ScratchDir:  fabricengine.ScratchLinkPath(l.AnchorPath()),
		CheckRecord: discussionRecordCheck(l, recipe),
	}
}

// taskChangedPaths returns a reader of the repository paths the task branch at l changes against its branch point.
// The reader fails on a run that records no parent branch, and nothing is opened before it is called.
func taskChangedPaths(l *lymcwd.Location) func() ([]string, error) {
	mergeBase := taskMergeBase(l)
	return func() ([]string, error) {
		base, err := mergeBase()
		if err != nil {
			return nil, err
		}
		handle, err := fabricengine.Open(l)
		if err != nil {
			return nil, err
		}
		return handle.ChangedPathsBothSides(base, "HEAD")
	}
}

// dossierFileDeps returns the Dossier-File row's deps for the run slug at l.
// Every closure reads or writes on demand and opens nothing at build time.
func dossierFileDeps(l *lymcwd.Location, slug string) loomshed.DossierFileDeps {
	return loomshed.DossierFileDeps{
		ReportPath:   loomengine.DossierPath(l),
		ChangedPaths: taskChangedPaths(l),
		MakeDossier: func(report string) error {
			board, err := openHubBoard(l)
			if err != nil {
				return err
			}
			return board.MakeDossier(slug, report)
		},
	}
}

// wireTreeScope fills the verify Env fields that a recipe whose verify_source is tree_scope reads.
// Those are in addition to the fields filled for every recipe.
// It loads the hub-wide darn.yaml strictly.
// The Darn-Write key's told and tree-scoped commands carry `--stop-on-fail`.
// Its verify therefore stops at its first failed tier.
// Every other key keeps its whole call, the landing call included.
// The verify budget is darn.verify_budget_min, and its notice goes to the run's parent orch.
// A hardener run loads hardener.yaml in place of darn.yaml.
// It takes hardener.verify_attempts and sets no verify budget.
// Changing darn.yaml therefore leaves a hardener run's verify scope and attempts unchanged.
func (c *loomCLI) wireTreeScope(location *lymcwd.Location) error {
	dirs := fabricengine.ConfigDirs(location)
	verifyAttempts, budget, err := c.treeScopeSettings(location)
	if err != nil {
		return err
	}

	// Each gate row's told command is the call of its own gate key;
	// the tree-scoped command reaches the gate through `VerifyTreeScope`, never through this source.
	call := gateCallSource(dirs)
	c.env.VerifyCommand = func(key string) (string, error) {
		command, err := call(key)
		if err != nil {
			return "", err
		}
		if key != darnWriteGateKey {
			return command, nil
		}
		return gateslot.StopOnFailCall(command), nil
	}
	c.env.VerifyMergeBase = taskMergeBase(location)
	scope := darnTreeScope(location, recipeTrees(location, c.recipe))
	c.env.VerifyTreeScope = func(key string) (string, bool, error) {
		command, scoped, err := scope(key)
		if err != nil || command == "" || key != darnWriteGateKey {
			return command, scoped, err
		}
		return gateslot.StopOnFailCall(command), scoped, nil
	}
	c.env.DarnVerifyAttempts = verifyAttempts
	c.env.VerifyBudget = budget

	return nil
}

// treeScopeSettings returns the verify attempts and verify budget of a run whose verify source is tree_scope.
// A hardener run reads hardener.verify_attempts and has no verify budget.
// Any other run reads darn.verify_attempts and darn.verify_budget_min, its notice going to the run's parent orch.
// The notice opens with the run's slug, which tells it apart from the notices of the hub's other runs.
func (c *loomCLI) treeScopeSettings(location *lymcwd.Location) (int, loomshed.VerifyBudget, error) {
	dirs := fabricengine.ConfigDirs(location)
	if recipeHasEngine(c.recipe, hardenFixEngine) {
		cfg, err := hardenshed.LoadConfig(dirs, hardenshed.ConfigModule)
		return cfg.VerifyAttempts, loomshed.VerifyBudget{}, err
	}
	cfg, err := darnengine.LoadConfig(dirs, "darn")
	if err != nil {
		// The way forward is the editor, since `--set` cannot remove a key the hub file holds.
		if errors.Is(err, darnengine.ErrTreeScopeKey) {
			return 0, loomshed.VerifyBudget{}, darnengine.WithEditorWayForward(err)
		}
		return 0, loomshed.VerifyBudget{}, fmt.Errorf("%w; %s", err, hubConfigWayForward)
	}
	return cfg.VerifyAttempts, loomshed.VerifyBudget{
		Limit: time.Duration(cfg.VerifyBudgetMin) * time.Minute,
		Notify: func(line string) error {
			_, err := orchcli.NotifyParent(location, loomProgram, fmt.Sprintf("loom %s: %s", location.WorktreeName, line))
			return err
		},
	}, nil
}

// wireDarn fills the Env fields that a recipe with a Darn-Write row reads:
// the writer's seams, its table, Preflight's stencils check and the reader of the task branch's changed paths.
// It loads the hub-wide darn.yaml strictly.
// subagentModel is loom.subagent_model: the model the writer's prompt names for the subagents it hands work to.
// pairSlug is the worktree's pair slug, empty on the prime.
// When it is set, a verify gate whose fixer setting holds a model-spec has the writer's prompt drop its gate runs.
// A run that ends as a dossier has no red-first check, since it lands no fix.
func (c *loomCLI) wireDarn(location *lymcwd.Location, stencilsDir, specsDir, frictionDir, subagentModel, pairSlug string, registry modelspec.Registry) error {
	dirs := fabricengine.ConfigDirs(location)
	cfg, err := darnengine.LoadConfig(dirs, "darn")
	if err != nil {
		// The way forward is the editor, since `--set` cannot remove a key the hub file holds.
		if errors.Is(err, darnengine.ErrTreeScopeKey) {
			return darnengine.WithEditorWayForward(err)
		}
		return fmt.Errorf("%w; %s", err, hubConfigWayForward)
	}

	c.env.Darn = darnDeps(location, c.runID, c.recipe, cfg.SwitchProfileTo)
	c.env.Darn.SwitchProfile = c.retireRunsBeforeSwitch(c.env.Darn.SwitchProfile)
	c.env.TaskChangedPaths = taskChangedPaths(location)
	if cfg.Dossier {
		c.env.EntryLabels = func() ([]string, error) { return nil, nil }
	}
	darnTable := func(told loomshed.DarnTold) (seatengine.Table, error) {
		gateFixed, err := writerFixerOn(c.recipe, darnWriteEngine, darnGateEntry, c.env.Setting, pairSlug)
		if err != nil {
			return seatengine.Table{}, err
		}
		// Only a writer whose gate has a cold fixer names the measuring call, so only its table needs a gate config.
		// An absent config rules nothing out, so the prompt then keeps the lines on a project that ran no test.
		gateCfg, err := gateslot.LoadConfig(dirs)
		gateCfgAbsent := errors.Is(err, gateslot.ErrConfigAbsent)
		if err != nil && (gateFixed || !gateCfgAbsent) {
			return seatengine.Table{}, err
		}
		// The call follows the hub's gate config, so the prompt names only a form that config can run.
		// On a hub that declares no tier, it names none.
		var measureCall string
		if gateFixed {
			measureCall, err = gateCfg.MeasureCall(darnWriteGateKey)
			if err != nil {
				return seatengine.Table{}, err
			}
		}
		labels, err := entryLabels(location)()
		if err != nil {
			return seatengine.Table{}, entryLabelsError{fmt.Errorf("the darn writer's prompt needs the entry's labels: %w; way forward: check that `lym board get <slug>` reads the run's entry, then re-step", err)}
		}
		followup, err := openFollowup(location)
		if err != nil {
			return seatengine.Table{}, entryLabelsError{fmt.Errorf("the darn writer's prompt needs the entry's follow-up note: %w; way forward: check that `lym board get <slug>` reads the run's entry, then re-step", err)}
		}
		boardCfg, err := boardengine.HubConfig(location.HubPath)
		if err != nil {
			return seatengine.Table{}, err
		}
		sealed, err := expectationSealed(location)
		if err != nil {
			return seatengine.Table{}, err
		}
		table, err := darnengine.DarnTable(darnengine.DarnInputs{
			StencilsDir:        stencilsDir,
			SpecsDir:           specsDir,
			WorktreeRoot:       location.WorktreePath(),
			AnchorPath:         location.AnchorPath(),
			FrictionDir:        frictionDir,
			Slug:               seedSlug(location.WorktreeName),
			DescriptionPath:    summaryparser.Path(loomengine.LandingDir(location)),
			DossierPath:        loomengine.DossierPath(location),
			DecisionRecordPath: loomengine.DiscussionDecisionRecord(location),
			StopMarkerPath:     shedrun.StopMarker(location, c.runID),
			PriorWork:          told.PriorWork,
			LanguageSkills:     c.languageSkills,
			SubagentModel:      subagentModel,
			GateFixed:          gateFixed,
			MeasureCall:        measureCall,
			Tier3TestCall:      gatecli.OneTestCall(gateCfg),
			ExpectationSealed:  sealed,
			BugEntry:           !cfg.Dossier && slices.Contains(labels, gateslot.BugLabel),
			EntryLabels:        labels,
			FollowupNote:       followup,
			Vocabulary:         boardCfg.Vocabulary(),

			NamesEmptyInvocations:   gateCfgAbsent || gateCfg.NamesEmptyInvocations(),
			ConditionStopMarkerPath: shedrun.ConditionStopMarker(location, c.runID),
			ProfileSwitchMarkerPath: shedrun.ProfileSwitchMarker(location, c.runID),
		}, cfg, registry)
		if err != nil {
			return seatengine.Table{}, err
		}
		return withProjectDirective(table, location, stencilsDir)
	}
	c.env.DarnTable = darnTable
	c.env.PreflightStencils = func() error {
		table, err := c.env.DarnTable(loomshed.DarnTold{})
		if err != nil {
			return preflightTableError(err)
		}
		if err := table.CheckMarkers(stencilsDir, c.shuttleCfg.Engine); err != nil {
			return err
		}
		// The table build above reads only the conditional passages that apply to the run now,
		// so each is read here for the run it may later apply to.
		for _, name := range darnengine.ConditionalPassageStencils() {
			if _, err := stencilstore.Read(stencilsDir, name); err != nil {
				return fmt.Errorf("read the darn writer's conditional stencil: %w", err)
			}
		}
		return nil
	}

	return nil
}

// retireRunsBeforeSwitch returns switchProfile preceded by setting aside the worktree's interrupted shuttle runs,
// so the writer that follows the switch starts a new session.
// When the runs cannot be set aside, the switch is not made.
func (c *loomCLI) retireRunsBeforeSwitch(switchProfile func(reason string) error) func(reason string) error {
	return func(reason string) error {
		if _, err := c.setAsideInterruptedRuns(); err != nil {
			return fmt.Errorf("set aside the interrupted shuttle runs before the profile switch: %w; way forward: clear what this names, then run \"lym loom resume\", which finishes the switch", err)
		}
		return switchProfile(reason)
	}
}

// expectationSealed reports whether the run at location holds the drift expectation its writer reads.
// A run with drift switched off holds none.
func expectationSealed(location *lymcwd.Location) (bool, error) {
	path := driftengine.NewPaths(location.AnchorPath()).Expected
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the sealed drift expectation %s: %w", path, err)
	}
	return true, nil
}

// entryLabelsError is a failed read of the labels or the follow-up note of the run's entry.
// Its message already ends in its own way forward.
type entryLabelsError struct{ error }

// Unwrap returns the read error the way forward was appended to.
func (e entryLabelsError) Unwrap() error { return e.error }

// preflightTableError wraps err, a failed build of the darn writer's table.
// A refusal of a stencil that a newer lym build wrote keeps its own way forward alone, since no config is at fault.
// So does a failed read of the run's entry.
// Any other build error gains the way forward that fixes the config or model spec it names.
func preflightTableError(err error) error {
	var newer *stencilstore.NewerBoardCopyError
	var labels entryLabelsError
	if errors.As(err, &newer) || errors.As(err, &labels) {
		return fmt.Errorf("build the darn writer table: %w", err)
	}
	return fmt.Errorf("build the darn writer table: %w; way forward: fix the config or model spec it names, then re-step", err)
}
