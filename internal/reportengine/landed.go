// landed.go lists the archived runs with the kept records each holds, and extracts one run's records into a directory.

package reportengine

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

const (
	// extractSiblingSuffix names the sibling directory an extract is written into, next to its target.
	extractSiblingSuffix = ".extract"

	// noFinalizeDoneReason is the reason of a tag with no index row whose Finalize never ended Done.
	noFinalizeDoneReason = "Finalize never ended Done"
)

// LandedRun is one archive tag as `ListLanded` lists it.
// TagTime is the committer time of the tagged commit, in UTC.
// Row is the run's index row, nil when the tag holds none or its row does not decode.
// Derived marks a run with no index row whose finalizing step ended Done.
// Commit and Landed are set only for a derived run whose tag a landing commit matches.
// NotLanded marks a tag that holds no landed run.
// Reason says why a run has no row or no landing.
// KeptRecords holds the anchor-relative slash path of each file the tag holds in the kept directory.
type LandedRun struct {
	Tag         string
	Slug        string
	TagCommit   string
	TagTime     time.Time
	Row         *shedrun.IndexRow
	Derived     bool
	NotLanded   bool
	Reason      string
	Commit      string
	Landed      time.Time
	KeptRecords []string
}

// LandedOptions limits a listing of the archived runs.
// The zero value lists every one.
type LandedOptions struct {
	// Slug, when set, is the one slug whose tags are listed.
	Slug string

	// Since is the UTC time before which a tag's commit leaves its run out.
	Since time.Time
}

// ListLanded returns one LandedRun per archive tag of src that names a run opts lists.
// Runs with an index row come first, then newest tag commit first, then by tag name.
func ListLanded(src Sources, opts LandedOptions) ([]LandedRun, error) {
	defer src.keepReads()
	var runs []LandedRun
	var deriving []int
	for _, tag := range src.Tags {
		slug, named := fabriclayout.ArchiveTagSlug(tag.Name)
		if !named || (opts.Slug != "" && slug != opts.Slug) || tag.Committed.Before(opts.Since) {
			continue
		}
		run := LandedRun{Tag: tag.Name, Slug: slug, TagCommit: tag.Commit, TagTime: tag.Committed.UTC()}
		kept, err := keptRecordsAtTag(src.Records, tag)
		if err != nil {
			return nil, err
		}
		run.KeptRecords = kept

		rowBytes, err := src.Records.FileAtRevision(tag.Commit, shedrun.IndexRowRel())
		switch {
		case err == nil:
			row, parseErr := shedrun.ParseIndexRow(rowBytes)
			if parseErr != nil {
				run.Reason = parseErr.Error()
			} else {
				run.Row = &row
			}
		case errors.Is(err, gitrepo.ErrPathNotAtRevision):
			derived, reason, classifyErr := classifyUnindexedTag(src, tag, slug)
			if classifyErr != nil {
				return nil, classifyErr
			}
			run.Derived, run.NotLanded, run.Reason = derived, !derived, reason
			if derived {
				deriving = append(deriving, len(runs))
			}
		default:
			return nil, fmt.Errorf("reportengine: read %s at %s: %w", shedrun.IndexRowRel(), tag.Name, err)
		}
		runs = append(runs, run)
	}

	if len(deriving) > 0 {
		// A listing blames no landing for its freshness.
		join := Options{FreshDays: 1, joinOnly: true, joinSlug: opts.Slug}
		if opts != (LandedOptions{}) {
			for _, index := range deriving {
				floor, err := earliestLanding(src, runs[index])
				if err != nil {
					return nil, err
				}
				if floor.IsZero() {
					join.Since = time.Time{}
					break
				}
				if join.Since.IsZero() || floor.Before(join.Since) {
					join.Since = floor
				}
			}
		}
		report, err := Compute(src, join)
		if err != nil {
			return nil, err
		}
		landingOf := map[string]Landing{}
		for _, landing := range report.Landings {
			if landing.Tag != "" {
				landingOf[landing.Tag] = landing
			}
		}
		for _, index := range deriving {
			landing, joined := landingOf[runs[index].Tag]
			if !joined {
				runs[index].Reason = "no landing commit joins the tag"
				continue
			}
			runs[index].Commit, runs[index].Landed = landing.Commit, landing.Committed
		}
	}

	sort.SliceStable(runs, func(i, j int) bool {
		a, b := runs[i], runs[j]
		if (a.Row != nil) != (b.Row != nil) {
			return a.Row != nil
		}
		if !a.TagTime.Equal(b.TagTime) {
			return a.TagTime.After(b.TagTime)
		}
		return a.Tag < b.Tag
	})
	return runs, nil
}

// earliestLanding returns a time before which no landing commit maps to run.
// It returns the zero time when no commit below the tag opens run's pair, leaving the history unbounded.
// It is not exact: it does not reproduce every mis-join of an unbounded join.
func earliestLanding(src Sources, run LandedRun) (time.Time, error) {
	var task string
	var opened time.Time
	err := walkTagHistory(src.Records, run.TagCommit, func(commit gitrepo.LogCommit) bool {
		if opensPair(commit, run.Slug) {
			opened = commit.Committed
			return true
		}
		if sha, ok := fabricengine.TaskCommitOf(commit.Message); ok && task == "" {
			task = sha
		}
		return false
	})
	if err != nil || opened.IsZero() || task == "" {
		return opened, err
	}
	// A task commit the parent branch's repository does not hold joins no landing, so it moves nothing.
	taskCommits, err := src.Code.Log(task, gitrepo.LogQuery{Limit: 1})
	if err == nil && len(taskCommits) == 1 && taskCommits[0].Committed.Before(opened) {
		return taskCommits[0].Committed, nil
	}
	return opened, nil
}

// classifyUnindexedTag reports whether a tag with no index row names a run that ended Done at Finalize.
// It reports derived with an empty reason for such a run, and otherwise the reason the run is not landed.
func classifyUnindexedTag(src Sources, tag gitrepo.TagRef, slug string) (derived bool, reason string, err error) {
	_, status, reason, _, err := readLoomRecords(src.Records, tag, slug)
	if err != nil {
		return false, "", err
	}
	if reason != "" {
		return false, reason, nil
	}
	finalizeDone := slices.ContainsFunc(status.History, func(entry shedengine.HistoryEntry) bool {
		return entry.Producer == loomshed.NameFinalize && entry.Outcome == shedengine.Done
	})
	if !finalizeDone {
		return false, noFinalizeDoneReason, nil
	}
	return true, "", nil
}

// keptRecordsAtTag returns the sorted slash path of each file the tag's tree holds in the kept directory.
// Files in its subdirectories are included, at any depth.
func keptRecordsAtTag(records Reader, tag gitrepo.TagRef) ([]string, error) {
	kept := filepath.ToSlash(shedrun.KeptDirRel())
	files, err := records.FilesUnderDirAtRevision(tag.Commit, kept)
	if err != nil {
		return nil, fmt.Errorf("reportengine: list %s at %s: %w", kept, tag.Name, err)
	}
	var held []string
	for _, name := range files {
		held = append(held, path.Join(kept, name))
	}
	sort.Strings(held)
	return held, nil
}

// TreeReader is the read set over the records repository's tree entries and file contents at a revision.
// Its paths are relative to the anchor of the revision read.
type TreeReader interface {
	TreeEntriesUnderDirAtRevision(rev, dir string) ([]gitrepo.TreeEntry, error)
	FileAtRevision(rev, relPath string) ([]byte, error)
}

// ExtractResult lists what an extract did.
// Written holds the slash path of each file written, relative to the extract directory.
// Skipped holds each symlink and submodule entry the tag holds, which an extract never creates.
type ExtractResult struct {
	Written []string
	Skipped []string
}

// extractedSubtrees returns the anchor-relative slash directories an extract writes, each where the tag holds it.
func extractedSubtrees() []string {
	return []string{
		filepath.ToSlash(loomengine.DiscussionDirRel()),
		filepath.ToSlash(planparser.PlanDirRel()),
		filepath.ToSlash(loomengine.LoomReviewsDirRel()),
		filepath.ToSlash(loomengine.LandingDirRel()),
		filepath.ToSlash(loomengine.BeamRecordsDirRel()),
		filepath.ToSlash(driftengine.DirRel()),
		filepath.ToSlash(shedrun.KeptDirRel()),
	}
}

// ExtractLanded writes run's records into dir.
// They are the decision record, plan and its approval, reviews, landing, beam, drift and kept records.
// Each lands at its path relative to the run's anchor.
// It writes regular and executable files only and lists the symlinks and submodules it left out.
// A failure leaves dir as it was.
// The one exception is a failed rename after an empty dir was removed, which leaves dir absent.
// It reads only tree and writes nothing outside dir except a temporary sibling of dir.
func ExtractLanded(tree TreeReader, run LandedRun, dir, cwd string) (ExtractResult, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return ExtractResult{}, fmt.Errorf("reportengine: resolve %q: %w", dir, err)
	}
	cwd, err = filepath.Abs(cwd)
	if err != nil {
		return ExtractResult{}, fmt.Errorf("reportengine: resolve %q: %w", cwd, err)
	}
	dirExists, err := checkExtractTarget(dir, cwd)
	if err != nil {
		return ExtractResult{}, err
	}

	sibling := dir + extractSiblingSuffix
	if err := os.Mkdir(sibling, 0o755); err != nil {
		if errors.Is(err, os.ErrExist) {
			return ExtractResult{}, fmt.Errorf("reportengine: the extract directory %s exists: remove it by its path relative to the working directory, then run the extract again", sibling)
		}
		return ExtractResult{}, fmt.Errorf("reportengine: create %s: %w", sibling, err)
	}
	result, err := writeSubtrees(tree, run, sibling)
	if err != nil {
		_ = os.RemoveAll(sibling)
		return ExtractResult{}, err
	}
	if dirExists {
		if err := os.Remove(dir); err != nil {
			_ = os.RemoveAll(sibling)
			return ExtractResult{}, fmt.Errorf("reportengine: remove the empty directory %s: %w", dir, err)
		}
	}
	if err := os.Rename(sibling, dir); err != nil {
		_ = os.RemoveAll(sibling)
		if dirExists {
			return ExtractResult{}, fmt.Errorf("reportengine: rename %s onto %s failed and %s is now absent: run the extract again, which finds it new: %w", sibling, dir, dir, err)
		}
		return ExtractResult{}, fmt.Errorf("reportengine: rename %s onto %s: %w", sibling, dir, err)
	}
	return result, nil
}

// checkExtractTarget reports whether dir exists as an empty directory.
// Both arguments are absolute.
func checkExtractTarget(dir, cwd string) (bool, error) {
	if relation, err := filepath.Rel(dir, cwd); err == nil && relation != ".." && !strings.HasPrefix(relation, ".."+string(filepath.Separator)) {
		return false, fmt.Errorf("reportengine: %s is the current directory or holds it: pass a new directory or one outside the current directory", dir)
	}
	info, err := os.Lstat(dir)
	switch {
	case err == nil:
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return false, fmt.Errorf("reportengine: %s is a symlink or not a directory: pass a new or empty real directory", dir)
		}
		entries, readErr := os.ReadDir(dir)
		if readErr != nil {
			return false, fmt.Errorf("reportengine: read %s: %w", dir, readErr)
		}
		if len(entries) > 0 {
			return false, fmt.Errorf("reportengine: %s is not empty: pass an empty or new directory", dir)
		}
		return true, nil
	case errors.Is(err, os.ErrNotExist):
		if parent, statErr := os.Stat(filepath.Dir(dir)); statErr != nil || !parent.IsDir() {
			return false, fmt.Errorf("reportengine: the parent of %s does not exist: pass a directory whose parent exists", dir)
		}
		return false, nil
	default:
		return false, fmt.Errorf("reportengine: stat %s: %w", dir, err)
	}
}

// writeSubtrees writes each fixed subtree of run's tag and the plan's approval below root.
// It returns what it wrote and skipped.
func writeSubtrees(tree TreeReader, run LandedRun, root string) (ExtractResult, error) {
	var result ExtractResult
	for _, subtree := range extractedSubtrees() {
		entries, err := tree.TreeEntriesUnderDirAtRevision(run.TagCommit, subtree)
		if err != nil {
			return ExtractResult{}, fmt.Errorf("reportengine: list %s at %s: %w", subtree, run.Tag, err)
		}
		for _, entry := range entries {
			rel := path.Join(subtree, entry.Path)
			var mode os.FileMode
			switch entry.Kind {
			case gitrepo.TreeEntryFile:
				mode = 0o644
			case gitrepo.TreeEntryExecutable:
				mode = 0o755
			default:
				result.Skipped = append(result.Skipped, rel)
				continue
			}
			content, err := tree.FileAtRevision(run.TagCommit, rel)
			if err != nil {
				return ExtractResult{}, fmt.Errorf("reportengine: read %s at %s: %w", rel, run.Tag, err)
			}
			if err := writeExtracted(root, rel, content, mode); err != nil {
				return ExtractResult{}, err
			}
			result.Written = append(result.Written, rel)
		}
	}
	// A run that landed under an earlier build holds no approval record.
	approval := planparser.ApprovalRel()
	content, err := tree.FileAtRevision(run.TagCommit, approval)
	if errors.Is(err, gitrepo.ErrPathNotAtRevision) {
		return result, nil
	}
	if err != nil {
		return ExtractResult{}, fmt.Errorf("reportengine: read %s at %s: %w", approval, run.Tag, err)
	}
	if err := writeExtracted(root, approval, content, 0o644); err != nil {
		return ExtractResult{}, err
	}
	result.Written = append(result.Written, approval)
	return result, nil
}

// writeExtracted writes content with mode to the file at the slash path rel below root.
func writeExtracted(root, rel string, content []byte, mode os.FileMode) error {
	target := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fmt.Errorf("reportengine: create the directory of %s: %w", target, err)
	}
	if err := os.WriteFile(target, content, mode); err != nil {
		return fmt.Errorf("reportengine: write %s: %w", target, err)
	}
	return nil
}
