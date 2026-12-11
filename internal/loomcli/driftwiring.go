// driftwiring.go builds the seams the Drift rows use:
// the run status, git facts, records commit, the expect and judge agents' tables, and the capture and compare runs.
// Every seam opens the fabric or reads a file on demand, since wire also runs for status and pause.

package loomcli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

const (
	// driftCaptureRecordWait bounds how long a detached capture start waits for its child's running record.
	driftCaptureRecordWait = 30 * time.Second
	// driftCaptureRecordPoll is the interval a detached capture start reads that record at.
	driftCaptureRecordPoll = 50 * time.Millisecond
	// driftCaptureLockRetry bounds how long a capture retries a capture lock a reader's probe holds.
	driftCaptureLockRetry = 2 * time.Second
	// driftCompareLockRetry bounds how long a compare retries a compare marker a reader's probe holds.
	driftCompareLockRetry = 2 * time.Second
)

// driftTables carries the values the expect and judge agents' tables are built from, which wire resolves once.
type driftTables struct {
	// registry resolves the agents' model-specs.
	registry modelspec.Registry
	// subject is driftengine.SubjectDecisionRecord or driftengine.SubjectBoardEntry.
	subject string
	// slug is the board entry's slug, read for the board-entry subject.
	slug string
	// decisionRecordPath is the absolute path of the task's decision record.
	decisionRecordPath string
	// planDir is the absolute path of the task's plan directory, read by the expect agent; empty for a run with no plan.
	planDir string
	// rows is the run's recipe row order, which the seal check reads against the status row.
	rows []string
	// runID is the run's id, whose shed directory loom writes during a row.
	runID string
	// endRoles ends this worktree's live strands of the told roles, which the Drift-Baseline and Drift-Verify runs tell.
	endRoles func(roles []string) error
}

// driftRecordsDeps builds the drift Deps whose seams read the committed drift records over location's worktree.
// The verdict reads only these records.
func driftRecordsDeps(location *lymcwd.Location) driftengine.Deps {
	return driftengine.Deps{
		Paths: driftengine.NewPaths(location.AnchorPath()),
		TrailerCommit: func(key string, newest bool) (fabriclayout.TrailerCommit, bool, error) {
			return fabricengine.FindTrailerCommit(location, key, newest)
		},
		FileAt: func(rev, relPath string) ([]byte, bool, error) {
			return fabricengine.AnchoredFileAt(location, rev, relPath)
		},
	}
}

// driftRecordsCommit returns the seam that commits the told anchor-relative drift paths of location's worktree.
// The commit is one records commit carrying the told trailers.
func driftRecordsCommit(location *lymcwd.Location) func(relPaths []string, trailers []fabriclayout.Trailer) error {
	return func(relPaths []string, trailers []fabriclayout.Trailer) error {
		message := fmt.Sprintf("loom: drift records for %s", seedSlug(location.WorktreeName))
		_, _, err := fabricengine.CommitAnchoredPathsWithTrailers(fabricengine.NewMutations(""), location, relPaths, message, trailers, fabricengine.EnvSyncOptions())
		return err
	}
}

// driftJudgeSessionOpen returns the seam that reports whether location's scope record holds an open judge session.
// A worktree with no scope record has none, and the read then creates no directory.
func driftJudgeSessionOpen(location *lymcwd.Location) func() (bool, error) {
	return func() (bool, error) {
		paths := driftengine.NewPaths(location.AnchorPath())
		if _, err := os.Stat(paths.Scope); errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		scope, found, err := driftengine.ReadScope(paths)
		if err != nil {
			return false, fmt.Errorf("read the drift scope record: %w", err)
		}
		return found && scope.JudgeSession.Open, nil
	}
}

// runAutonomy returns the autonomy level of the run of l's worktree, read at the moment of the call.
// A level that does not read is off.
func runAutonomy(l *lymcwd.Location) stopclass.Level {
	return hubgeom.Autonomy(l, l.WorktreeName)
}

// driftDeps builds the seams the Drift rows read over location's worktree.
// statusPath and statusLockPath locate the run status.
// The config seam answers the loaded config with the run's autonomy applied, read at each call.
// The seat runner, clock, gate findings file and review base are left unset.
// The registry entries fill them from the recipe's environment.
func driftDeps(location *lymcwd.Location, statusPath, statusLockPath string, tables driftTables) driftengine.Deps {
	paths := driftengine.NewPaths(location.AnchorPath())
	pool, waitDir := hubgeom.GateSlots(location), gateslot.WaitDir(location.AnchorPath())
	config := func() (driftengine.Config, error) {
		cfg, err := driftengine.LoadConfig(fabricengine.ConfigDirs(location))
		if err != nil {
			return driftengine.Config{}, err
		}
		return driftengine.ApplyAutonomy(cfg, runAutonomy(location)), nil
	}
	status := func() (shedengine.Status, error) {
		st, found, err := state.ReadJSON[shedengine.Status](statusPath, statusLockPath)
		if err != nil {
			return shedengine.Status{}, err
		}
		if !found {
			return shedengine.Status{}, errors.New("drift: this worktree has no run status; way forward: lym loom resume")
		}
		return st, nil
	}
	head := func() (string, error) {
		fabric, err := fabricengine.Open(location)
		if err != nil {
			return "", err
		}
		return fabric.HeadSHA()
	}
	branchPoint := pairMergeBase(location)
	dirtyPaths := func() ([]string, error) { return fabricengine.SourceDirtyPaths(location) }
	checkMain := func() (string, error) {
		st, err := status()
		if err != nil {
			return "", err
		}
		headSHA, err := head()
		if err != nil {
			return "", err
		}
		base, err := branchPoint()
		if err != nil {
			return "", err
		}
		dirty, err := dirtyPaths()
		if err != nil {
			return "", err
		}
		if err := driftengine.CheckMainCapture(st, headSHA, base, dirty); err != nil {
			return "", err
		}
		return headSHA, nil
	}
	stepOf := func(name string) (driftengine.CommandStep, error) {
		cfg, err := config()
		if err != nil {
			return driftengine.CommandStep{}, err
		}
		return cfg.StepWithHubEnv(name, fabricengine.ConfigDirs(location))
	}

	return driftengine.Deps{
		Paths:        paths,
		WorktreeRoot: location.WorktreePath(),
		Config:       config,
		Status:       status,
		// The judge's asks go to the orch NotifyParent's routing resolves.
		// They are signed as lym's loom program and tagged with the pair's run.
		JudgeParent: &driftengine.JudgeParentSeat{
			Files:   burlerengine.ParentReviewFilesOf(location.AnchorPath()),
			Slug:    seedSlug(location.WorktreeName),
			Resolve: func() (string, bool, error) { return orchcli.ParentStrand(location) },
			Post: func(strand, line string) error {
				return orchcli.PostAsProgram(location, strand, loomProgram, line, creelengine.PostTags{Run: location.WorktreeName})
			},
		},
		Rows:        tables.rows,
		Head:        head,
		BranchPoint: branchPoint,
		DirtyPaths:  dirtyPaths,
		Commit: func(relPaths []string) error {
			_, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), location, relPaths, fmt.Sprintf("loom: drift records for %s", seedSlug(location.WorktreeName)), fabricengine.EnvSyncOptions())
			return err
		},
		CommitWithTrailers: driftRecordsCommit(location),
		TrailerCommit: func(key string, newest bool) (fabriclayout.TrailerCommit, bool, error) {
			return fabricengine.FindTrailerCommit(location, key, newest)
		},
		FileAt: func(rev, relPath string) ([]byte, bool, error) {
			return fabricengine.AnchoredFileAt(location, rev, relPath)
		},
		CommitsSince: func(base string) ([]string, error) {
			fabric, err := fabricengine.Open(location)
			if err != nil {
				return nil, err
			}
			return fabric.CommitLog(base, "HEAD")
		},
		ChangedFiles: func(base string) ([]fabriclayout.FileDiff, error) {
			fabric, err := fabricengine.Open(location)
			if err != nil {
				return nil, err
			}
			return fabric.CommittedFileDiffs(base)
		},
		RangeDiff: func(base string) (string, error) {
			fabric, err := fabricengine.Open(location)
			if err != nil {
				return "", err
			}
			return fabric.ReadCommittedDiff(base)
		},
		CommitMessages: func(base string) ([]string, error) {
			fabric, err := fabricengine.Open(location)
			if err != nil {
				return nil, err
			}
			return fabric.CommitMessages(base, "HEAD")
		},
		ExpectTable: func(listing string) (seatengine.Table, error) {
			cfg, err := config()
			if err != nil {
				return seatengine.Table{}, err
			}
			scope, _, err := driftengine.ReadScope(paths)
			if err != nil {
				return seatengine.Table{}, err
			}
			mode := scope.Diff
			if mode == "" {
				mode = cfg.Diff
			}
			return driftengine.ExpectTable(driftengine.ExpectInputs{
				Subject:            tables.subject,
				Slug:               tables.slug,
				DecisionRecordPath: tables.decisionRecordPath,
				PlanDir:            tables.planDir,
				BaselineDir:        paths.BaselineDir,
				ListingPath:        listing,
				ExpectedPath:       paths.Expected,
				DiffMode:           mode,
			}, cfg, tables.registry)
		},
		JudgeTable: func(request string) (seatengine.Table, error) {
			cfg, err := config()
			if err != nil {
				return seatengine.Table{}, err
			}
			return driftengine.JudgeTable(driftengine.JudgeInputs{
				Subject:            tables.subject,
				Slug:               tables.slug,
				DecisionRecordPath: tables.decisionRecordPath,
				RequestPath:        request,
				JudgementPath:      paths.Judgement,
			}, cfg, tables.registry)
		},
		Checkouts: func() (fabriclayout.CheckoutState, fabriclayout.CheckoutState, error) {
			return fabricengine.CheckoutStates(location)
		},
		RecordsChangedSince: func(rev string) ([]string, error) {
			return fabricengine.RecordsPathsChangedSince(location, rev)
		},
		RecordsCommitsSince: recordsCommitsSince(location),
		RecordsFileAt: func(rev, relPath string) ([]byte, bool, error) {
			return fabricengine.RecordsFileAt(location, rev, relPath)
		},
		StartCapture: func() error {
			executable, err := selfexec.LymBinary()
			if err != nil {
				return fmt.Errorf("drift: resolve this binary: %w", err)
			}
			_, err = driftengine.StartCapture(captureSpawnRequest(location, paths, executable))
			return err
		},
		RunCapture: func(ctx context.Context) (driftengine.CaptureRecord, error) {
			step, err := stepOf("capture")
			if err != nil {
				return driftengine.CaptureRecord{}, err
			}
			request := driftCaptureRequest(location, paths, pool, waitDir, step)
			request.Check = checkMain
			request.LockRetry = driftCaptureLockRetry
			return driftengine.RunCapture(ctx, request)
		},
		CaptureCurrent: func(ctx context.Context) (driftengine.CurrentCapture, error) {
			step, err := stepOf("capture")
			if err != nil {
				return driftengine.CurrentCapture{}, err
			}
			request := driftCaptureRequest(location, paths, pool, waitDir, step)
			return driftengine.CaptureCurrent(ctx, request)
		},
		Sleep: sleepContext,
		Compare: func(ctx context.Context) (driftengine.CompareResult, error) {
			step, err := stepOf("compare")
			if err != nil {
				return driftengine.CompareResult{}, err
			}
			request := driftCompareRequest(location, paths, pool, waitDir, step)
			request.LockRetry = driftCompareLockRetry
			return driftengine.RunCompare(ctx, request)
		},
		JudgeSnapshotDir: driftengine.JudgeSnapshotDir(fabriclayout.HubScratchDir(location.HubPath), seedSlug(location.WorktreeName)),
		LoomRecordsDirs:  loomRecordsDirs(location, tables.runID),
		DecisionRecord:   tables.decisionRecordPath,
		LockDecisionRecord: func() (func() error, error) {
			return holdDecisionLock(tables.decisionRecordPath)
		},
		ReplacedDecisionRecord: replacedDecisionRecord(location, tables.decisionRecordPath),
		EndRoles:               tables.endRoles,
	}
}

// recordsCommitsSince returns the seam that lists the records commits of location's worktree made since a revision.
// A commit is marked as the hub config reconcile's when its subject opens as the reconcile's worktree commit does,
// and every path it changed is a file of the worktree's config directory, the only files that commit holds.
// A commit given that subject by hand that changes any other path is weighed as any other commit.
func recordsCommitsSince(location *lymcwd.Location) func(rev string) ([]driftengine.RecordsCommit, error) {
	configDir := filepath.ToSlash(configengine.ConfigDir(location.AnchorRel))
	return func(rev string) ([]driftengine.RecordsCommit, error) {
		commits, err := fabricengine.RecordsCommitsSince(location, rev)
		if err != nil {
			return nil, err
		}
		weighed := make([]driftengine.RecordsCommit, len(commits))
		for i, commit := range commits {
			outsideConfig := slices.ContainsFunc(commit.Paths, func(rel string) bool { return path.Dir(rel) != configDir })
			reconcile := strings.HasPrefix(commit.Subject, hubreconcile.WorktreeCommitSubjectPrefix) && !outsideConfig
			weighed[i] = driftengine.RecordsCommit{Paths: commit.Paths, ConfigReconcile: reconcile}
		}
		return weighed, nil
	}
}

// replacedDecisionRecord returns the seam that reads the decision record at recordPath in location's worktree.
// It reads the record as the newest records commit whose replace trailer names it wrote it.
// That commit must have been made after the records commit sinceHead, and an empty sinceHead admits any commit.
// found is false when no commit's replace trailer names the record, or the newest such commit is not after sinceHead.
func replacedDecisionRecord(location *lymcwd.Location, recordPath string) func(sinceHead string) ([]byte, bool, error) {
	return func(sinceHead string) ([]byte, bool, error) {
		rel, err := filepath.Rel(location.AnchorPath(), recordPath)
		if err != nil {
			return nil, false, fmt.Errorf("relate the decision record to the anchor: %w", err)
		}
		rel = filepath.ToSlash(rel)
		commits, err := fabricengine.TrailerCommits(location, recordReplacedTrailerKey)
		if err != nil {
			return nil, false, err
		}
		replaces := make([]loomcore.ReplaceCommit, len(commits))
		for i, commit := range commits {
			path, _, ok := parseRecordReplaced(commit.Value)
			replaces[i] = loomcore.ReplaceCommit{SHA: commit.SHA, NamesRecord: ok && path == rel, AfterSince: true}
			if !replaces[i].NamesRecord {
				continue
			}
			if sinceHead != "" {
				if replaces[i].AfterSince, err = fabricengine.RecordsCommitIsAfter(location, sinceHead, commit.SHA); err != nil {
					return nil, false, err
				}
			}
			// Only the newest commit naming the record decides, so no older one is checked.
			break
		}
		sha, found := loomcore.NewestReplacedRecordCommit(replaces)
		if !found {
			return nil, false, nil
		}
		return fabricengine.AnchoredFileAt(location, sha, rel)
	}
}

// strandRoleStopper returns the seam that ends the chairs of the told roles.
// It is built over two seams, so a test needs no tmux:
// status reads reed's strand table, which is this worktree's own, and stop ends one strand by guid.
// The table is read at call time.
// A strand is stopped when its role is exactly one of the told roles, so a numbered form of one is kept.
// It must also not be retiring, and be either live or an own-window strand whose pane is present.
// The first stop that fails ends the pass and is returned, naming the strand.
func strandRoleStopper(
	status func() (reedengine.StatusResult, error),
	stop func(guid string) error,
) func(roles []string) error {
	return func(roles []string) error {
		result, err := status()
		if err != nil {
			return err
		}
		for _, strand := range result.Strands {
			if !(strand.Live || strand.OwnWindow && strand.Present) || strand.Retiring {
				continue
			}
			name, err := agentname.Parse(strand.Name)
			if err != nil || !slices.Contains(roles, name.Role) {
				continue
			}
			if err := stop(strand.GUID); err != nil {
				return fmt.Errorf("loomcli: stop the strand %s: %w", strand.GUID, err)
			}
		}
		return nil
	}
}

// loomRecordsDirs returns the records paths loom itself writes during a row.
// The paths are relative to the records checkout's root, slash-separated, and each sits under the location's anchor.
// They cover the run's shed directory and the usage directory every session of the run records into.
// They also cover loom's friction directory and the prefix of its timestamped archive siblings.
func loomRecordsDirs(location *lymcwd.Location, runID string) []string {
	underAnchor := func(rel string) string { return filepath.ToSlash(filepath.Join(location.AnchorRel, rel)) }
	friction := underAnchor(loomengine.LoomFrictionDirRel())
	return []string{underAnchor(shedrun.RunDirRel(location, runID)), underAnchor(shedrun.UsageDirRel()), friction, friction + "-"}
}

// driftCaptureRequest describes a capture of step over location's worktree.
// The caller completes it with its precondition and lock bound.
// A relative step dir is joined onto the worktree root, and a step with no dir runs in the anchored directory.
// InheritedSlot is the slot held by the gate this process runs inside.
// It is read from the process environment, since the engine never reads it.
func driftCaptureRequest(location *lymcwd.Location, paths driftengine.Paths, pool *gateslot.Pool, waitDir string, step driftengine.CommandStep) driftengine.CaptureRequest {
	return driftengine.CaptureRequest{
		Paths:         paths,
		WorktreeDir:   location.WorktreePath(),
		AnchorDir:     location.AnchorPath(),
		Step:          step,
		Pool:          pool,
		WaitDir:       waitDir,
		InheritedSlot: os.Getenv(gateslot.InheritEnv),
		Timeout:       time.Duration(step.TimeoutMin) * time.Minute,
		Now:           time.Now,
		Confine:       hubgeom.CodeRunConfiner(location),
	}
}

// driftCompareRequest describes a compare of step over location's worktree.
// The caller completes it with its lock bound.
// A relative step dir is joined onto the worktree root, and a step with no dir runs in the anchored directory.
func driftCompareRequest(location *lymcwd.Location, paths driftengine.Paths, pool *gateslot.Pool, waitDir string, step driftengine.CommandStep) driftengine.CompareRequest {
	return driftengine.CompareRequest{
		Paths:       paths,
		WorktreeDir: location.WorktreePath(),
		AnchorDir:   location.AnchorPath(),
		Step:        step,
		Pool:        pool,
		WaitDir:     waitDir,
		Timeout:     time.Duration(step.TimeoutMin) * time.Minute,
		Now:         time.Now,
		Confine:     hubgeom.CodeRunConfiner(location),
	}
}

// captureSpawnRequest describes the start of the detached capture child of executable over location.
// The child runs in the anchored directory, since every lym verb resolves its worktree from a cwd equal to it.
func captureSpawnRequest(location *lymcwd.Location, paths driftengine.Paths, executable string) driftengine.SpawnRequest {
	return driftengine.SpawnRequest{
		Executable: executable,
		AnchorDir:  location.AnchorPath(),
		Paths:      paths,
		RunProcDir: fabriclayout.RunProcDir(location.HubPath),
		Owner:      location.WorktreeName,
		WaitDir:    gateslot.WaitDir(location.AnchorPath()),
		RecordWait: driftCaptureRecordWait,
		Poll:       driftCaptureRecordPoll,
	}
}

// weaverDriftAmendments returns the seam that reads the parent's drift amendments from the scope record at location.
// Each amendment renders as one text: its kind, who made it and when, then its entries or accepted paths fenced.
// No scope record reads as no amendment.
func weaverDriftAmendments(location *lymcwd.Location) func() ([]string, error) {
	return func() ([]string, error) {
		scope, found, err := driftengine.ReadScope(driftengine.NewPaths(location.AnchorPath()))
		if err != nil || !found {
			return nil, err
		}
		texts := make([]string, 0, len(scope.Amendments))
		for _, amendment := range scope.Amendments {
			text := fmt.Sprintf("- a `%s` amendment by %s at %s", amendment.Kind, amendment.By, amendment.At)
			if body := strings.TrimSpace(amendment.Entries + amendment.Accepted); body != "" {
				text += "\n\n```\n" + body + "\n```"
			}
			texts = append(texts, text)
		}
		return texts, nil
	}
}

// sleepContext waits d, or returns the context's error once ctx ends first.
func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
