// cleanuporiginonly.go reads the weft branches that only origin holds for the Cleanup verb.
// It reads the run ledger too, which says which of them a run still needs.

package fabricengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// SetRunOwnerReader sets the reader that says whether another machine owns the run of a weft branch only origin holds.
// A cleanup asks it before it lists such a branch, and with none set it lists none of them.
func (t *Topology) SetRunOwnerReader(read OwnerReader) {
	t.runOwner = read
}

// readOriginOnly adds the branches only origin holds to the branches of facts, and marks those a run needs.
// An error adds none.
func (t *Topology) readOriginOnly(reader *snapshotReader, l *lymcwd.Location, facts *fabriccore.CleanupFacts) error {
	root, err := RecordsRepoRoot(l)
	if err != nil {
		return err
	}
	repo := reader.repo(root)
	tips, err := remoteBranchTips(repo, root)
	if err != nil {
		return err
	}
	branches := fabriccore.OriginOnlyBranches(*facts, tips)
	if len(branches) == 0 {
		return nil
	}

	runs, err := t.readCleanupRuns(repo, l, tips)
	if err != nil {
		return err
	}
	for i := range branches {
		if branches[i].RunStands, branches[i].RunHere, err = t.runNeed(l, runs, branches[i]); err != nil {
			return err
		}
		if !branches[i].RunStands && !branches[i].RunHere {
			if branches[i].ReviewAuthor, err = setAsideTagReviewed(l, repo, root, branches[i].Orphan.Slug); err != nil {
				return err
			}
		}
	}
	facts.Branches = append(facts.Branches, branches...)
	return nil
}

// setAsideTagReviewed reports whether a local set-aside tag of slug marks a review pair.
// That holds when the tag sits on a commit whose origin record carries the review mark.
// A tag whose commit holds no origin record, or one without the mark, counts for nothing.
// repo is the records repository at root.
func setAsideTagReviewed(l *lymcwd.Location, repo *gitrepo.Repo, root, slug string) (bool, error) {
	tags, err := repo.ForEachRef("refs/tags/" + setAsideTagPrefix + slug + "/")
	if err != nil {
		return false, fmt.Errorf("list the set-aside tags of %q: %w", slug, err)
	}
	record := fabriclayout.OriginRecordRel()
	for _, tag := range tags {
		sha, isCommit := tag.Commit()
		if !isCommit {
			continue
		}
		anchor, err := recordsAnchorAt(l, repo, root, sha, "the set-aside tag "+tag.Name)
		if err != nil {
			return false, err
		}
		files, err := recordsFilesAt(repo, sha, anchor, []string{record})
		if err != nil {
			return false, err
		}
		content, found := files[record]
		if !found {
			continue
		}
		var origin fabriclayout.Origin
		if err := json.Unmarshal(content, &origin); err != nil {
			return false, fmt.Errorf("read the origin record at %s: %w", tag.Name, err)
		}
		if origin.Review {
			return true, nil
		}
	}
	return false, nil
}

// cleanupRuns is what a sweep reads of the runs to judge the branches only origin holds.
type cleanupRuns struct {
	// ledger is the run ledger's file at origin's board tip.
	ledger []byte
	// origin and local map each slug the ledger holds to whether a run stands at it.
	// origin is read at origin's board tip, and local on the local board.
	origin map[string]bool
	local  map[string]bool
}

// readCleanupRuns reads the run ledger at origin's board tip and on the local board.
// Origin's is read since the local board may lag behind another machine's run.
// tips are the tips of origin's branches in repo, the records repository.
// An absent local file is a ledger with no entry, while origin's board must hold the file.
func (t *Topology) readCleanupRuns(repo *gitrepo.Repo, l *lymcwd.Location, tips map[string]string) (cleanupRuns, error) {
	var runs cleanupRuns
	if t.runOwner == nil {
		return runs, errors.New("no reader of the runs' owners is set")
	}
	ledger, _, err := runLedger()
	if err != nil {
		return runs, err
	}
	boardDir := fabriclayout.BoltDir(l.HubPath)
	boardBranch, err := readBranch(boardDir)
	if err != nil {
		return runs, fmt.Errorf("read the board's branch: %w", err)
	}
	tip := tips[boardBranch]
	if tip == "" {
		return runs, fmt.Errorf("origin holds no board branch %q to read the runs from", boardBranch)
	}
	if err := fetchSHAIfMissing(repo, tip); err != nil {
		return runs, fmt.Errorf("fetch origin's board tip %s: %w", tip, err)
	}
	if runs.ledger, err = blobAt(repo, tip, ledger.File()); err != nil {
		return runs, fmt.Errorf("read %s at origin's board tip: %w", ledger.File(), err)
	}
	if len(runs.ledger) == 0 {
		return runs, fmt.Errorf("origin's board tip %s holds no %s to read the runs from; way forward: re-run once origin's board holds it", tip, ledger.File())
	}
	if runs.origin, err = standingRuns(ledger, runs.ledger); err != nil {
		return runs, fmt.Errorf("read %s at origin's board tip: %w", ledger.File(), err)
	}
	local, err := os.ReadFile(filepath.Join(boardDir, ledger.File()))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return runs, fmt.Errorf("read the local board's %s: %w", ledger.File(), err)
	}
	if runs.local, err = standingRuns(ledger, local); err != nil {
		return runs, fmt.Errorf("read the local board's %s: %w", ledger.File(), err)
	}
	return runs, nil
}

// standingRuns maps each slug the ledger's file bytes hold to whether a run stands at it.
func standingRuns(ledger RunLedger, data []byte) (map[string]bool, error) {
	runs, err := ledger.Runs(data)
	if err != nil {
		return nil, err
	}
	standing := make(map[string]bool, len(runs))
	for _, run := range runs {
		standing[run.Slug] = run.Running
	}
	return standing, nil
}

// runNeed judges the branch only origin holds against runs.
// stands reports that another machine owns the run, or that whether a run needs the branch cannot be told here.
// It cannot when the local board lacks an entry origin's holds, since the entry's parent is then unknown.
// Nor can it when the name ends in the slug of another entry.
// That holds when that entry's run stands or another machine owns it, as under a prefix this machine does not strip.
// here reports that a run stands at the branch's entry and stands is false.
func (t *Topology) runNeed(l *lymcwd.Location, runs cleanupRuns, branch fabriccore.CleanupBranchFacts) (stands, here bool, err error) {
	slug := branch.Orphan.Slug
	_, _, elsewhere, err := t.runOwner(l.HubPath, runs.ledger, slug)
	if err != nil {
		return false, false, fmt.Errorf("read the owner of %s: %w", slug, err)
	}
	running, held := runs.origin[slug]
	_, heldLocally := runs.local[slug]
	stands = elsewhere || held && !heldLocally
	warpBranch, _ := fabriclayout.WeftWarpSlug(branch.Name)
	for run, standing := range runs.origin {
		if run == slug || !strings.HasSuffix(warpBranch, run) {
			continue
		}
		_, _, owned, err := t.runOwner(l.HubPath, runs.ledger, run)
		if err != nil {
			return false, false, fmt.Errorf("read the owner of %s: %w", run, err)
		}
		stands = stands || standing || owned
	}
	return stands, running && !stands, nil
}

// runNeedsNow reports whether a run needs the branch only origin holds, read from origin as it is now.
// repo is the records repository at root.
func (t *Topology) runNeedsNow(repo *gitrepo.Repo, root string, l *lymcwd.Location, branch fabriccore.CleanupBranchFacts) (bool, error) {
	tips, err := remoteBranchTips(repo, root)
	if err != nil {
		return false, err
	}
	runs, err := t.readCleanupRuns(repo, l, tips)
	if err != nil {
		return false, err
	}
	stands, here, err := t.runNeed(l, runs, branch)
	return stands || here, err
}
