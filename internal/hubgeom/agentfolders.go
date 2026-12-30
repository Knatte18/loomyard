// agentfolders.go settles a run that an earlier build of lym started:
// it moves the run's files to the places this build reads them in.

package hubgeom

import (
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/agentdirs"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// SettleCommitSubject is the subject of the commit a settle makes.
const SettleCommitSubject = "lym: settle the run's files in their folders"

// SettleAgentFolders moves the files of the run in the worktree at l from the places an earlier build kept them in.
// Files of lym's own are moved, and the plan's approval carried over, only while the run is not settled.
// It commits what it moved and the record that the run is settled to the run's records.
// The commit also takes what an earlier call moved and could not commit.
func SettleAgentFolders(l *lymcwd.Location) error {
	anchor := l.AnchorPath()
	release, err := agentdirs.HoldSettle(anchor)
	if err != nil {
		return err
	}
	defer release()
	if err := agentdirs.MoveAgentFiles(anchor); err != nil {
		return err
	}
	planDir := planparser.PlanDir(anchor)
	if err := agentdirs.MoveOnce(anchor, onceOnlyMoves(), func() error { return planparser.CarryFlag(planDir) }); err != nil {
		return err
	}
	return commitSettle(l)
}

// SettleMayCommit reports whether the commit of a settle may take the file at rel.
// The path rel is relative to the anchor and written with forward slashes.
func SettleMayCommit(rel string) bool {
	if rel == agentdirs.SettledRel() || rel == planparser.ApprovalRel() {
		return true
	}
	for _, move := range onceOnlyMoves() {
		if rel == filepath.ToSlash(move.From) || rel == filepath.ToSlash(move.To) {
			return true
		}
	}
	if agentdirs.Place(rel) != rel {
		return true
	}
	_, moved := agentdirs.EarlierPlace(rel)
	return moved
}

// onceOnlyMoves returns the moves of the files of lym's own that an earlier build kept among an agent's files.
func onceOnlyMoves() []agentdirs.Moved {
	return append(loomengine.BeamRecordMoves(), agentdirs.Moved{
		From: filepath.Join(agentdirs.WeaverReports(weaverengine.DirRel()), runplan.VerifyGateReportFileName),
		To:   filepath.Join(weaverengine.DirRel(), runplan.VerifyGateReportFileName),
	})
}

// commitSettle commits what the settles of the run at l still owe its records, and nothing when they owe nothing.
func commitSettle(l *lymcwd.Location) error {
	options := fabricengine.EnvSyncOptions()
	if options.SkipGit {
		return nil
	}
	anchor := l.AnchorPath()
	moves, owed, err := agentdirs.PendingMoves(anchor)
	if err != nil || !owed {
		return err
	}
	rels := []string{agentdirs.SettledRel()}
	if _, err := os.Stat(planparser.ApprovalPath(planparser.PlanDir(anchor))); err == nil {
		rels = append(rels, planparser.ApprovalRel())
	}
	// A commit that failed leaves the removal of an old place staged, where the check below would not find the path.
	old := make([]string, len(moves))
	for i, move := range moves {
		old[i] = filepath.ToSlash(move.From)
	}
	if err := fabricengine.UnstageAnchoredPaths(l, old); err != nil {
		return err
	}
	for _, move := range moves {
		if _, err := os.Stat(filepath.Join(anchor, move.To)); err == nil {
			rels = append(rels, move.To)
		}
		// Git refuses a pathspec that matches nothing, as the old place of a file it never tracked would.
		tracked, err := fabricengine.AnchoredPathHasContent(l, filepath.ToSlash(move.From))
		if err != nil {
			return err
		}
		if tracked {
			rels = append(rels, move.From)
		}
	}
	if _, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), l, rels, SettleCommitSubject, options); err != nil {
		return err
	}
	return agentdirs.ForgetPendingMoves(anchor)
}
