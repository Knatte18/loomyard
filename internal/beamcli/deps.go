// deps.go fills the verb dependency structs over a real hub.
// It covers the board, the run status, the ready record, the landing, the review budget and the change description.

package beamcli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/pawlengine"
	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/reviewbudget"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// hubCreateDeps fills createDeps over the hub the prime belongs to.
func hubCreateDeps(prime *lymcwd.Location) (createDeps, error) {
	config, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(prime))
	if err != nil {
		return createDeps{}, err
	}
	topology := fabricengine.NewTopology(config)
	boardDir := fabriclayout.BoardDir(prime.HubPath)

	return createDeps{
		PrimeName:  prime.WorktreeName,
		Machine:    machinename.Name,
		Identity:   machinename.ReadIdentity,
		ReadOwners: func() (boardengine.Owners, error) { return boardengine.ReadOwners(boardDir) },
		ParentOf: func(slug string) (string, error) {
			return hubgeom.ParentOf(prime, slug)
		},
		ParentBeam: func(slug string) (string, error) {
			tasks, err := boardengine.ReadTasks(boardDir)
			if err != nil {
				return "", err
			}
			return boardengine.ParentBeam(tasks, slug), nil
		},
		PairPresent: func(slug string) bool { return pairWorktreePresent(prime, slug) },
		BranchOnOrigin: func(slug string) (bool, error) {
			return topology.TaskBranchOnOrigin(prime, slug)
		},
		SetOwners: func(req boardengine.OwnerRequest) (boardengine.OwnerWrite, error) {
			identity, err := boardengine.EnsureIdentity()
			if err != nil {
				return boardengine.OwnerWrite{}, err
			}
			req.Identity, req.Machine = identity, identity.Name
			return boardengine.SetOwners(boardDir, req)
		},
		RunStatus: func(slug string) (shedengine.State, bool, error) {
			status, found, err := state.ReadJSON[shedengine.Status](battencli.StatusFile(prime, slug), shedrun.StatusLock(prime, slug))
			if errors.Is(err, fs.ErrNotExist) {
				return "", false, nil
			}
			return status.State, found, err
		},
		ClearMotifRun: func(slug string) (bool, error) {
			return battencli.ClearMotifRun(prime, slug)
		},
		StartRun: func(slug, anchor string) (map[string]any, error) {
			return battencli.StartFirstPass(prime, slug, battencli.FirstPassOptions{Anchor: anchor})
		},
		ResolveAccount: func(slug string) error { return resolveBeamAccount(prime, slug) },
		OrchDown:       func(slug string) (bool, error) { return beamOrchDown(prime, slug) },
		WorktreePath:   func(slug string) string { return fabricengine.WorktreePath(prime, slug) },
	}, nil
}

// resolveBeamAccount resolves afresh the Claude account the orch of the beam slug runs under.
// It drops any row an earlier worktree of the slug left.
// It then refuses a setting that resolves to no account this machine can run on.
// A beam whose pair is not made yet has no files of its own, so its account is the nearest beam.account above it.
// An engine without the account capability resolves nothing.
func resolveBeamAccount(prime *lymcwd.Location, slug string) error {
	worktree := shuttleengine.Worktree{
		Name:       slug,
		Kind:       shuttleengine.WorktreeBeam,
		AccountDir: fabriclayout.ClaudeAccountsDir(prime.HubPath),
		Account: func(string) (shuttleengine.WorktreeAccount, error) {
			chain, err := hubgeom.TaskSettingChain(prime, slug)
			if err != nil {
				return shuttleengine.WorktreeAccount{}, err
			}
			// A head with no worktree here has no anchor, so the lookup reads no files of it.
			chain.Places[0].Entry, chain.Places[0].Absent = false, false
			value, place, err := dobbyengine.LookupOrchAccount(chain)
			if err != nil {
				return shuttleengine.WorktreeAccount{}, err
			}
			return shuttleengine.WorktreeAccount{Value: value, Place: place}, nil
		},
	}
	keeper, ok := shuttleengines.AccountKeeper(fabricengine.ConfigDirs(prime), worktree)
	if !ok {
		return nil
	}
	if err := keeper.DropAccount(); err != nil {
		return fmt.Errorf("drop the Claude account row %q still holds before resolving it afresh: %w", slug, err)
	}
	return keeper.CheckAccount()
}

// hubLandDeps fills landDeps over the hub the prime belongs to.
func hubLandDeps(prime *lymcwd.Location) landDeps {
	beamOf := func(slug string) (*lymcwd.Location, error) {
		return lymcwd.ResolveWorktree(fabricengine.WorktreePath(prime, slug))
	}
	// beamOrigin returns the beam's location with the origin record of its pair.
	beamOrigin := func(slug string) (*lymcwd.Location, fabriclayout.Origin, error) {
		beam, err := beamOf(slug)
		if err != nil {
			return nil, fabriclayout.Origin{}, err
		}
		origin, found, err := fabricengine.ReadOriginFor(prime, slug)
		if err != nil {
			return nil, fabriclayout.Origin{}, err
		}
		if !found {
			return nil, fabriclayout.Origin{}, fmt.Errorf("the pair of the beam %s has no readable origin record; way forward: run `lym fabric reconcile` to restore its records worktree, then run the verb again", slug)
		}
		return beam, origin, nil
	}
	// beamAndParent returns the beam's location with the parent branch its origin record names.
	beamAndParent := func(slug string) (*lymcwd.Location, string, error) {
		beam, origin, err := beamOrigin(slug)
		if err != nil {
			return nil, "", err
		}
		return beam, origin.ParentBranch, nil
	}
	// openAPI opens the pull request API of the repository originURL names.
	openAPI := func(originURL string) (pullrequest.API, error) {
		client, err := pullrequest.Open(originURL)
		if err != nil {
			return nil, err
		}
		return client, nil
	}
	// beamSideFacts reads the beam pair's origin facts, branch and parent branch, and leaves the API unopened.
	beamSideFacts := func(slug string) (beamPullRequestSide, error) {
		beam, parentBranch, err := beamAndParent(slug)
		if err != nil {
			return beamPullRequestSide{}, err
		}
		pair, err := fabricengine.Open(beam)
		if err != nil {
			return beamPullRequestSide{}, err
		}
		url, err := pair.OriginURL()
		if err != nil {
			logger.Warn("beamcli: the beam pair's origin URL is unreadable, reading the pair as having no origin", "beam", slug, "cause", err)
			url = ""
		}
		tips, err := pair.ReadParentTips(parentBranch, false)
		if err != nil {
			return beamPullRequestSide{}, err
		}
		branch, err := pair.CurrentBranch()
		if err != nil {
			return beamPullRequestSide{}, err
		}
		return beamPullRequestSide{
			Origin:       landingshed.Origin{URL: url, Upstream: tips.Upstream != "", PushSkipped: fabricengine.EnvSyncOptions().SkipPush},
			Branch:       branch,
			ParentBranch: parentBranch,
		}, nil
	}
	// beamParentTips opens the beam's pair and returns it with its HEAD and the parent branch's tips.
	// Origin decides: the upstream tip is read after a fetch under the remote-refs lock if upstream is set and pushes run.
	// The tips are the local tip and that upstream tip, each left out when absent.
	// A tent gets no fetch, which would write the code store:
	// a tented `ready` or `merge-parent` judges on tracking refs as old as the last fetch outside the tent.
	beamParentTips := func(slug string) (*fabricengine.Fabric, string, []string, error) {
		beam, parentBranch, err := beamAndParent(slug)
		if err != nil {
			return nil, "", nil, err
		}
		pair, err := fabricengine.Open(beam)
		if err != nil {
			return nil, "", nil, err
		}
		tips, err := pair.ReadParentTips(parentBranch, false)
		if err != nil {
			return nil, "", nil, err
		}
		if tips.Upstream != "" && !fabricengine.EnvSyncOptions().SkipPush && !tenting.Inside() {
			if tips, err = pair.ReadParentTips(parentBranch, true); err != nil {
				return nil, "", nil, err
			}
		}
		head, err := pair.HeadSHA()
		if err != nil {
			return nil, "", nil, err
		}
		var present []string
		for _, tip := range []string{tips.Local, tips.Upstream} {
			if tip != "" {
				present = append(present, tip)
			}
		}
		return pair, head, present, nil
	}
	return landDeps{
		Machine:  machinename.Name,
		Identity: machinename.ReadIdentity,
		Tented:   tenting.Inside,
		ReadOwners: func() (boardengine.Owners, error) {
			return boardengine.ReadOwners(fabriclayout.BoardDir(prime.HubPath))
		},
		ParentOf: func(slug string) (string, error) {
			return hubgeom.ParentOf(prime, slug)
		},
		PairPresent: func(slug string) bool { return pairWorktreePresent(prime, slug) },
		OriginRecord: func(slug string) (fabriclayout.Origin, bool, error) {
			return fabricengine.ReadOriginFor(prime, slug)
		},
		ChildStatus: func(slug string) (shedengine.Status, bool, error) {
			beam, err := beamOf(slug)
			if err != nil {
				return shedengine.Status{}, false, err
			}
			statusPath := shedrun.StatusFile(beam, shedrun.SelfRunID)
			if _, err := os.Stat(statusPath); errors.Is(err, fs.ErrNotExist) {
				return shedengine.Status{}, false, nil
			}
			lockPath := shedrun.StatusLock(beam, shedrun.SelfRunID)
			if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
				return shedengine.Status{}, false, err
			}
			return state.ReadJSON[shedengine.Status](statusPath, lockPath)
		},
		RunID: func(slug string) (string, error) {
			beam, err := beamOf(slug)
			if err != nil {
				return "", err
			}
			seed, found, err := shedrun.ReadSeed(beam, shedrun.SelfRunID)
			switch {
			case err != nil:
				return "", err
			case !found || seed.StartedAt == "":
				return "", fmt.Errorf("the pawl run of %s has no seed start time", slug)
			}
			return seed.StartedAt, nil
		},
		Ready: func(slug string) (bool, error) {
			beam, err := beamOf(slug)
			if err != nil {
				return false, err
			}
			return pawlengine.ReadyFor(loomengine.BeamReadyPath(beam), loomengine.BeamReadyLockPath(beam), slug)
		},
		MarkReady: func(slug string, record pawlengine.ReadyRecord) (string, error) {
			beam, err := beamOf(slug)
			if err != nil {
				return "", err
			}
			path := loomengine.BeamReadyPath(beam)
			flagged, err := pawlengine.ReadyFor(path, loomengine.BeamReadyLockPath(beam), slug)
			if err != nil {
				return "", err
			}
			if !flagged {
				if err := pawlengine.WriteReady(path, loomengine.BeamReadyLockPath(beam), record); err != nil {
					return "", err
				}
			}
			_, _, err = fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), beam, []string{loomengine.LandingDirRel()}, fmt.Sprintf("beam: %s is ready to merge", slug), fabricengine.EnvSyncOptions())
			return path, err
		},
		Refusal: func(slug string) error { return battencli.BeamLandRefusal(prime, slug) },
		WriteRequest: func(slug string, req pawlengine.LandRequest) (string, error) {
			beam, err := beamOf(slug)
			if err != nil {
				return "", err
			}
			paths := hubgeom.PawlPaths(beam)
			return paths.LandRequest, pawlengine.WriteLandRequest(paths, req)
		},
		Now: time.Now,
		Tasks: func() ([]boardengine.Task, error) {
			return boardengine.ReadTasks(fabriclayout.BoardDir(prime.HubPath))
		},
		// The board gives a new task the draft status, so the filing releases it with a second write.
		// The writes carry no strand name, so the run-agent task guard does not judge them.
		FileTask: func(fields map[string]any) error {
			board, err := boardengine.OpenHub(prime.HubPath)
			if err != nil {
				return err
			}
			task, err := board.UpsertTask(fields)
			if err != nil {
				return err
			}
			if err := board.SetStatus(task.Slug, nil); err != nil {
				return fmt.Errorf("the task %s was created but not released and stands as a draft with no run: remove it with `lym board remove %s` before filing again: %w", task.Slug, task.Slug, err)
			}
			return nil
		},
		HeldSlugs: func() ([]string, error) {
			runs, err := shedrun.RunIDs(prime)
			if err != nil {
				return nil, err
			}
			branches, err := fabricengine.TaskBranchSlugs(prime, "")
			if err != nil {
				return nil, err
			}
			return append(runs, branches...), nil
		},
		// The budget is the prime's loom config, the hub's own, which no run profile reaches.
		CodeReviewCaps: func() (reviewbudget.Caps, error) {
			hubgeom.ReconcileBeforeLoad(prime)
			cfg, err := loomengine.LoadConfig(fabricengine.ConfigDirs(prime), "loom")
			if err != nil {
				return reviewbudget.Caps{}, err
			}
			return cfg.Caps(loomengine.PerchCode), nil
		},
		DraftDescription: func(slug string) (string, error) {
			beam, parentBranch, err := beamAndParent(slug)
			if err != nil {
				return "", err
			}
			draft := beamDraftDeps(beam, slug, parentBranch)
			if err := landingshed.DraftBeamDescription(draft); err != nil {
				return "", err
			}
			return draft.DescriptionPath, nil
		},
		// The stamp runs inside the description's own commit, after the description validated.
		// One commit then holds both files, and a refused description stamps nothing.
		// A repeat commit over an unchanged directory is a no-op.
		RecordDescription: func(slug, from string, at time.Time) (string, error) {
			beam, err := beamOf(slug)
			if err != nil {
				return "", err
			}
			path := summaryparser.Path(loomengine.LandingDir(beam))
			commit := func() error {
				stamp := func(rec *pawlengine.LandingRecord) error {
					rec.DescribedAt = at
					return nil
				}
				if err := pawlengine.UpdateLanding(loomengine.BeamLandingPath(beam), loomengine.BeamLandingLockPath(beam), slug, stamp); err != nil {
					return err
				}
				_, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), beam, []string{loomengine.LandingDirRel()}, fmt.Sprintf("beam: change description for %s", slug), fabricengine.EnvSyncOptions())
				return err
			}
			cfg, err := landingshed.LoadConfig(fabricengine.ConfigDirs(beam), "landing")
			if err != nil {
				return "", err
			}
			record := func() error { return landingshed.RecordBeamDescription(slug, path, cfg.ForbiddenTerms(), commit) }
			if from != "" {
				record = func() error {
					return landingshed.ReplaceBeamDescription(slug, from, path, cfg.ForbiddenTerms(), commit)
				}
			}
			if err := record(); err != nil {
				return "", err
			}
			return path, nil
		},
		// The API opens only if the origin allows a pull request; a missing origin fact reaches the verb as a refusal naming it.
		PullRequestSide: func(slug string) (beamPullRequestSide, error) {
			side, err := beamSideFacts(slug)
			if err != nil {
				return beamPullRequestSide{}, err
			}
			// A failure to open the API is recorded on the side,
			// so a verb that needs no API, such as `ready` for a beam with none recorded, is not stopped by an unusable token.
			if landingshed.OriginMissing(side.Origin) == "" {
				side.API, side.APIErr = openAPI(side.Origin.URL)
			}
			return side, nil
		},
		PushBeam: func(slug string) (string, error) {
			beam, err := beamOf(slug)
			if err != nil {
				return "", err
			}
			// A push capped below an unsettled landing would leave origin's branch short of the head returned here.
			landings, err := pushledger.OwedTips(prime.HubPath, pushledger.RecordsKey(fabricengine.RecordsWorktree(beam)))
			if err != nil {
				return "", err
			}
			unrecorded, err := fabricengine.UnsettledLandings(beam)
			if err != nil {
				return "", err
			}
			if len(landings) > 0 || len(unrecorded) > 0 {
				return "", fmt.Errorf("%w: the beam %s carries a landing its parent push has not settled, so nothing was pushed; way forward: wait for the beam's parent push, or run the step its refused-push record names, then rerun `lym beam pr`", errBeamHoldsLandings, slug)
			}
			// A beam verb may run inside the beam's pair, so a hand-over leaves the pair for the parent's dobby to remove.
			push := pairteardown.RunPush{LockWait: fabriclayout.StatusPushLockWait, InsidePair: true}
			if _, err := pairteardown.PushRun(prime, beam, slug, push); err != nil {
				return "", err
			}
			pair, err := fabricengine.Open(beam)
			if err != nil {
				return "", err
			}
			return pair.HeadSHA()
		},
		// The read matches Finalize's, so every verb that judges an empty beam judges it alike, records-only commits counted.
		BeamHasCommits: func(slug string) (bool, error) {
			beam, parentBranch, err := beamAndParent(slug)
			if err != nil {
				return false, err
			}
			pair, err := fabricengine.Open(beam)
			if err != nil {
				return false, err
			}
			return pair.HeadHoldsCommitsNotIn("refs/heads/" + parentBranch)
		},
		BeamHead: func(slug string) (string, error) {
			beam, err := beamOf(slug)
			if err != nil {
				return "", err
			}
			pair, err := fabricengine.Open(beam)
			if err != nil {
				return "", err
			}
			return pair.HeadSHA()
		},
		// The lookup runs up the board's project chain from the beam to the prime, as for a run landing the beam.
		// The beam's own worktree's beam.yaml files apply first.
		PullRequestMode: func(slug string) (string, bool, error) {
			chain, err := hubgeom.TaskSettingChain(prime, slug)
			if err != nil {
				return "", false, err
			}
			mode, err := dobbyengine.LookupPullRequest(chain)
			if err != nil {
				return "", false, err
			}
			side, err := beamSideFacts(slug)
			if err != nil {
				return "", false, err
			}
			required, err := parentRuleRequired(context.Background(), side.Origin, side.ParentBranch, openAPI)
			return mode, required, err
		},
		Sleep: func(ctx context.Context, d time.Duration) error {
			timer := time.NewTimer(d)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
				return nil
			}
		},
		ParentUnmerged: func(slug string) (bool, error) {
			pair, head, tips, err := beamParentTips(slug)
			if err != nil {
				return false, err
			}
			for _, tip := range tips {
				held, err := pair.IsAncestor(tip, head)
				if err != nil {
					return false, err
				}
				if !held {
					return true, nil
				}
			}
			return false, nil
		},
		ParentConflicts: func(slug string) (bool, error) {
			pair, _, tips, err := beamParentTips(slug)
			if err != nil {
				return false, err
			}
			for _, tip := range tips {
				conflicts, err := pair.ConflictsWith(tip)
				if err != nil {
					return false, err
				}
				if conflicts {
					return true, nil
				}
			}
			return false, nil
		},
		DescriptionFindings: func(slug string) ([]string, error) {
			beam, err := beamOf(slug)
			if err != nil {
				return nil, err
			}
			cfg, err := landingshed.LoadConfig(fabricengine.ConfigDirs(beam), "landing")
			if err != nil {
				return nil, err
			}
			return descriptionFindings(summaryparser.Path(loomengine.LandingDir(beam)), cfg.ForbiddenTerms())
		},
		// A pawl run's Finalize reads merged pull requests through this list, so ready and Finalize agree on what one lacks.
		MergedLacks: func(slug, mergedHead string) ([]string, error) {
			beam, parentBranch, err := beamAndParent(slug)
			if err != nil {
				return nil, err
			}
			return fabricengine.BeamCommitsPast(beam, parentBranch, mergedHead)
		},
		Landing: func(slug string) (pawlengine.LandingRecord, bool, error) {
			beam, err := beamOf(slug)
			if err != nil {
				return pawlengine.LandingRecord{}, false, err
			}
			return pawlengine.ReadLanding(loomengine.BeamLandingPath(beam), loomengine.BeamLandingLockPath(beam), slug)
		},
		WriteLanding: func(slug string, mutate func(rec *pawlengine.LandingRecord) error) error {
			beam, err := beamOf(slug)
			if err != nil {
				return err
			}
			if err := pawlengine.UpdateLanding(loomengine.BeamLandingPath(beam), loomengine.BeamLandingLockPath(beam), slug, mutate); err != nil {
				return err
			}
			_, _, err = fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), beam, []string{loomengine.LandingDirRel()}, fmt.Sprintf("beam: record the pull request of %s", slug), fabricengine.EnvSyncOptions())
			return err
		},
		Description: func(slug string) (string, string, error) {
			beam, err := beamOf(slug)
			if err != nil {
				return "", "", err
			}
			summary, err := summaryparser.Parse(summaryparser.Path(loomengine.LandingDir(beam)))
			if err != nil {
				return "", "", err
			}
			return summary.Title, strings.TrimSpace(summary.Body), nil
		},
	}
}

// beamDraftDeps builds the draft writer's deps over the beam pair at location.
// slug names the beam's board entry, and parentBranch is the branch the beam lands on.
// Every closure reads on demand and opens nothing at build time.
// Commits lists the beam's line without the records-only commits,
// so a draft lists neither the description's own commits nor the run's status commits.
// An empty parentBranch, a pair with no origin record, is refused when the beam's commits are read.
func beamDraftDeps(location *lymcwd.Location, slug, parentBranch string) landingshed.BeamDraftDeps {
	return landingshed.BeamDraftDeps{
		Slug:            slug,
		DescriptionPath: summaryparser.Path(loomengine.LandingDir(location)),
		Entry: func() (string, string, error) {
			board, err := boardengine.OpenHub(location.HubPath)
			if err != nil {
				return "", "", err
			}
			task, found, err := board.GetTask(slug)
			if err != nil {
				return "", "", err
			}
			if !found {
				return "", "", fmt.Errorf("the board holds no entry %q; way forward: restore the entry with \"lym board upsert\", then run \"lym beam describe %s --draft\" again", slug, slug)
			}
			return task.Title, task.Brief, nil
		},
		Commits: func() ([]landingshed.BeamCommit, error) {
			line, err := fabricengine.BeamLineCommits(location, parentBranch)
			if err != nil {
				return nil, err
			}
			var commits []landingshed.BeamCommit
			for _, commit := range line {
				if !commit.RecordsOnly {
					commits = append(commits, landingshed.BeamCommit{SHA: commit.SHA, Message: commit.Message, Committed: commit.Committed})
				}
			}
			return commits, nil
		},
	}
}

// descriptionFindings lists the findings of the change description at path as their error texts, none when it is valid.
// A missing file is a finding, and so is a line that one of forbidden matches.
func descriptionFindings(path string, forbidden []*regexp.Regexp) ([]string, error) {
	findings, err := summaryparser.ValidateDescription(path, forbidden)
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, finding := range findings {
		lines = append(lines, finding.Error())
	}
	return lines, nil
}

// pairWorktreePresent reports whether this machine holds the worktree of slug's pair.
func pairWorktreePresent(prime *lymcwd.Location, slug string) bool {
	info, err := os.Stat(fabricengine.WorktreePath(prime, slug))
	return err == nil && info.IsDir()
}
