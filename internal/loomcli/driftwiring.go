// driftwiring.go builds the drift engine's seams that need a run's own state, over the ones its worktree alone decides:
// the run status, the branch point, the reads of the task's commits and records, and the expect and judge agents' tables.
// No seam may open the fabric or read a file before it is called, since wire also runs for status and pause.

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

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/driftcli"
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
	"github.com/Knatte18/loomyard/internal/pacedwait"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
)

// driftTables carries the values the expect and judge agents' tables are built from.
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
	// rows is the run's recipe row order.
	rows []string
	// runID is the run's id.
	runID string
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

// driftDeps builds the Drift rows' seams over location's worktree.
// statusPath and statusLockPath locate the run status.
// The config seam answers the loaded config, read at each call.
// The seat runner, clock, gate findings file and review base are left unset for the caller to fill.
func driftDeps(location *lymcwd.Location, statusPath, statusLockPath string, tables driftTables) driftengine.Deps {
	deps := driftcli.WorktreeDeps(location)
	deps.Status = func() (shedengine.Status, error) {
		st, found, err := state.ReadJSON[shedengine.Status](statusPath, statusLockPath)
		if err != nil {
			return shedengine.Status{}, err
		}
		if !found {
			return shedengine.Status{}, errors.New("drift: this worktree has no run status; way forward: lym loom resume")
		}
		return st, nil
	}
	deps.BranchPoint = pairMergeBase(location)
	deps.DirtyPaths = func() ([]string, error) { return fabricengine.SourceDirtyPaths(location) }
	// The judge's asks go to the orch that parent notifications are routed to.
	deps.JudgeParent = &driftengine.JudgeParentSeat{
		Files:   burlerengine.ParentReviewFilesOf(location.AnchorPath()),
		Slug:    seedSlug(location.WorktreeName),
		Resolve: func() (string, bool, error) { return orchcli.ParentStrand(location) },
		Post: func(strand, line string) error {
			return orchcli.PostAsProgram(location, strand, loomProgram, line, creelengine.PostTags{Run: location.WorktreeName})
		},
	}
	deps.Rows = tables.rows
	deps.Commit = func(relPaths []string) error {
		_, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), location, relPaths, fmt.Sprintf("loom: drift records for %s", seedSlug(location.WorktreeName)), fabricengine.EnvSyncOptions())
		return err
	}
	deps.CommitsSince = func(base string) ([]string, error) {
		fabric, err := fabricengine.Open(location)
		if err != nil {
			return nil, err
		}
		return fabric.CommitLog(base, "HEAD")
	}
	deps.ChangedFiles = func(base string) ([]fabriclayout.FileDiff, error) {
		fabric, err := fabricengine.Open(location)
		if err != nil {
			return nil, err
		}
		return fabric.CommittedFileDiffs(base)
	}
	deps.RangeDiff = func(base string) (string, error) {
		fabric, err := fabricengine.Open(location)
		if err != nil {
			return "", err
		}
		return fabric.ReadCommittedDiff(base)
	}
	deps.CommitMessages = func(base string) ([]string, error) {
		fabric, err := fabricengine.Open(location)
		if err != nil {
			return nil, err
		}
		return fabric.CommitMessages(base, "HEAD")
	}
	deps.ExpectTable = func(listing string) (seatengine.Table, error) {
		cfg, err := deps.Config()
		if err != nil {
			return seatengine.Table{}, err
		}
		scope, _, err := driftengine.ReadScope(deps.Paths)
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
			BaselineDir:        deps.Paths.BaselineDir,
			ListingPath:        listing,
			ExpectedPath:       deps.Paths.Expected,
			DiffMode:           mode,
		}, cfg, tables.registry)
	}
	deps.JudgeTable = func(request string) (seatengine.Table, error) {
		cfg, err := deps.Config()
		if err != nil {
			return seatengine.Table{}, err
		}
		return driftengine.JudgeTable(driftengine.JudgeInputs{
			Subject:            tables.subject,
			Slug:               tables.slug,
			DecisionRecordPath: tables.decisionRecordPath,
			RequestPath:        request,
			JudgementPath:      deps.Paths.Judgement,
		}, cfg, tables.registry)
	}
	deps.Checkouts = func() (fabriclayout.CheckoutState, fabriclayout.CheckoutState, error) {
		return fabricengine.CheckoutStates(location)
	}
	deps.RecordsChangedSince = func(rev string) ([]string, error) {
		return fabricengine.RecordsPathsChangedSince(location, rev)
	}
	deps.RecordsCommitsSince = recordsCommitsSince(location)
	deps.RecordsFileAt = func(rev, relPath string) ([]byte, bool, error) {
		return fabricengine.RecordsFileAt(location, rev, relPath)
	}
	deps.StartCapture = func() error {
		executable, err := selfexec.LymBinary()
		if err != nil {
			return fmt.Errorf("drift: resolve this binary: %w", err)
		}
		_, err = driftengine.StartCapture(driftcli.SpawnRequest(location, executable))
		return err
	}
	deps.RunCapture = func(ctx context.Context) (driftengine.CaptureRecord, error) {
		request, err := driftcli.MainCaptureRequest(location, deps)
		if err != nil {
			return driftengine.CaptureRecord{}, err
		}
		request.InheritedSlot = os.Getenv(gateslot.InheritEnv)
		return driftengine.RunCapture(ctx, request)
	}
	deps.Sleep = pacedwait.Sleep
	deps.LoomRecordsDirs = loomRecordsDirs(location, tables.runID)
	deps.DecisionRecord = tables.decisionRecordPath
	deps.LockDecisionRecord = func() (func() error, error) {
		return holdDecisionLock(tables.decisionRecordPath)
	}
	deps.ReplacedDecisionRecord = replacedDecisionRecord(location, tables.decisionRecordPath)
	return deps
}

// recordsCommitsSince returns the seam that lists the records commits of location's worktree made since a revision.
// A commit is marked as lym's own in two cases.
// It is the hub config reconcile's: its subject opens as the reconcile's worktree commit does,
// and every path it changed is a file of the worktree's config directory.
// Or it is a settle's: it has that commit's subject, and every path it changed is one a settle may commit.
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
			beyondSettle := slices.ContainsFunc(commit.Paths, func(changed string) bool {
				rel, err := filepath.Rel(location.AnchorRel, filepath.FromSlash(changed))
				return err != nil || !hubgeom.SettleMayCommit(filepath.ToSlash(rel))
			})
			settle := commit.Subject == hubgeom.SettleCommitSubject && !beyondSettle
			weighed[i] = driftengine.RecordsCommit{Paths: commit.Paths, LymsOwn: reconcile || settle}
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
			path, _, ok := loomcore.ParseRecordReplaced(commit.Value)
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

// loomRecordsDirs returns the records paths loom itself writes during a row.
// The paths are relative to the records checkout's root, slash-separated, and each sits under the location's anchor.
// They cover the run's shed directory and the usage directory every session of the run records into.
// They also cover loom's friction directory and the prefix of its timestamped archive siblings.
func loomRecordsDirs(location *lymcwd.Location, runID string) []string {
	underAnchor := func(rel string) string { return filepath.ToSlash(filepath.Join(location.AnchorRel, rel)) }
	friction := underAnchor(loomengine.LoomFrictionDirRel())
	return []string{underAnchor(shedrun.RunDirRel(location, runID)), underAnchor(shedrun.UsageDirRel()), friction, friction + "-"}
}

// weaverDriftAmendments returns the seam that reads the parent's drift amendments from the scope record at location.
// Each amendment renders as one text: its kind, who made it and when, then its entries or accepted paths fenced.
// A rejection instead tells the reader to fix the code, and gives the parent's why.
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
			if amendment.Why != "" {
				text += ": the drift this batch handed over is not accepted, even where your cards intend it, " +
					"apart from a value that an `entries` amendment listed here expects. " +
					"Fix the code so the drift gate passes, and do not hand the same change over again. The parent's why: " + amendment.Why
			}
			if body := strings.TrimSpace(amendment.Entries + amendment.Accepted); body != "" {
				text += "\n\n```\n" + body + "\n```"
			}
			texts = append(texts, text)
		}
		return texts, nil
	}
}
