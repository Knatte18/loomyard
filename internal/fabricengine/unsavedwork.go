// unsavedwork.go finds the work a worktree's removal would lose that a status of the worktree does not show:
// commits only its detached HEAD holds, and work inside its submodules.

package fabricengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// pathLoss returns why the act req asks for would lose work, and an empty text when it would lose none.
// A state that cannot be read is a reason too.
// req must declare a dirtiness of a scope.
func pathLoss(req pathRequest) string {
	dirty, _, err := worktreeDirty(req.dirtiness.scope, req.dirtiness.repo, req.target)
	switch {
	case err != nil:
		return err.Error()
	case dirty:
		return "worktree has uncommitted changes; use --force"
	case req.dirtiness.scope != scopeAll:
		return ""
	}
	work, err := unsavedWork(req.dirtiness.repo, req.target)
	switch {
	case err != nil:
		return err.Error()
	case work == "":
		return ""
	}
	return fabriccore.UnsavedWorkText(work)
}

// unsavedWork returns what removing the worktree at dir would lose besides its own uncommitted changes.
// The text names the first loss found and how to save it, and is empty when there is none.
// repo is the handle on dir.
func unsavedWork(repo *gitrepo.Repo, dir string) (string, error) {
	detached, err := repo.HeadDetached()
	if err != nil {
		return "", err
	}
	if detached {
		if work, err := detachedHeadWork(repo, "HEAD"); err != nil || work != "" {
			return work, err
		}
	}

	return worktreeSubmoduleWork(repo, dir)
}

// worktreeSubmoduleWork returns the first loss that removing the worktree at dir would bring to its submodules.
// A submodule repository that no checkout uses counts too.
// The text is empty when there is no loss.
// repo is the handle on dir.
func worktreeSubmoduleWork(repo *gitrepo.Repo, dir string) (string, error) {
	var judged []string
	work, err := submoduleWork(repo, dir, "", &judged)
	if err != nil || work != "" {
		return work, err
	}
	gitDir, err := repo.GitDir()
	if err != nil {
		return "", err
	}
	return unjudgedSubmoduleStore(filepath.Join(gitDir, "modules"), judged)
}

// PairSubmoduleWork returns the work that only the submodules of the pair of slug hold, in either of its worktrees.
// An archive of the pair's tips and uncommitted files does not cover such work, and a removal of the pair deletes it.
// The text names the submodule and how to save the work, and is empty when there is none.
// A worktree whose directory is gone is judged by the submodule repositories its registration still holds.
func PairSubmoduleWork(l *lymcwd.Location, slug string) (string, error) {
	recordsRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return "", err
	}
	for _, side := range []struct{ name, root, target string }{
		{"warp", l.WorktreePath(), WorktreePath(l, slug)},
		{"weft", recordsRoot, RecordsWorktreePath(l, slug)},
	} {
		work, err := registeredSubmoduleWork(side.root, filepath.Clean(side.target))
		if err != nil {
			return "", fmt.Errorf("check the submodules of the %s worktree: %w", side.name, err)
		}
		if work != "" {
			return "in the " + side.name + " worktree, " + work, nil
		}
	}
	return "", nil
}

// registeredSubmoduleWork returns the work only the submodules of the worktree at target hold.
// The text is empty when there is none.
// A target that the repository at repoDir does not register as a linked worktree has none.
func registeredSubmoduleWork(repoDir, target string) (string, error) {
	if pathPresent(target) {
		entries, err := List(repoDir)
		if err != nil {
			return "", err
		}
		if fabriccore.WorktreeListsLinked(entries, target) {
			return worktreeSubmoduleWork(gitrepo.New(target), target)
		}
	}
	commonDir, err := gitrepo.New(repoDir).CommonDir()
	if err != nil {
		return "", err
	}
	adminDir, err := worktreeAdminDir(commonDir, target)
	if err != nil || adminDir == "" {
		return "", err
	}
	return unjudgedSubmoduleStore(filepath.Join(adminDir, "modules"), nil)
}

// detachedHeadWork returns the loss of the commits only a detached HEAD at head holds, and an empty text for none.
// repo is a handle on any checkout of the repository.
func detachedHeadWork(repo *gitrepo.Repo, head string) (string, error) {
	count, err := repo.CountCommits(gitrepo.CommitQuery{
		Tips:     []string{head},
		HideRefs: []gitrepo.RefSet{gitrepo.LocalBranches, gitrepo.RemoteBranches, gitrepo.Tags},
	})
	if err != nil || count == 0 {
		return "", err
	}
	return fmt.Sprintf("its detached HEAD holds %d commit(s) that no branch or tag holds; create a branch at %s", count, head), nil
}

// submoduleWork returns the first loss found in the submodules of the checkout at dir, at any depth.
// A submodule's repository goes with the worktree, so only a remote-tracking branch counts as holding its commits.
// The commits judged are those of its HEAD, local branches, stash and each tag on a commit its HEAD reflog lists.
// The files at a submodule path with no checkout belong to no repository, so any of them is a loss.
// It adds the git dir of each submodule it judged to judged.
// prefix is the slash path of dir from the outermost worktree, and repo the handle on dir.
func submoduleWork(repo *gitrepo.Repo, dir, prefix string, judged *[]string) (string, error) {
	paths, err := repo.Submodules()
	if err != nil {
		return "", err
	}
	for _, rel := range paths {
		checkout, name := filepath.Join(dir, filepath.FromSlash(rel)), path.Join(prefix, rel)
		if !pathPresent(filepath.Join(checkout, gitEntryName)) {
			held, err := holdsEntries(checkout)
			if err != nil {
				return "", err
			}
			if held {
				return fmt.Sprintf("submodule path %s has no checkout, so its files belong to no repository; move them out", name), nil
			}
			continue
		}
		submodule := gitrepo.New(checkout)
		gitDir, err := submodule.GitDir()
		if err != nil {
			return "", err
		}
		*judged = append(*judged, gitDir)

		// A status of the outer worktree leaves submodules out.
		dirty, _, err := worktreeDirty(scopeAll, submodule, checkout)
		if err != nil {
			return "", err
		}
		if dirty {
			return fmt.Sprintf("submodule %s has uncommitted changes; commit and push them from the submodule", name), nil
		}
		local, err := submodule.RefTips("refs/heads", "refs/stash")
		if err != nil {
			return "", err
		}
		tips := []string{"HEAD"}
		for _, tip := range local {
			tips = append(tips, tip.Object)
		}
		tagged, err := taggedCommitsStoodOn(submodule)
		if err != nil {
			return "", err
		}
		tips = append(tips, tagged...)
		// A shallow boundary commit came from a remote, though no ref of it need reach the commit.
		shallow, err := submodule.ShallowCommits()
		if err != nil {
			return "", err
		}
		count, err := submodule.CountCommits(gitrepo.CommitQuery{Tips: tips, Hide: shallow, HideRefs: []gitrepo.RefSet{gitrepo.RemoteBranches}})
		if err != nil {
			return "", err
		}
		if count > 0 {
			return fmt.Sprintf("submodule %s holds %d commit(s), stashes included, that no remote-tracking branch of it holds; push them from the submodule", name, count), nil
		}
		if work, err := submoduleWork(submodule, checkout, name, judged); err != nil || work != "" {
			return work, err
		}
		// A submodule whose git dir is in its checkout stores its own submodules' repositories there.
		if work, err := unjudgedSubmoduleStore(filepath.Join(gitDir, "modules"), *judged); err != nil || work != "" {
			return work, err
		}
	}
	return "", nil
}

// taggedCommitsStoodOn returns the commit of each tag whose commit the HEAD reflog of repo lists.
// A checkout with no such reflog has none.
func taggedCommitsStoodOn(repo *gitrepo.Repo) ([]string, error) {
	tags, err := repo.ForEachRef("refs/tags")
	if err != nil {
		return nil, err
	}
	entries, err := repo.Reflog("HEAD")
	var gitErr *gitexec.GitError
	if err != nil && !errors.As(err, &gitErr) {
		return nil, err
	}
	stoodOn := make(map[string]bool, len(entries))
	for _, entry := range entries {
		stoodOn[entry.Value] = true
	}
	var commits []string
	for _, tag := range tags {
		// The listing may peel an annotated tag only once, which leaves a tag of a tag with no commit.
		commit, err := repo.VerifyCommit(tag.Name)
		switch {
		case errors.As(err, &gitErr):
			// The tag names a tree or a blob.
		case err != nil:
			return nil, err
		case stoodOn[commit]:
			commits = append(commits, commit)
		}
	}
	return commits, nil
}

// holdsEntries reports whether dir is a directory with anything in it; an absent one holds nothing.
func holdsEntries(dir string) (bool, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("list the submodule path %s: %w", dir, err)
	}
	return len(entries) > 0, nil
}

// goneWorktreeWork reads the registration of the worktree at target, whose directory is gone.
// It returns what dropping the registration would lose, and whether it is locked.
// The text is empty when there is nothing to lose, and when no registration is left.
// repo is the handle on repoDir, a checkout of the worktree's repository.
func goneWorktreeWork(repo *gitrepo.Repo, repoDir, target string) (work string, locked bool, err error) {
	commonDir, err := repo.CommonDir()
	if err != nil {
		return "", false, err
	}
	adminDir, err := worktreeAdminDir(commonDir, target)
	if err != nil || adminDir == "" {
		return "", false, err
	}
	locked = pathPresent(filepath.Join(adminDir, "locked"))
	work, err = unjudgedSubmoduleStore(filepath.Join(adminDir, "modules"), nil)
	if err != nil || work != "" {
		return work, locked, err
	}
	entries, err := List(repoDir)
	if err != nil {
		return "", false, err
	}
	for _, entry := range entries {
		if entry.Branch == detachedBranch && filepath.Clean(filepath.FromSlash(entry.Path)) == target {
			work, err = detachedHeadWork(repo, entry.Head)
			return work, locked, err
		}
	}
	return "", locked, nil
}

// worktreeAdminDir returns the directory under commonDir that registers the worktree at target,
// and an empty path when none does.
func worktreeAdminDir(commonDir, target string) (string, error) {
	root := filepath.Join(commonDir, "worktrees")
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("list the worktree registrations in %s: %w", root, err)
	}
	for _, entry := range entries {
		adminDir := filepath.Join(root, entry.Name())
		worktree, err := registeredWorktree(adminDir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if worktree == target {
			return adminDir, nil
		}
	}
	return "", nil
}

// registeredWorktree returns the path of the worktree that the registration directory adminDir names.
func registeredWorktree(adminDir string) (string, error) {
	content, err := os.ReadFile(filepath.Join(adminDir, "gitdir"))
	if err != nil {
		return "", fmt.Errorf("read the worktree registration %s: %w", adminDir, err)
	}
	// The file names the worktree's .git file, relative to the registration when git wrote a relative path.
	link := filepath.FromSlash(strings.TrimSpace(string(content)))
	if !filepath.IsAbs(link) {
		link = filepath.Join(adminDir, link)
	}
	return filepath.Dir(filepath.Clean(link)), nil
}

// submoduleCheckouts returns the slash paths, relative to dir, of the submodules checked out in the checkout at dir.
// A submodule's own submodules are left out.
// repo is the handle on dir.
func submoduleCheckouts(repo *gitrepo.Repo, dir string) ([]string, error) {
	paths, err := repo.Submodules()
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(paths, func(rel string) bool {
		return !pathPresent(filepath.Join(dir, filepath.FromSlash(rel), gitEntryName))
	}), nil
}

// unjudgedSubmoduleStore returns a loss naming a submodule repository under modulesDir that judged does not list.
// Such a repository has no checkout left, as after its submodule was removed from the index.
// The text is empty when there is none.
func unjudgedSubmoduleStore(modulesDir string, judged []string) (string, error) {
	stores, err := submoduleStores(modulesDir)
	if err != nil {
		return "", fmt.Errorf("list the submodule repositories in %s: %w", modulesDir, err)
	}
	for _, store := range stores {
		if !slices.ContainsFunc(judged, func(gitDir string) bool { return sameFile(store, gitDir) }) {
			// The repository still names its missing checkout as its work tree, which git refuses to run without.
			return fmt.Sprintf(`the submodule repository %[1]s has no checkout, so its commits cannot be judged; push any worth keeping with "git --git-dir=%[1]s --work-tree=%[1]s push origin <commit>:refs/heads/<branch>", then delete that directory`, store), nil
		}
	}
	return "", nil
}

// submoduleStores returns the git dirs of the submodule repositories under modulesDir, nested ones included.
// An absent modulesDir holds none.
func submoduleStores(modulesDir string) ([]string, error) {
	var stores []string
	err := filepath.WalkDir(modulesDir, func(at string, entry fs.DirEntry, err error) error {
		switch {
		case at == modulesDir && errors.Is(err, fs.ErrNotExist):
			return fs.SkipAll
		case err != nil:
			return err
		case !entry.IsDir() || !pathPresent(filepath.Join(at, "HEAD")):
			return nil
		}
		nested, err := submoduleStores(filepath.Join(at, "modules"))
		if err != nil {
			return err
		}
		stores = append(append(stores, at), nested...)
		return fs.SkipDir
	})
	return stores, err
}

// sameFile reports whether a and b name one existing file or directory.
func sameFile(a, b string) bool {
	aInfo, aErr := os.Stat(a)
	bInfo, bErr := os.Stat(b)
	return aErr == nil && bErr == nil && os.SameFile(aInfo, bInfo)
}

// removesSubmodules reports whether req asks for the removal of a worktree with submodules:
// one checked out, or a directory of their repositories.
func removesSubmodules(req pathRequest) bool {
	if req.dirtiness.scope != scopeAll {
		return false
	}
	checkouts, err := submoduleCheckouts(req.dirtiness.repo, req.target)
	if err != nil {
		return false
	}
	if len(checkouts) > 0 {
		return true
	}
	gitDir, err := req.dirtiness.repo.GitDir()
	return err == nil && pathPresent(filepath.Join(gitDir, "modules"))
}
