// mergetree.go merges two commits without touching a worktree or an index.

package gitrepo

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/gitexec"
)

// IndexStage is one path's entry of a conflicted merge.
type IndexStage struct {
	// Mode is the entry's file mode in git's octal form, such as "100644".
	Mode string
	// Object is the entry's object name.
	Object string
	// Stage is 1, 2 or 3 for the base, our and their side of a conflict.
	Stage int
	// Path is the entry's slash-separated path relative to the checkout root.
	Path string
}

// MergeTreeResult is the outcome of merging two commits without touching a worktree or an index.
type MergeTreeResult struct {
	// Tree is the merged tree;
	// on a conflicted merge it holds each conflicted file with its conflict markers.
	Tree string
	// Clean reports whether the merge had no conflicts.
	Clean bool
	// Stages holds the conflicted paths' entries in git's order, and is empty on a clean merge.
	Stages []IndexStage
}

// MergeTreeStages merges the commits ours and theirs without touching the index or the worktree.
// A conflicted merge is not an error: the result then holds the conflicted paths' entries.
func (r *Repo) MergeTreeStages(ours, theirs string) (MergeTreeResult, error) {
	return r.mergeTreeStages(ours, theirs)
}

// MergeTreeFrom merges the commits ours and theirs as if base were their one merge base.
// With theirs' parent as base, that applies theirs' own change onto ours.
// It touches neither the index nor the worktree.
// A conflicted merge is not an error: the result then holds the conflicted paths' entries.
func (r *Repo) MergeTreeFrom(base, ours, theirs string) (MergeTreeResult, error) {
	if !validSHA(base) {
		return MergeTreeResult{}, ErrInvalidSHA
	}
	return r.mergeTreeStages(ours, theirs, "--merge-base="+base)
}

// mergeTreeStages merges the commits ours and theirs under the extra merge-tree options.
// A conflicted merge is not an error: the result then holds the conflicted paths' entries.
func (r *Repo) mergeTreeStages(ours, theirs string, options ...string) (MergeTreeResult, error) {
	if !validSHA(ours) || !validSHA(theirs) {
		return MergeTreeResult{}, ErrInvalidSHA
	}
	args := append([]string{"merge-tree", "--write-tree", "-z", "--no-messages"}, options...)
	stdout, err := r.runChecked(append(args, ours, theirs)...)
	var gitErr *gitexec.GitError
	if err != nil && !(errors.As(err, &gitErr) && gitErr.ExitCode == 1) {
		return MergeTreeResult{}, fmt.Errorf("gitrepo: merge-tree %s %s in %s: %w", ours, theirs, r.path, err)
	}
	records := nulFields(stdout)
	if len(records) == 0 || !validSHA(records[0]) {
		return MergeTreeResult{}, fmt.Errorf("gitrepo: merge-tree %s %s in %s: unexpected output %q", ours, theirs, r.path, stdout)
	}
	stages, parseErr := parseIndexStages(records[1:])
	if parseErr != nil {
		return MergeTreeResult{}, parseErr
	}
	return MergeTreeResult{Tree: records[0], Clean: err == nil, Stages: stages}, nil
}

// parseIndexStages parses records of the form "<mode> <object> <stage>\t<path>".
func parseIndexStages(records []string) ([]IndexStage, error) {
	var stages []IndexStage
	for _, record := range records {
		info, path, found := strings.Cut(record, "\t")
		fields := strings.Fields(info)
		if !found || len(fields) != 3 {
			return nil, fmt.Errorf("gitrepo: unexpected index entry %q", record)
		}
		stage, err := strconv.Atoi(fields[2])
		if err != nil {
			return nil, fmt.Errorf("gitrepo: unexpected index entry %q: %w", record, err)
		}
		stages = append(stages, IndexStage{Mode: fields[0], Object: fields[1], Stage: stage, Path: path})
	}
	return stages, nil
}
