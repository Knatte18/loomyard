// landed.go lists the archived runs with the kept records each holds, and extracts one run's records into a directory.
// The listing reads the archive tags of a snapshot.
// The extract reads one tag's tree and writes only under the directory it is given.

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
	// extractSiblingSuffix names the directory an extract is written into before it is renamed onto its target.
	extractSiblingSuffix = ".extract"

	// noFinalizeDoneReason is the reason of a tag with no index row whose Finalize never ended Done.
	noFinalizeDoneReason = "Finalize never ended Done"
)

// LandedRun is one archive tag as the landed listing shows it.
// TagCommit and TagTime are the tagged commit and its committer time.
// Row is the run's index row, nil when the tag holds none or its row does not decode.
// Derived marks a run with no index row whose Finalize ended Done.
// Its Commit and Landed come from the landings join, and are empty when no landing joins the tag.
// NotLanded marks a tag that holds no landed run.
// Reason says why a run has no row or no landing.
// KeptRecords holds the tree-relative slash path of each file the tag holds in the kept directory.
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

// ListLanded returns one LandedRun per archive tag of src that names a run.
// A non-empty only limits the listing to the tags of that slug, and no other tag's index row or kept records are read.
// The landing join of a derived run of that slug also reads the seed and status of each tag from its floor on.
// Runs with an index row come first, then newest tag commit first, then by tag name.
// A tag whose index row does not decode is listed with that error as its reason, and the listing goes on.
// A tag with no row is derived when its history holds a Finalize entry that ended Done, and not landed otherwise.
// The landing join of the derived runs of one slug reads the history only from the earliest commit it can map to them,
// so a listing of one slug costs what that slug's span of history costs, not what the whole history costs.
// Within that span it reads the board only as far as the slug's time-join windows and those that may clash with them,
// and that bound changes no landing the join maps over the slug's span.
func ListLanded(src Sources, only string) ([]LandedRun, error) {
	var runs []LandedRun
	var deriving []int
	for _, tag := range src.Tags {
		slug, named := fabriclayout.ArchiveTagSlug(tag.Name)
		if !named || (only != "" && slug != only) {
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
		// The listing reads only which commit landed each run, so no landing is blamed for its freshness.
		opts := Options{FreshDays: 1, joinOnly: true, joinSlug: only}
		if only != "" {
			for _, index := range deriving {
				floor, err := earliestLanding(src, runs[index])
				if err != nil {
					return nil, err
				}
				if floor.IsZero() {
					opts.Since = time.Time{}
					break
				}
				if opts.Since.IsZero() || floor.Before(opts.Since) {
					opts.Since = floor
				}
			}
		}
		report, err := Compute(src, opts)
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

// earliestLanding returns a time before which the landing join maps no commit to run.
// The time join maps a commit committed after the opening of run's pair.
// The exact join maps the task commit named by the newest trailer above that opening, or a later commit holding it.
// So the time is the older of the opening and that task commit's committer time.
// The bound holds for the task commit, a merge naming it, a later squash of its tree,
// and a time-join window opened by a checkpoint of the run's own pair.
// It does not reproduce two mis-joins of the unbounded join itself.
// One maps an older parent-branch commit with the task commit's tree.
// The other maps a checkpoint of an earlier untagged pair of the slug.
// It is zero, the whole history, when the history below the tag ends before the pair's opening.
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

// classifyUnindexedTag decides whether a tag with no index row names a run that ended Done at Finalize.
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
// Files in its subdirectories are included, at any depth, read in one walk of the tag's tree.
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

// TreeReader is the read set an extract needs over one git repository.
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

// extractedSubtrees are the tree-relative slash directories an extract writes, each where the tag holds it.
func extractedSubtrees() []string {
	return []string{
		filepath.ToSlash(loomengine.DiscussionDirRel()),
		filepath.ToSlash(planparser.PlanDirRel()),
		filepath.ToSlash(loomengine.LoomReviewsDirRel()),
		filepath.ToSlash(loomengine.LandingDirRel()),
		filepath.ToSlash(driftengine.DirRel()),
		filepath.ToSlash(shedrun.KeptDirRel()),
	}
}

// ExtractLanded writes run's decision record, plan, reviews, landing, drift and kept records into dir.
// Each lands at its path relative to the run's tree.
// It writes regular and executable files only and lists the symlinks and submodules it left out.
// It refuses dir when it is, or holds, cwd.
// It also refuses dir when it is a symlink, not a directory, not empty, or has no existing parent.
// Each refusal names the way forward.
// It writes into the sibling directory named after dir with an extract suffix and renames that onto dir at the end.
// A failure leaves dir as it was.
// The one exception is a failed rename after an empty dir was removed, which leaves dir absent.
// It reads only tree and writes nothing outside dir and that sibling.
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
			return ExtractResult{}, fmt.Errorf("reportengine: the extract directory %s exists: remove it by its path, then run the extract again", sibling)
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

// checkExtractTarget applies the refusals on dir, in order, and reports whether dir exists as an empty directory.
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

// writeSubtrees writes each fixed subtree of run's tag below root and returns what it wrote and skipped.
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
			target := filepath.Join(root, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return ExtractResult{}, fmt.Errorf("reportengine: create the directory of %s: %w", target, err)
			}
			if err := os.WriteFile(target, content, mode); err != nil {
				return ExtractResult{}, fmt.Errorf("reportengine: write %s: %w", target, err)
			}
			result.Written = append(result.Written, rel)
		}
	}
	return result, nil
}
