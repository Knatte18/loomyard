// replaypick.go writes a replay's picked commits as objects, so a branch moves onto them only once all of them exist.

package fabricengine

import (
	"errors"
	"slices"

	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// emptyTreeSHA names the tree that holds no file, which git knows in every repository.
const emptyTreeSHA = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// writePicks writes the change of each of commits, oldest first, as a new commit on top of onto, and returns the last.
// A commit that changes no path, or whose change is already there, is left out and returned in dropped.
// It moves no ref and touches neither the index nor the working tree.
// A commit that does not apply returns a *replayConflict.
func writePicks(repo *gitrepo.Repo, onto string, commits []string) (tip string, dropped []string, err error) {
	tip = onto
	for _, commit := range commits {
		picked, err := writePick(repo, tip, commit)
		if err != nil {
			return "", nil, err
		}
		if picked == tip {
			dropped = append(dropped, commit)
		}
		tip = picked
	}
	return tip, dropped, nil
}

// writePick writes the change of commit as a new commit on top of tip and returns it.
// The new commit keeps the message and author of commit.
// It returns tip when commit changes nothing there.
func writePick(repo *gitrepo.Repo, tip, commit string) (string, error) {
	detail, err := repo.CommitDetail(commit)
	if err != nil {
		return "", err
	}
	if len(detail.Paths) == 0 {
		return tip, nil
	}
	parents, err := repo.CommitParents(commit)
	if err != nil {
		return "", err
	}
	var parent string
	switch len(parents) {
	case 0:
		if parent, err = repo.WriteCommitTree(emptyTreeSHA, nil, "empty base"); err != nil {
			return "", err
		}
	case 1:
		parent = parents[0]
	default:
		return "", &replayConflict{commit: commit, cause: errors.New("the commit is a merge, so it has no single change to pick")}
	}

	merged, err := repo.MergeTreeFrom(parent, tip, commit)
	if err != nil {
		return "", err
	}
	if !merged.Clean {
		return "", &replayConflict{commit: commit, paths: stagePaths(merged.Stages), cause: errors.New("its change overlaps one already there")}
	}
	tipTree, err := repo.CommitTree(tip)
	if err != nil {
		return "", err
	}
	if merged.Tree == tipTree {
		return tip, nil
	}
	author, err := repo.AuthorOf(commit)
	if err != nil {
		return "", err
	}
	return repo.WriteCommitTreeAs(merged.Tree, []string{tip}, detail.Message, author)
}

// stagePaths returns the paths of stages, sorted, each once.
func stagePaths(stages []gitrepo.IndexStage) []string {
	var paths []string
	for _, stage := range stages {
		paths = append(paths, stage.Path)
	}
	slices.Sort(paths)
	return slices.Compact(paths)
}
