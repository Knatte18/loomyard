// landingdeps.go declares landingDeps, which builds a landingshed.Deps struct from every value run.go already resolved.
// landingDeps performs no I/O, so its drift-guard test in landingdeps_test.go stays at Tier 1.
// The test needs no hubforge fixture.

package loomcli

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/failuretrace"
	"github.com/Knatte18/loomyard/internal/fswatch"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hardenshed"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/mergeresolve"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/pawlengine"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// landingDeps assembles a landingshed.Deps from values already resolved by the caller (run.go).
// Every argument arrives already resolved, so this function does no I/O and returns no error.
//
// runner assigns directly into the mergeresolve.Shuttle field.
// *shuttleengine.Runner satisfies that interface, and internal/mergeresolve asserts it at compile time.
func landingDeps(
	l *lymcwd.Location,
	recipe string,
	geom websterengine.Geometry,
	taskBranch, parentBranch string,
	pushSkipped bool,
	registry modelspec.Registry,
	runner *shuttleengine.Runner,
	cfg landingshed.Config,
	parentName string,
	languageSkills []string,
	verifyWaitMark func(label string, start time.Time) error,
	stopConflictSession func() (string, error),
	verify verifySource,
	lock landingshed.ParentLockDeps,
) landingshed.Deps {
	// A recipe with no Plan-Write row has no plan, so only a run with one traces a failed verify to its cards.
	var traceFailure func(log, head string) (verifytree.FailureTrace, error)
	if recipeHasEngine(recipe, planWriteEngine) {
		traceFailure = failuretrace.NewTracer(l.WorktreePath(), l.AnchorPath(), geom.GateConfig)
	}
	// Only a pawl run lands a beam, so only its Finalize backstops the landing re-check.
	// The land check covers the members and pairs still working under the beam.
	var landBlockers func() ([]landingshed.LandBlocker, error)
	pullRequest := pullRequestDeps(l, parentBranch, pushSkipped, runner)
	if recipe == shedrun.RecipePawl {
		pullRequest.BeamRecord, pullRequest.DropBeamRecord = beamLandingRecordSeams(l, seedSlug(l.WorktreeName))
		// A beam's merged pull request lacks the commits that `lym beam ready` counts as lacking.
		// The commits it lacks never include a merge of the parent or a records-only commit.
		pullRequest.CommitsMissing = func(merged, _ string) ([]string, error) {
			return fabricengine.BeamCommitsPast(l, parentBranch, merged)
		}
		landBlockers = func() ([]landingshed.LandBlocker, error) {
			prime, err := primeOfHub(l)
			if err != nil {
				return nil, err
			}
			return pawlLandBlockers(prime, seedSlug(l.WorktreeName))()
		}
	}
	// Only a hardener run leaves a sandbox, so only its Finalize reaps one before it lands.
	var reap func() error
	if recipeHasEngine(recipe, hardenFixEngine) {
		reap = func() error {
			reapDeps, err := HardenReapDeps(l, loomshed.NameFinalize, hardenshed.ReapClear)
			if err != nil {
				return err
			}
			_, err = hardenshed.Reap(reapDeps)
			return err
		}
	}
	return landingshed.Deps{
		ParentName:          parentName,
		LanguageSkills:      languageSkills,
		WorktreeRoot:        l.WorktreePath(),
		TaskBranch:          taskBranch,
		ParentBranch:        parentBranch,
		DescriptionPath:     summaryparser.Path(loomengine.LandingDir(l)),
		StencilsDir:         geom.StencilsDir,
		ScratchDir:          loomengine.LoomScratchDir(l),
		RecordsDir:          loomengine.LoomDurableDir(l),
		KeptDir:             shedrun.KeptDir(l),
		PushSkipped:         pushSkipped,
		EscalateJudgedFirst: recipeIsLoom(recipe),
		OpenFabric: func() (*fabricengine.Fabric, error) {
			return fabricengine.Open(l)
		},
		OpenParentFabric: func() (*fabricengine.Fabric, error) {
			return fabricengine.OpenParent(l, parentBranch)
		},
		// CommitStatus commits loom's own phase-machine status file, which Shed rewrites on every producer transition.
		// The Shed.CommitStatus seam already keeps that file current on the ordinary path.
		// Both landing producers call this before they merge.
		// That protects the file only when a product wires Shed.CommitStatus as nil.
		//
		// The commit discards the (sha, committed) pair and returns the error alone.
		// A second call over an already-committed, clean path is therefore a no-op, not a failure.
		// The pathspec is shedrun.StatusRel(l, shedrun.SelfRunID).
		// It gains shedrun.KeptDirRel() when the kept directory holds a file.
		// It is never a hand-built join naming the _lym literal, which the Lymdirs Single-Declarer Invariant forbids.
		CommitStatus: func() error {
			_, _, err := commitRunStatus(l, seedSlug(l.WorktreeName))
			return err
		},
		CommitParentRecords: parentRecordsCommitter(l, seedSlug(l.WorktreeName)),
		Reconcile:           runReconciler(l, seedSlug(l.WorktreeName)),
		// RemoveFollowUp names the step that settles the run's batten record.
		// A stopped reason uses it when it sends the operator to remove the pair, and it reads the prime at call time.
		RemoveFollowUp: func() string {
			prime, err := primeOfHub(l)
			if err != nil {
				logger.Warn("loomcli: the hub's prime is unreadable, so a stopped reason names no follow-up of the removal", "cause", err)
				return ""
			}
			return pairteardown.FollowUpFor(prime, seedSlug(l.WorktreeName))
		},
		Slug: seedSlug(l.WorktreeName),
		// AdoptSubject is the beam's own slug for a pawl run, and the task's beam or `root` for any other.
		AdoptSubject: func() (string, error) {
			_, subject, err := ownerOfSubject(l, seedSlug(l.WorktreeName))
			return subject, err
		},
		// ParentHoldsTaskWork marks a Finalize past its parent-side merge, read over the prime and this pair.
		ParentHoldsTaskWork: func() (bool, error) {
			prime, err := primeOfHub(l)
			if err != nil {
				return false, err
			}
			return fabricengine.ParentHoldsTaskWork(fabricengine.NewRepoHandles(), prime, l, seedSlug(l.WorktreeName))
		},
		ParentOwner: parentOwner(l, seedSlug(l.WorktreeName)),
		// OwnedElsewhere pulls the board first, so a takeover another machine recorded is seen before the landing acts.
		OwnedElsewhere: func() (string, string, bool, error) {
			if err := boardengine.PullBolt(fabriclayout.BoardDir(l.HubPath)); err != nil {
				return "", "", false, err
			}
			owner, subject, err := ownerOfSubject(l, seedSlug(l.WorktreeName))
			if err != nil {
				return "", "", false, err
			}
			here, err := pairteardown.ThisMachine(l.HubPath)
			if err != nil {
				return "", "", false, err
			}
			return owner, subject, owner != "" && !here.Holds(owner), nil
		},
		HandOver:          runHandOver(l, seedSlug(l.WorktreeName)),
		LandLocally:       landLocally(l, seedSlug(l.WorktreeName)),
		ParentAheadByOwed: parentAheadByOwed(l),
		ParentPushState:   parentPushState(l),
		OwedPushWayForward: func() (string, error) {
			parent, err := landingParentTarget(l)
			if err != nil {
				return "", err
			}
			return parentFailedPushWayForward(parent, true)
		},
		// The pre-merge step probes the pair's merge state.
		// It aborts the row's own parked merge-in and stops the run's conflict sessions first.
		MergeState: func() (fabriclayout.MidMergeState, error) {
			return fabricengine.MidMerge(l)
		},
		AbortMerge: func() error {
			f, err := fabricengine.Open(l)
			if err != nil {
				return err
			}
			_, err = f.MergeAbort()
			return err
		},
		StopConflictSession: stopConflictSession,
		MergeInBasePath:     shedrun.MergeInBaseFile(l, shedrun.SelfRunID),
		RemoveLeftovers: func(base string) ([]string, error) {
			return fabricengine.RemoveIgnoredLeftovers(l, base)
		},
		// TaskHead reads the task branch's tip, never HEAD, which a batch's gate leaves detached.
		TaskHead: func() (string, error) {
			return gitrepo.New(l.WorktreePath()).RefSHA("refs/heads/" + taskBranch)
		},
		MemberDeps: memberLandingDeps(l, cfg, registry, runner),
		WriteLedgerLanding: func(slug, tip, records string) error {
			parent, err := landingParentTarget(l)
			if err != nil {
				return err
			}
			return writeLedgerLanding(parent, parentBranch, slug, tip, records)
		},
		RecordsToHold: func(records string) (string, error) {
			parent, err := landingParentTarget(l)
			if err != nil {
				return "", err
			}
			return oldestHeldRecords(l, seedSlug(l.WorktreeName), parent, records)
		},
		BuildChain: func(base string, links []fabricengine.ChainLink) (fabricengine.ChainResult, error) {
			f, err := fabricengine.Open(l)
			if err != nil {
				return fabricengine.ChainResult{}, err
			}
			return f.BuildLandingChain(base, links)
		},
		FirstParent: func(commit string) (string, error) {
			return gitrepo.New(l.WorktreePath()).ResolveSHA(commit + "^1")
		},
		Detach: landingshed.DetachDeps{
			WriteMarker:  func() error { return fabricengine.WriteDetachMarker(l, taskBranch) },
			RemoveMarker: func() error { return fabricengine.RemoveDetachMarker(l) },
			Checkout: func(commit string) error {
				f, err := fabricengine.Open(l)
				if err != nil {
					return err
				}
				return f.CheckoutDetached(commit)
			},
			Restore: func() error {
				f, err := fabricengine.Open(l)
				if err != nil {
					return err
				}
				return f.CheckoutBranch(taskBranch)
			},
		},
		// MarkTaskDone marks this worktree's board task done once its work has landed.
		// The landing package names no board path; this closure opens the hub's board.
		// The status is pushed before the closure returns, so the landing goes on only once origin holds the done mark.
		MarkTaskDone: func() error {
			board, err := boardengine.OpenHub(l.HubPath)
			if err != nil {
				return err
			}
			done := "done"
			return board.SetStatusPushed(seedSlug(l.WorktreeName), &done)
		},
		// RecordLanding records the landing commit in the prime's scratch for the batten run of this worktree's slug.
		// The run's dobby reads it there.
		RecordLanding: func(commit string, emptyDiff bool) error {
			prime, err := primeOfHub(l)
			if err != nil {
				return err
			}
			return shedrun.RecordLandedCommit(prime, seedSlug(l.WorktreeName), shedrun.LandedCommit{Commit: commit, EmptyDiff: emptyDiff})
		},
		// RecordLandedSize writes the size of the landed diff into the worktree's usage directory.
		// The landed record rides the run's last status commit.
		RecordLandedSize: func(from, to string) error {
			f, err := fabricengine.Open(l)
			if err != nil {
				return err
			}
			size, err := f.DiffSize(from, to)
			if err != nil {
				return err
			}
			return shedrun.WriteLandedSize(shedrun.UsageDir(l), shedrun.LandedSizeRecord{LinesAdded: size.LinesAdded, LinesDeleted: size.LinesDeleted, FilesChanged: size.FilesChanged})
		},
		// FindLanding and CommitTime read over the task pair, whose code repository holds the parent branch.
		FindLanding: func(keptTip string) (fabricengine.LandingSearch, error) {
			f, err := fabricengine.Open(l)
			if err != nil {
				return fabricengine.LandingSearch{}, err
			}
			return f.FindLanding(parentBranch, keptTip)
		},
		CommitTime: func(sha string) (time.Time, error) {
			f, err := fabricengine.Open(l)
			if err != nil {
				return time.Time{}, err
			}
			return f.CommitTime(sha)
		},
		IndexRowBase: indexRowBase(l, recipe),
		// ConfigChanges reads the task's changes to its per-worktree config files since its fork point.
		// A hub-wide module's file is never read: its worktree copy is not the one in force.
		ConfigChanges: func() (fabriclayout.ConfigChanges, error) {
			return fabricengine.ReadConfigChanges(l, taskBranch, parentBranch, perWorktreeConfigRels())
		},
		// Notify posts one orch notice as creel mail for the nearest live orch up the pair's beam chain, resolved at call time.
		// A destination with no orch strand recorded is not an error: the notice is logged instead.
		Notify: func(line string) error {
			_, err := orchcli.NotifyParent(l, loomProgram, line)
			return err
		},
		VerifyCommand:        verify.command,
		BaseCommand:          verify.baseCommand,
		GateTiers:            verify.gateTiers,
		GateRunsWhole:        verify.gateRunsWhole,
		GateNarrowingTrusted: verify.gateNarrowingTrusted,
		FailingTests:         failingTestsOf,
		TraceFailure:         traceFailure,
		VerifyDir:            verifytree.Dir(l.AnchorPath()),
		VerifyWaitMark:       verifyWaitMark,
		VerifyHold:           verifytree.NewPauseHold(runner.PauseGeometry(), holdsParentLock(lock.Store, l.WorktreeName)),
		Shuttle:              runner,
		EnginesRun:           runner.EnginesRun,
		// DriftVerdict and Rulings read the run's records at call time, so each renders what was recorded after bootstrap.
		DriftVerdict: func() (string, error) { return driftengine.Verdict(driftRecordsDeps(l)) },
		Rulings:      rulingsSection(loomengine.DiscussionDecisionRecord(l)),
		Registry:     registry,
		Config:       cfg,
		Lock:         lock,
		// The parent reads run over the task pair, opened at call time.
		ReadParentTips: parentTipsReader(l, parentBranch),
		HoldsWork: func(base, source string) (bool, error) {
			f, err := fabricengine.Open(l)
			if err != nil {
				return false, err
			}
			return f.HoldsWork(base, source)
		},
		ChangedPaths: func(from, to string) ([]string, error) {
			f, err := fabricengine.Open(l)
			if err != nil {
				return nil, err
			}
			return f.ChangedPaths(from, to)
		},
		MergeBase: func(ref string) (string, error) {
			f, err := fabricengine.Open(l)
			if err != nil {
				return "", err
			}
			return f.MergeBase(ref)
		},
		MergeRecordPath:    landingshed.MergeRecordPath(loomengine.LoomScratchDir(l)),
		DecisionRecordPath: runRecordOf(l, recipe).path,
		PlanDir:            fixerPlanDir(l, recipe),
		LineChange: func(from, to string) (fabriclayout.LineChange, error) {
			f, err := fabricengine.Open(l)
			if err != nil {
				return fabriclayout.LineChange{}, err
			}
			return f.LineChange(from, to)
		},
		IsTestFile: fixerTestFileMatcher(recipe, fixerPlanDir(l, recipe)),
		RowEntry: func(row string) (int, error) {
			status, _, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(l, shedrun.SelfRunID), shedrun.StatusLock(l, shedrun.SelfRunID))
			if err != nil {
				return 0, err
			}
			return rowEntry(status.History, row), nil
		},
		CodeReviewOff: codeBudgetZero(l, recipe),
		LandBlockers:  landBlockers,
		Reap:          reap,
		PullRequest:   pullRequest,
		// The task branch's remote-tracking ref is read without a fetch, so an absent one is no tip.
		TaskRemoteTip: func() (string, error) {
			tip, err := gitrepo.New(l.WorktreePath()).RefSHA("refs/remotes/origin/" + taskBranch)
			if errors.Is(err, gitrepo.ErrRefNotFound) {
				return "", nil
			}
			return tip, err
		},
		IsAncestor: func(sha, ref string) (bool, error) {
			f, err := fabricengine.Open(l)
			if err != nil {
				return false, err
			}
			return f.IsAncestor(sha, ref)
		},
		Queue: &landingqueue.Store{Dir: landingqueue.Dir(fabriclayout.BoltDir(l.HubPath)), Branch: parentBranch},
		Gather: landingshed.GatherDeps{
			Runs:  gatherRuns(l),
			Now:   time.Now,
			Sleep: sleepContext,
		},
		RecordsHead: func() (string, error) {
			return gitrepo.New(fabricengine.RecordsWorktree(l)).CurrentSHA()
		},
		NewestLanding: func() (string, bool, error) {
			return fabricengine.NewestLandingOf(l, parentBranch, seedSlug(l.WorktreeName))
		},
		MergesClean: func(ref string) (bool, error) {
			f, err := fabricengine.Open(l)
			if err != nil {
				return false, err
			}
			return f.MergesClean(taskBranch, ref)
		},
		DetachState: func() (fabricengine.DetachState, error) {
			return fabricengine.ReadDetachState(l)
		},
		Backstop: landingqueue.BackstopSeams{
			ParentHolds: func(commit string) (bool, error) {
				f, err := fabricengine.Open(l)
				if err != nil {
					return false, err
				}
				holds, err := f.IsAncestor(commit, "refs/heads/"+parentBranch)
				// A mover that died before the move leaves chain commits no ref names, which git prunes.
				if err != nil && !f.CommitExists(commit) {
					return false, nil
				}
				return holds, err
			},
			// The parent pair has the parent branch checked out, so its upstream is the branch's.
			// A branch with no upstream lacks every commit, and one whose tracking ref a fetch pruned lacks none.
			UpstreamLacks: func(commit string) (bool, error) {
				parent, err := landingParentTarget(l)
				if err != nil {
					return false, err
				}
				repo := gitrepo.New(parent.Location.WorktreePath())
				upstream, err := repo.UpstreamSHA()
				switch {
				case errors.Is(err, gitrepo.ErrNoUpstream):
					return true, nil
				case errors.Is(err, gitrepo.ErrRefNotFound):
					return false, nil
				case err != nil:
					return false, err
				}
				onUpstream, err := repo.IsAncestor(commit, upstream)
				return !onUpstream, err
			},
			// A hub with pushes skipped records no landing.
			WriteLanding: func(slug, tip, records string) error {
				if pushSkipped {
					return nil
				}
				parent, err := landingParentTarget(l)
				if err != nil {
					return err
				}
				return writeLedgerLanding(parent, parentBranch, slug, tip, records)
			},
		},
	}
}

// memberLandingDeps returns the builder of the landing seams of another run on this hub, from its pair's path.
// The run's branches, recipe and parent lock are read from that pair, as the run's own wiring reads them.
// Its reconcile judges alone, so a read of the run acts on nothing.
// cfg, registry and runner are the caller's own, since the seams are only read through.
func memberLandingDeps(l *lymcwd.Location, cfg landingshed.Config, registry modelspec.Registry, runner *shuttleengine.Runner) func(pairPath string) (landingshed.Deps, error) {
	return func(pairPath string) (landingshed.Deps, error) {
		member, err := lymcwd.ResolveWorktree(pairPath)
		if err != nil {
			return landingshed.Deps{}, fmt.Errorf("locate the pair at %s from %s: %w", pairPath, l.WorktreeName, err)
		}
		handle, err := fabricengine.Open(member)
		if err != nil {
			return landingshed.Deps{}, err
		}
		taskBranch, parentBranch, err := landingBranches(handle, member)
		if err != nil {
			return landingshed.Deps{}, err
		}
		seed, found, err := shedrun.ReadSeed(member, shedrun.SelfRunID)
		if err != nil {
			return landingshed.Deps{}, err
		}
		lock := parentLockDeps(member, shedrun.SelfRunID, shedrun.StatusFile(member, shedrun.SelfRunID), shedrun.StatusLock(member, shedrun.SelfRunID))
		deps := landingDeps(member, resolveSeedRecipe(seed, found), hubgeom.WebsterGeometry(member), taskBranch, parentBranch,
			fabricengine.EnvSyncOptions().SkipPush, registry, runner, cfg, "", nil, nil, nil, planVerifySource(member), lock)
		deps.Reconcile = judgeOnlyReconciler(member, seedSlug(member.WorktreeName))
		return deps, nil
	}
}

// beamLandingRecordSeams returns the seams that read and drop the pull request in the landing record of slug at l.
// The drop commits the landing directory in the beam's worktree, so the record leaves the tracked tree the beam branch carries.
func beamLandingRecordSeams(l *lymcwd.Location, slug string) (read func() (landingshed.BeamPullRequest, bool, error), drop func() error) {
	path, lockPath := loomengine.BeamLandingPath(l), loomengine.BeamLandingLockPath(l)
	read = func() (landingshed.BeamPullRequest, bool, error) {
		record, found, err := pawlengine.ReadLanding(path, lockPath, slug)
		if err != nil || !found || record.PullRequest == nil {
			return landingshed.BeamPullRequest{}, false, err
		}
		return landingshed.BeamPullRequest{Number: record.PullRequest.Number, URL: record.PullRequest.URL}, true, nil
	}
	drop = func() error {
		dropped, err := pawlengine.DropLandingPullRequest(path, lockPath, slug)
		if err != nil || !dropped {
			return err
		}
		_, _, err = fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), l, []string{loomengine.LandingDirRel()}, fmt.Sprintf("loom: drop the landed pull request from the landing record of %s", slug), fabricengine.EnvSyncOptions())
		return err
	}
	return read, drop
}

// pullRequestDeps assembles the PR-Review row's seams for the run of the worktree l.
// Each seam reads at call time, so a beam.yaml, run_settings or origin changed after bootstrap is read as it stands.
// SessionLive and RegisterSession read reed's strand table, which only the run's wiring holds, so the wiring fills them.
func pullRequestDeps(l *lymcwd.Location, parentBranch string, pushSkipped bool, runner *shuttleengine.Runner) landingshed.PullRequestDeps {
	return pullRequestDepsGuardedBy(newPrePushCheck(l, shedrun.SelfRunID), l, parentBranch, pushSkipped, runner)
}

// pullRequestDepsGuardedBy builds the PR-Review row's seams for l, with check as the pre-push check.
func pullRequestDepsGuardedBy(check prePushCheck, l *lymcwd.Location, parentBranch string, pushSkipped bool, runner *shuttleengine.Runner) landingshed.PullRequestDeps {
	slug := seedSlug(l.WorktreeName)
	return landingshed.PullRequestDeps{
		RecordPath:     shedrun.PullRequestRecord(l, shedrun.SelfRunID),
		RecordLockPath: shedrun.PullRequestRecordLock(l, shedrun.SelfRunID),
		CommitRecord:   pullRequestRecordCommitter(check, l),
		Mode:           pullRequestModeSeam(l),
		Sessions:       runner,
		MailAgent: func(strandName, line string) error {
			client, err := creelcli.NewProgramClient(l, loomProgram)
			if err != nil {
				return err
			}
			_, err = client.Post(strandName, line)
			return err
		},
		Origin: func() (landingshed.Origin, error) {
			f, err := fabricengine.Open(l)
			if err != nil {
				return landingshed.Origin{}, err
			}
			url, err := f.OriginURL()
			if err != nil {
				logger.Warn("loomcli: the task pair's origin URL is unreadable, reading the pair as having no origin", "worktree", l.WorktreeName, "cause", err)
				url = ""
			}
			tips, err := f.ReadParentTips(parentBranch, false)
			if err != nil {
				return landingshed.Origin{}, err
			}
			return landingshed.Origin{URL: url, Upstream: tips.Upstream != "", PushSkipped: pushSkipped}, nil
		},
		API: func(originURL string) (pullrequest.API, error) {
			client, err := pullrequest.Open(originURL)
			if err != nil {
				return nil, err
			}
			return client, nil
		},
		// PushTask passes the run's pre-push check first, whose stop is returned as the push's error.
		PushTask: check.guardedPush(func() error {
			return pushRidingOutBusyLock(func() error {
				prime, err := primeOfHub(l)
				if err != nil {
					return err
				}
				_, err = pairteardown.PushRun(prime, l, slug, pairteardown.RunPush{LockWait: fabriclayout.StatusPushLockWait, InsidePair: true})
				return err
			}, landingPushRetryPauses, time.Sleep, pushLockWaitPath(l), time.Now)
		}),
		// CommitsMissing reads over the task pair, whose repository holds the merged head once the pair has fetched it.
		// A pawl run replaces it with the beam's own reading, which the beam's landing wiring sets.
		CommitsMissing: func(merged, task string) ([]string, error) {
			f, err := fabricengine.Open(l)
			if err != nil {
				return nil, err
			}
			return f.CommitLog(merged, task)
		},
		// TaskHasCommits reports whether the task pair's HEAD holds a commit the local parent branch lacks.
		TaskHasCommits: func() (bool, error) {
			f, err := fabricengine.Open(l)
			if err != nil {
				return false, err
			}
			return f.HeadHoldsCommitsNotIn("refs/heads/" + parentBranch)
		},
		DirtyPaths: func() ([]string, error) { return verifytree.DirtyPaths(l.WorktreePath()) },
		// PauseCovered reports whether the pause record covers the slug; an unreadable record covers nothing.
		PauseCovered: func() (bool, error) { return pauseCovered(l)(slug), nil },
		Now:          time.Now,
		Sleep:        sleepContext,
		RecordChanges: func() (<-chan struct{}, func()) {
			return watchFileChanges(shedrun.PullRequestRecord(l, shedrun.SelfRunID), "the PR-Review wait")
		},
	}
}

// pullRequestRecordCommitter returns the seam that commits the run's pull request record to the pair's records.
// The seam commits the record's removal the same way.
// A change it commits is pushed with the pair's records and waits for the push.
// A push that is owed is logged and leaves the commit for the pair's next push; any other failed push is returned.
// It commits nothing while neither the file nor a tracked copy of it exists.
// A commit or push the pre-push check stops leaves the records local and returns nil.
func pullRequestRecordCommitter(check prePushCheck, l *lymcwd.Location) func() error {
	rel := shedrun.PullRequestRecordRel(l, shedrun.SelfRunID)
	slug := seedSlug(l.WorktreeName)
	commit := check.guardedCommit(func(msg string) (bool, error) {
		_, committed, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), l, []string{rel}, msg, fabricengine.EnvSyncOptions())
		return committed, err
	})
	push := check.guardedPush(func() error {
		prime, err := primeOfHub(l)
		if err != nil {
			return err
		}
		_, err = pairteardown.PushRun(prime, l, slug, pairteardown.RunPush{
			LockWait:     fabriclayout.StatusPushLockWait,
			TeardownWait: fabriclayout.StatusPushLockWait,
			InsidePair:   true,
		})
		return err
	})
	return func() error {
		hasContent, err := fabricengine.AnchoredPathHasContent(l, rel)
		if err != nil || !hasContent {
			return err
		}
		committed, err := commit(fmt.Sprintf("loom: pull request record for %s", seedSlug(l.WorktreeName)))
		if errors.Is(err, errPushStopped) {
			logger.Info("loomcli: the pull request record's commit was stopped; the records stay as they are", "error", err)
			return nil
		}
		if err != nil {
			return err
		}
		if !committed {
			return nil
		}
		err = push()
		switch {
		case errors.Is(err, errPushStopped):
			logger.Info("loomcli: the pull request record's push was stopped; its commit stays local", "error", err)
			return nil
		case fabricengine.IsPushOwed(err):
			logger.Warn("loomcli: the push of the pull request record is owed; the pair's next push carries it", "cause", err)
			return nil
		}
		return err
	}
}

// landingPushRetryPauses are the growing pauses between the attempts of a landing push whose push lock stays held.
// Another session's push holds the lock only while git runs,
// so the attempts ride out such contention for minutes before the row halts.
var landingPushRetryPauses = []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute}

// pushRidingOutBusyLock runs push, and while its error wraps fabricengine.ErrPushLockBusy, retries it.
// Each retry logs the error and sleeps the next of pauses first.
// It returns nil once a push lands, the first error that is no busy lock, and the last busy error once pauses run out.
// From the first busy lock until the retry ends, a wait record at waitPath names the wait.
// The record dates the wait from the start of the first push.
func pushRidingOutBusyLock(push func() error, pauses []time.Duration, sleep func(time.Duration), waitPath string, now func() time.Time) error {
	started := now()
	err := push()
	if !errors.Is(err, fabricengine.ErrPushLockBusy) {
		return err
	}
	writePushLockWait(waitPath, started)
	defer removePushLockWait(waitPath)
	for _, pause := range pauses {
		logger.Info("loomcli: the task branch push found the push lock held; retrying after a pause", "pause", pause, "cause", err)
		sleep(pause)
		err = push()
		if !errors.Is(err, fabricengine.ErrPushLockBusy) {
			return err
		}
	}
	return err
}

// watchFileChanges returns a channel that delivers a value whenever the file at path is created, written, renamed or removed, with the function that ends the watch.
// A change that lands while an earlier one is still undelivered is merged into it.
// When no watch can be opened it logs a Warn naming waiter and returns a nil channel, which leaves waiter on its timer.
func watchFileChanges(path, waiter string) (<-chan struct{}, func()) {
	dir := filepath.Dir(path)
	watcher, err := fswatch.Watch(dir, filepath.Base(path))
	if err != nil {
		logger.Warn("loom: a directory could not be watched, so its waiter polls", "waiter", waiter, "dir", dir, "error", err)
		return nil, func() {}
	}
	changed := make(chan struct{}, 1)
	go func() {
		for range watcher.Events() {
			select {
			case changed <- struct{}{}:
			default:
			}
		}
	}()
	stop := func() {
		if err := watcher.Close(); err != nil {
			logger.Debug("loom: closing a file watch failed", "waiter", waiter, "dir", dir, "error", err)
		}
	}
	return changed, stop
}

// pullRequestModeSeam returns the seam that reads beam.pull_request for the run of l, at call time.
// The lookup runs up the board's project chain from the run's entry to the prime, then the template.
// The run's own worktree's beam.yaml files and entry values apply first.
// A failed lookup's error names the file to fix.
func pullRequestModeSeam(l *lymcwd.Location) func() (string, error) {
	return func() (string, error) {
		prime, err := primeOfHub(l)
		if err != nil {
			return "", err
		}
		chain, err := hubgeom.TaskSettingChain(prime, seedSlug(l.WorktreeName))
		if err != nil {
			return "", err
		}
		return dobbyengine.LookupPullRequest(chain)
	}
}

// codeBudgetZero returns the seam that reports whether the Code-Perch is off for recipe, read at call time.
// The perch is off when the effective review budget is 0:
// loom.yaml's, or that of the run profile the task's risk level picks.
// It is also off when the recipe's Code-Review rows carry an entry gate that does not hold.
func codeBudgetZero(l *lymcwd.Location, recipe string) func() (bool, error) {
	return func() (bool, error) {
		cfg, err := loomengine.LoadConfig(fabricengine.ConfigDirs(l), "loom")
		if err != nil {
			return false, err
		}
		cfg, _, err = withHubRiskBudget(l, recipe, cfg)
		if err != nil {
			return false, err
		}
		if cfg.Caps(loomengine.PerchCode).Soft == 0 {
			return true, nil
		}
		gate, err := loomrecipe.CodePerchGate(recipe, shedrecipe.Env{
			Setting:      configreg.SettingLookup(fabricengine.ConfigDirs(l)),
			SettingKnown: configreg.CheckSettingKey,
			Resume:       "lym loom resume",
		})
		if err != nil || gate == nil {
			return false, err
		}
		holds, _, err := gate()
		return !holds, err
	}
}

// fixerPlanDir returns the plan directory the merge fixer reads.
// It is the run's plan directory on a recipe with a Plan-Write row, and "" on one with none.
func fixerPlanDir(l *lymcwd.Location, recipe string) string {
	if !recipeHasEngine(recipe, planWriteEngine) {
		return ""
	}
	return planparser.PlanDir(l.AnchorPath())
}

// fixerTestFileMatcher returns the test-file predicate the fixer's kind cap judges a path by.
// A recipe with no Plan-Write row has no plan and so no language, and matches a test file of any language row.
// A recipe with one parses the live plan at call time and matches a test file of the plan's language row.
// An absent `language:` reads as go.
// A plan that does not parse counts every file a test file, as a row with no test-file pattern does.
// The cap then over-covers.
func fixerTestFileMatcher(recipe, planDir string) func(path string) bool {
	if !recipeHasEngine(recipe, planWriteEngine) {
		return langtable.Shipped().IsAnyTestFile
	}
	return func(path string) bool {
		plan, err := planparser.ParsePlan(planDir)
		return err != nil || plan.IsTestFile(path)
	}
}

// rowEntry returns the history index just after the last entry made by a producer other than row.
// It returns 0 when row made every entry.
// Every entry the row adds while it is resumed keeps that index.
// An entry of the row reached again from another row gets a new one.
func rowEntry(history []shedengine.HistoryEntry, row string) int {
	for index := len(history) - 1; index >= 0; index-- {
		if history[index].Producer != row {
			return index + 1
		}
	}
	return 0
}

// parentTipsReader returns the parent-tip reader the landing and the darn rows share:
// it opens the task pair's fabric at call time and reads parentBranch's tips.
// When fetch is true, it fetches the remotes first.
func parentTipsReader(l *lymcwd.Location, parentBranch string) func(fetch bool) (fabriclayout.ParentTips, error) {
	return func(fetch bool) (fabriclayout.ParentTips, error) {
		f, err := fabricengine.Open(l)
		if err != nil {
			return fabriclayout.ParentTips{}, err
		}
		return f.ReadParentTips(parentBranch, fetch)
	}
}

// pauseCovered returns the parent lock store's Covered seam: whether the hub's pause record covers a slug at call time.
// A geometry or record that cannot be read covers nothing, so a corrupt file never freezes the lock queue.
func pauseCovered(l *lymcwd.Location) func(slug string) bool {
	return func(slug string) bool {
		geometry, err := hubgeom.PauseGeometry(l)
		if err != nil {
			logger.Warn("loomcli: pause geometry unreadable, treating the run as uncovered", "slug", slug, "cause", err)
			return false
		}
		coverage, err := pauserecord.ReadCoverage(geometry.RecordPath, slug, time.Now())
		if err != nil {
			logger.Warn("loomcli: pause record unreadable, treating the run as uncovered", "slug", slug, "cause", err)
			return false
		}
		return coverage.Covered
	}
}

// parentLockDeps builds the parent lock seams for the run runID of the worktree l.
// The store sits in the hub-level ephemeral tree, reached by path and never junctioned into a pair;
// The wait record lives in the run's scratch directory.
// The wait ends when the run status file's pause_after, read under its status lock, names the run's current producer:
// the lock-taking row waiting in the queue.
// The store reads the pause record to tell which slug a pause covers;
// an unreadable record covers nothing and logs one Warn.
func parentLockDeps(l *lymcwd.Location, runID, statusPath, statusLockPath string) landingshed.ParentLockDeps {
	return landingshed.ParentLockDeps{
		Store: &parentlock.Store{
			Dir:     parentlock.Dir(fabriclayout.BoltDir(l.HubPath)),
			Covered: pauseCovered(l),
		},
		Owner:    loopLockOwner(l, runID),
		WaitPath: parentlock.WaitRecordPath(loomengine.LoomScratchDir(l)),
		PauseRequested: func() (bool, error) {
			status, found, err := state.ReadJSON[shedengine.Status](statusPath, statusLockPath)
			if err != nil || !found {
				return false, err
			}
			return status.PauseAfter != "" && status.PauseAfter == status.CurrentProducer, nil
		},
	}
}

// holdsParentLock returns the function that reports whether a live parent lock of store is owned by slug.
// A verify hold reads it on every poll.
// A nil store reads not held, and an error of the store reads not held, logged once per distinct error.
func holdsParentLock(store *parentlock.Store, slug string) func() bool {
	var (
		mutex     sync.Mutex
		lastError string
	)
	return func() bool {
		if store == nil {
			return false
		}
		held, err := store.HeldBy(slug)
		mutex.Lock()
		defer mutex.Unlock()
		if err != nil {
			if err.Error() != lastError {
				lastError = err.Error()
				logger.Warn("loomcli: the parent locks cannot be listed, so the verify hold reads none held", "cause", err)
			}
			return false
		}
		lastError = ""
		return held
	}
}

// loopLockOwner returns the seam that names the parent lock's owner for the run runID of the worktree l.
// The process is the run's detached loop when its pid record names a live loop,
// so the lock follows the loop across its step children;
// otherwise it is the calling step process, so a step run outside a loop holds the lock only while it lives.
// The teardown's mark in the pid file names no loop.
func loopLockOwner(l *lymcwd.Location, runID string) func() (parentlock.Owner, error) {
	return func() (parentlock.Owner, error) {
		process := proc.SelfRecord()
		rec, found, err := shedverbs.ReadLoopPIDRecord(shedrun.LoopPIDFile(l, runID))
		if err != nil {
			logger.Warn("loomcli: loop pid record unreadable, taking the parent lock as the calling process", "cause", err)
		} else if found && rec.LoopID != shedverbs.TeardownLoopID && parentlock.ProcessAlive(rec.Loop.PID, rec.Loop.StartTime) {
			process = rec.Loop
		}
		owner := runLockIdentity(l, runID)
		owner.PID = process.PID
		owner.StartTime = process.StartTime
		return owner, nil
	}
}

// verifySource pairs the readers of the gate calls one recipe tells its verify gate and landing producers.
type verifySource struct {
	// command returns the call of the gate key a landing row runs, read each time it is called.
	command func(gateKey string) (string, error)
	// publishCommand returns the call of the `publish` gate, "" for an empty list.
	publishCommand func() (string, error)
	// baseCommand returns the call whose verified-tree entry every landing pass keeps.
	baseCommand func() (string, error)
	// gateTiers lists the tier numbers of a named gate, read from the hub's gate config at each call.
	gateTiers func(gate string) ([]int, error)
	// gateRunsWhole reports whether a named gate has scope all, read from the hub's gate config at each call.
	gateRunsWhole func(gate string) (bool, error)
	// gateNarrowingTrusted reports whether a narrowed gate may judge a change of paths.
	// It is read from the hub's gate config at each call.
	gateNarrowingTrusted func(paths []string) (bool, error)
}

// planVerifySource returns loom's verify source.
// It holds the call of any gate key a landing row names, and the fix rows' `code-burler-fix` call as the base command.
// Each reader loads the hub's gate config over the pair's config dirs each time it is called, never at construction:
// landingDeps runs at bootstrap, so a gate.yaml edit between two steps must take effect.
// A config or gate-key refusal is returned with its own way forward, not mapped to an empty command.
func planVerifySource(l *lymcwd.Location) verifySource {
	dirs := fabricengine.ConfigDirs(l)
	call := gateCallSource(dirs)
	return verifySource{
		command:              call,
		baseCommand:          func() (string, error) { return call("code-burler-fix") },
		gateTiers:            gateTiersLookup(dirs),
		gateRunsWhole:        gateRunsWholeLookup(dirs),
		gateNarrowingTrusted: gateNarrowingTrustedLookup(dirs),
	}
}

// parentRecordsCommitter returns the seam that commits the parent pair's own run records before the parent-side merge.
// The parent pair is resolved at call time, so a parent that came or went after bootstrap is read as it stands.
// A pair with no parent, and a parent whose run-records directory holds no file, commit nothing:
// git refuses a pathspec that matches nothing.
// slug names the landing run in the commit message.
func parentRecordsCommitter(l *lymcwd.Location, slug string) func() error {
	return func() error {
		parent, err := hubgeom.ResolveParent(l)
		if err != nil {
			return fmt.Errorf("resolve the parent pair: %w", err)
		}
		if parent.Worktree == "" {
			return nil
		}
		parentLocation, err := lymcwd.ResolveWorktree(fabricengine.WorktreePath(l, parent.Worktree))
		if err != nil {
			return fmt.Errorf("locate the parent pair %q: %w", parent.Worktree, err)
		}
		runsRoot := shedrun.RunsRootRel()
		if !shedrun.HoldsFile(filepath.Join(parentLocation.AnchorPath(), runsRoot)) {
			return nil
		}
		_, _, err = fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), parentLocation, []string{runsRoot}, loomengine.LandingCheckpointSubject(slug), fabricengine.EnvSyncOptions())
		return err
	}
}

// runReconciler returns the seam that judges the run slug against origin, by a run-scope origin reconcile of it.
// The prime is resolved at call time, and the seams come from pairteardown over it with the hub's options.
func runReconciler(l *lymcwd.Location, slug string) func() (fabriclayout.OriginReport, error) {
	return func() (fabriclayout.OriginReport, error) {
		prime, err := primeOfHub(l)
		if err != nil {
			return fabriclayout.OriginReport{}, err
		}
		teardown, err := pairteardown.New(prime)
		if err != nil {
			return fabriclayout.OriginReport{}, err
		}
		report, err := fabricengine.ReconcileOrigin(prime, fabriclayout.ReconcileScope{Run: slug}, teardown.OriginSeams(pairteardown.HubSeamOptions(prime)), fabricengine.ReconcileOptions{})
		return reportOfRun(report, slug), err
	}
}

// judgeOnlyReconciler returns the seam that judges the run slug against origin and acts on nothing:
// it fetches objects into no ref, moves no branch and tears nothing down.
func judgeOnlyReconciler(l *lymcwd.Location, slug string) func() (fabriclayout.OriginReport, error) {
	return func() (fabriclayout.OriginReport, error) {
		prime, err := primeOfHub(l)
		if err != nil {
			return fabriclayout.OriginReport{}, err
		}
		teardown, err := pairteardown.New(prime)
		if err != nil {
			return fabriclayout.OriginReport{}, err
		}
		report, err := fabricengine.ReconcileOrigin(prime, fabriclayout.ReconcileScope{Run: slug, JudgeOnly: true}, teardown.OriginSeams(pairteardown.HubSeamOptions(prime)), fabricengine.ReconcileOptions{})
		return reportOfRun(report, slug), err
	}
}

// parentOwner returns the seam that reads the owner of the parent of the run slug.
// The parent's slug is resolved from the pair's origin record,
// and its owner is read from the local board the run's reconcile left:
// the prime owner for the prime, and the parent pair's effective owner otherwise.
// A parent no other machine owns reads as owned here.
func parentOwner(l *lymcwd.Location, slug string) func() (landingshed.ParentOwnership, error) {
	return func() (landingshed.ParentOwnership, error) {
		here, err := machinename.ReadIdentity()
		if err != nil {
			return landingshed.ParentOwnership{}, err
		}
		prime, err := primeOfHub(l)
		if err != nil {
			return landingshed.ParentOwnership{}, err
		}
		parentOf := func(slug string) (string, error) {
			return hubgeom.ParentOf(prime, slug)
		}
		parentSlug, err := parentOf(slug)
		if err != nil {
			return landingshed.ParentOwnership{}, err
		}
		owners, err := boardengine.ReadOwners(fabriclayout.BoardDir(l.HubPath))
		if err != nil {
			return landingshed.ParentOwnership{}, err
		}
		owner := owners.Prime
		if parentSlug != "" {
			if owner, err = owners.Effective(parentSlug, parentOf); err != nil {
				return landingshed.ParentOwnership{}, err
			}
		}
		return landingshed.ParentOwnership{Slug: parentSlug, Owner: owner, Here: !boardengine.OwnedElsewhere(owner, owners.Registry, here)}, nil
	}
}

// parentPairLocation locates the parent pair the run of l merges into.
// It returns nil when the hub records no parent worktree for the run.
func parentPairLocation(l *lymcwd.Location) (*lymcwd.Location, error) {
	parent, err := hubgeom.ResolveParent(l)
	if err != nil {
		return nil, fmt.Errorf("resolve the parent pair: %w", err)
	}
	if parent.Worktree == "" {
		return nil, nil
	}
	location, err := lymcwd.ResolveWorktree(fabricengine.WorktreePath(l, parent.Worktree))
	if err != nil {
		return nil, fmt.Errorf("locate the parent pair %q: %w", parent.Worktree, err)
	}
	return location, nil
}

// runHandOver returns the seam that hands the run slug over to the machine owner now holds it.
// The takeover entry is the one origin's records hold for the run, or one made here when origin holds none yet.
// The hand-over covers the parent pair the run merged into, so a merge not yet pushed is archived and reset.
// The Finalize runs inside the task pair, so the hand-over leaves the pair for the parent's dobby to remove.
func runHandOver(l *lymcwd.Location, slug string) func(owner, subject string) error {
	return func(owner, subject string) error {
		prime, err := primeOfHub(l)
		if err != nil {
			return err
		}
		parent, err := parentPairLocation(l)
		if err != nil {
			return err
		}
		entry, found, err := fabricengine.ReadUpstreamTakeover(l, fabricengine.RecordsWorktree(l), slug)
		if err != nil {
			return err
		}
		if !found {
			entry = fabriclayout.TakeoverEntry{Machine: owner, Subject: subject, At: time.Now().UTC().Format(time.RFC3339)}
		}
		return pairteardown.HandOver(prime, slug, entry, pairteardown.RunPush{InsidePair: true, Parent: parent})
	}
}

// commitRunStatus commits loom's status file of the run slug in the records of l, with no push.
// It stages the kept directory beside the status file when that directory holds a file,
// so the commit a landing holds back carries the landing record and the index row.
func commitRunStatus(l *lymcwd.Location, slug string) (sha string, committed bool, err error) {
	paths := []string{shedrun.StatusRel(l, shedrun.SelfRunID)}
	if shedrun.HoldsFile(shedrun.KeptDir(l)) {
		paths = append(paths, shedrun.KeptDirRel())
	}
	return fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), l, paths, fmt.Sprintf("loom: status checkpoint for %s", slug), fabricengine.EnvSyncOptions())
}

// errNoParentPair is the failure of a landing step for a run whose hub records no parent pair.
var errNoParentPair = errors.New("loomcli: the hub records no parent pair for this run; way forward: re-create the parent pair, then run `lym loom resume`")

// landingParentTarget returns the pusher target of the parent branch that the run of l lands on.
func landingParentTarget(l *lymcwd.Location) (runpusher.Target, error) {
	prime, err := primeOfHub(l)
	if err != nil {
		return runpusher.Target{}, err
	}
	parent, err := parentPairLocation(l)
	if err != nil {
		return runpusher.Target{}, err
	}
	if parent == nil {
		return runpusher.Target{}, errNoParentPair
	}
	return runpusher.ParentTarget(prime, parent)
}

// parentLedgerKey returns the push ledger key under which the landings of the parent target are recorded.
func parentLedgerKey(parent runpusher.Target) pushledger.Key {
	if parent.Kind == runpusher.KindLanding {
		return pushledger.LandingKey
	}
	return pushledger.RecordsKey(fabricengine.RecordsWorktree(parent.Location))
}

// landLocally returns the seam that records the landing of the run slug, whose task pair is l, on its parent branch.
// The seam takes the landing's tip from its caller.
// It commits the run's status records and records the landing with that tip and the records commit it holds back.
// It then asks the pushers of the parent branch and of the pair to push at once.
// The pair's push lock is held across the commit and the record,
// so no push of the pair sends the commit before it is held back.
func landLocally(l *lymcwd.Location, slug string) func(tip string) error {
	return func(tip string) error {
		parent, err := landingParentTarget(l)
		if err != nil {
			return err
		}
		if err := recordHeldLanding(l, slug, parent, tip); err != nil {
			return err
		}
		pair := runpusher.Target{Location: l, Slug: slug, Pair: true}
		deps := runpusher.Deps{HubPath: l.HubPath, Key: pushledger.RecordsKey(fabricengine.RecordsWorktree(l))}
		if err := markPushNow(deps, pair); err != nil {
			return err
		}
		runpusher.RestartPusher(func() (bool, error) { return runpusher.Start(pair) }, l.WorktreePath())
		return nil
	}
}

// recordHeldLanding commits the status records of the run slug and records its landing on parent at tip.
// It holds the pair's push lock across both.
// A run recorded again keeps holding its earlier records commit while origin lacks it.
func recordHeldLanding(l *lymcwd.Location, slug string, parent runpusher.Target, tip string) error {
	// Read before the status commit, so a failed read leaves no commit that no landing holds back.
	branch, err := gitrepo.New(parent.Location.WorktreePath()).CurrentBranch()
	if err != nil {
		return fmt.Errorf("read the branch of the parent pair %s: %w", parent.Location.WorktreePath(), err)
	}
	release, err := fabricengine.HoldPairPushLock(l)
	if err != nil {
		return err
	}
	defer release()

	records, committed, err := commitRunStatus(l, slug)
	if err != nil {
		return err
	}
	if !committed {
		// A resume whose status is already committed holds back that commit.
		records, err = gitrepo.New(fabricengine.RecordsWorktree(l)).CurrentSHA()
		if err != nil {
			return fmt.Errorf("read the head of the records of %s: %w", l.WorktreePath(), err)
		}
	}
	records, err = oldestHeldRecords(l, slug, parent, records)
	if err != nil {
		return err
	}
	return writeLedgerLanding(parent, branch, slug, tip, records)
}

// writeLedgerLanding writes the push-ledger landing of the run slug on branch, the parent branch.
// parent is the parent pair's pusher target.
// tip is the commit the landing records on branch and records is the records commit it holds back from origin.
// A standing landing of the run is replaced.
// Every value is an argument, so a caller may record a run other than its own.
func writeLedgerLanding(parent runpusher.Target, branch, slug, tip, records string) error {
	now := time.Now()
	return runpusher.RecordLanding(parent, pushledger.Landing{Run: slug, Tip: tip, RecordsCommit: records, ParentBranch: branch, At: now}, now)
}

// oldestHeldRecords returns the records commit a new landing of the run slug on parent must hold.
// It reads the git facts of the run's standing landing and leaves the choice to loomcore.OldestHeldRecords.
func oldestHeldRecords(l *lymcwd.Location, slug string, parent runpusher.Target, records string) (string, error) {
	entry, _, err := pushledger.Read(l.HubPath, parentLedgerKey(parent))
	if err != nil {
		return "", err
	}
	facts := loomcore.HeldRecordsFacts{Records: records}
	if at := slices.IndexFunc(entry.Landings, func(landing pushledger.Landing) bool { return landing.Run == slug }); at >= 0 {
		facts.Earlier = entry.Landings[at].RecordsCommit
	}
	if facts.Earlier == "" {
		return records, nil
	}
	repo := gitrepo.New(fabricengine.RecordsWorktree(l))
	if facts.EarlierIsAncestorOfRecords, err = repo.IsAncestor(facts.Earlier, records); err != nil || !facts.EarlierIsAncestorOfRecords {
		return records, err
	}
	branch, err := repo.CurrentBranch()
	if err != nil {
		return "", err
	}
	upstream, tracked, err := repo.Upstream(branch)
	if err != nil {
		return "", err
	}
	facts.UpstreamTracked = tracked
	if tracked {
		if facts.EarlierOnOrigin, err = repo.IsAncestor(facts.Earlier, upstream); err != nil {
			return records, err
		}
	}
	return loomcore.OldestHeldRecords(facts), nil
}

// parentAheadByOwed returns the seam that reads the parent branch of the run of l.
// The seam reports whether that branch is ahead of origin by none but landing tips whose push is still owed.
func parentAheadByOwed(l *lymcwd.Location) func() (bool, error) {
	return func() (bool, error) {
		parent, err := landingParentTarget(l)
		if err != nil {
			return false, err
		}
		tips, err := pushledger.OwedTips(l.HubPath, parentLedgerKey(parent))
		if err != nil {
			return false, err
		}
		return fabricengine.AheadByOnly(parent.Location, tips)
	}
}

// parentPushState returns the seam that reads the state of the push the parent branch of the run of l owes.
func parentPushState(l *lymcwd.Location) func() (landingshed.ParentPush, error) {
	return func() (landingshed.ParentPush, error) {
		parent, err := landingParentTarget(l)
		if err != nil {
			return landingshed.ParentPush{}, err
		}
		tips, err := pushledger.OwedTips(l.HubPath, parentLedgerKey(parent))
		if err != nil {
			return landingshed.ParentPush{}, err
		}
		state := landingshed.ParentPush{Owed: len(tips) > 0}
		if state.Refused, err = runpusher.TargetRefused(parent); err != nil || !state.Refused {
			return state, err
		}
		state.WayForward, err = parentFailedPushWayForward(parent, false)
		return state, err
	}
}

// parentFailedPushWayForward returns the way forward of a failed-push record that stands for the parent target.
// With owed set it reads a record of a push still owed, and otherwise one of a refused push.
// The prime's target reads its code branch's record alone, and a beam pair's also its records branch's.
// It is empty when no such record stands.
func parentFailedPushWayForward(parent runpusher.Target, owed bool) (string, error) {
	codeBranch, err := gitrepo.New(parent.Location.WorktreePath()).CurrentBranch()
	if err != nil {
		return "", fmt.Errorf("read the branch of the parent pair %s: %w", parent.Location.WorktreePath(), err)
	}
	recordsBranch := ""
	if parent.Kind != runpusher.KindLanding {
		if recordsBranch, err = gitrepo.New(fabricengine.RecordsWorktree(parent.Location)).CurrentBranch(); err != nil {
			return "", fmt.Errorf("read the records branch of the parent pair %s: %w", parent.Location.WorktreePath(), err)
		}
	}
	records, err := fabricengine.ListFailedPushes(parent.Location.HubPath)
	if err != nil {
		return "", err
	}
	for _, record := range records {
		named := record.Repo == fabriclayout.RepoCode && record.Branch == codeBranch ||
			record.Repo == fabriclayout.RepoRecords && record.Branch == recordsBranch
		if named && fabricengine.IsPushOwed(&fabricengine.PushFailedError{Record: record}) == owed {
			return fabricengine.FailedPushWayForward(record), nil
		}
	}
	return "", nil
}

// reportOfRun returns report with its entries narrowed to the entry of slug.
// A run-scope report also classifies the parent pair, whose stop or end is not the run's own.
func reportOfRun(report fabriclayout.OriginReport, slug string) fabriclayout.OriginReport {
	own := report.Entries[:0:0]
	for _, entry := range report.Entries {
		if entry.Slug == slug {
			own = append(own, entry)
		}
	}
	report.Entries = own
	return report
}

// failingTestsOf returns the test identities of a failed verify's log as import path and test path, in first-seen order.
// Package and opaque identities name no test and are left out.
func failingTestsOf(log string) []verifytree.FailedTest {
	var tests []verifytree.FailedTest
	for _, failure := range websterengine.ParseVerifyFailures(log) {
		if failure.Kind != websterengine.FailureKindTest {
			continue
		}
		tests = append(tests, verifytree.FailedTest{
			Package: failure.Package,
			Test:    strings.TrimPrefix(failure.ID, failure.Package+"."),
		})
	}
	return tests
}

// driverWaitMark returns the callback landingshed marks the verify wait through.
// It is built over two seams, so a test needs no tmux:
// status reads reed's strand table and setMark sets or clears a strand's pane wait mark.
// The table is read at call time,
// and the mark goes on the driver strand only while that strand is live and not retiring;
// a strand that is gone, dead or replaced makes the call a logged no-op returning nil.
// A failure of either seam is returned for the gate to log.
func driverWaitMark(
	status func() (reedengine.StatusResult, error),
	setMark func(guid, label string, start time.Time) error,
) func(label string, start time.Time) error {
	return func(label string, start time.Time) error {
		result, err := status()
		if err != nil {
			return err
		}
		strand, found := findDriverStrand(result.Strands)
		if !found || !strand.Live || strand.Retiring {
			logger.Info("loomcli: no live driver strand to carry the verify wait mark", "label", label)
			return nil
		}
		return setMark(strand.GUID, label, start)
	}
}

// conflictSessionStopper returns the seam landingshed stops the run's conflict sessions through.
// It is built over two seams, so a test needs no tmux:
// status reads reed's strand table and stop ends one strand by guid.
// The table is read at call time.
// A strand is stopped when it is not retiring and its role is the conflict role or a numbered form of it,
// and it is either live or an own-window strand whose pane is present, such as one whose engine exited to its shell.
// The first stop that fails ends the pass and is returned with that strand's guid;
// a failed table read is returned with an empty guid,
// and a pass that stops every match, or finds none, returns an empty guid and nil.
func conflictSessionStopper(
	status func() (reedengine.StatusResult, error),
	stop func(guid string) error,
) func() (string, error) {
	return func() (string, error) {
		result, err := status()
		if err != nil {
			return "", err
		}
		for _, strand := range result.Strands {
			if !(strand.Live || strand.OwnWindow && strand.Present) || strand.Retiring {
				continue
			}
			name, err := agentname.Parse(strand.Name)
			if err != nil || !agentname.MatchesRole(name.Role, mergeresolve.ConflictRole) {
				continue
			}
			if err := stop(strand.GUID); err != nil {
				return strand.GUID, err
			}
		}
		return "", nil
	}
}

// perWorktreeConfigRels returns the anchor-relative config file of every module that is not hub-wide.
func perWorktreeConfigRels() []string {
	var rels []string
	for _, m := range configreg.Modules() {
		if !m.HubWide {
			rels = append(rels, configengine.ConfigFileRel(m.Name))
		}
	}
	return rels
}
