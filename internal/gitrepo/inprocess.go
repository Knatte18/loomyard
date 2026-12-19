// inprocess.go holds the parts shared by the reads that answer in process where they can and through git elsewhere.
// They are the check that a handle may read in process, the resolution of a revision to its commit and the bounded walk.

package gitrepo

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"

	"github.com/Knatte18/loomyard/internal/gitexec"
)

// refStorageKey is the config key, lower-cased as a config listing holds it, that names a repository's ref backend.
const refStorageKey = "extensions.refstorage"

// filesRefStorage is the ref backend go-git reads, which a repository with no refStorage setting uses.
const filesRefStorage = "files"

// gitReadEnvVars are the variables that change what a git child reads.
// A child inherits them from this process, and a read in process follows none of them.
var gitReadEnvVars = []string{
	"GIT_INDEX_FILE",
	"GIT_COMMON_DIR",
	"GIT_OBJECT_DIRECTORY",
	"GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_NAMESPACE",
	"GIT_REPLACE_REF_BASE",
	"GIT_GRAFT_FILE",
	"GIT_SHALLOW_FILE",
}

// replaceRefPrefix begins the names of the refs that make git read one object in place of another.
const replaceRefPrefix = "refs/replace/"

// commitPeelSuffix asks git for the commit a revision names, peeling an annotated tag.
const commitPeelSuffix = "^{commit}"

// inProcessWalkLimit bounds the commits a reachability walk in process visits before it hands the question to git.
// git answers a reachability question on a long history from its commit graph in milliseconds.
// go-git decodes each commit it visits, so a walk past the bound costs more than the process it saves.
const inProcessWalkLimit = 500

// errAskGit ends a read in process that cannot answer as git would, so the caller asks git instead.
var errAskGit = errors.New("gitrepo: the read needs git")

// readsInProcess reports whether this handle's reads may go through go-git instead of git.
// A handle that runs git through a wrapper reads through git.
// So does a repository whose refs are in a backend other than files, which go-git cannot read.
// So does a process whose environment redirects what git reads, as GIT_INDEX_FILE does.
// A config that does not read in process answers false as well.
func (r *Repo) readsInProcess() bool {
	redirected := slices.ContainsFunc(gitReadEnvVars, func(name string) bool {
		_, set := os.LookupEnv(name)
		return set
	})
	if r.wrapped != nil || redirected {
		return false
	}
	listing, err := gitexec.RepositoryConfig(r.gitDirArgs, r.path)
	if err != nil {
		return false
	}
	for _, entry := range listing {
		if entry.Key == refStorageKey && !strings.EqualFold(entry.Value, filesRefStorage) {
			return false
		}
	}
	return true
}

// hasGrafts reports whether the repository holds a grafts file, which gives git other parents for a commit.
func (r *Repo) hasGrafts() bool {
	commonDir, err := r.CommonDir()
	if err != nil {
		// A handle with no geometry is on a bare repository, which is its own common directory.
		commonDir = r.path
	}
	_, err = os.Stat(filepath.Join(commonDir, "info", "grafts"))
	return !errors.Is(err, fs.ErrNotExist)
}

// commitOf resolves rev to the commit it names through go-git, peeling annotated tags.
// rev is a full-length hex object name, HEAD, or a full ref name under refs/, each with an optional ^{commit} suffix.
// Any other spelling, a name that resolves to nothing and a name whose object is no commit are errAskGit:
// git's own resolution of them, such as an abbreviated name or a short branch name, is not repeated here.
func commitOf(repo *git.Repository, rev string) (*object.Commit, error) {
	name := strings.TrimSuffix(rev, commitPeelSuffix)
	var hash plumbing.Hash
	switch {
	case validSHA(name) && sameFullSHA(name, name):
		hash = plumbing.NewHash(name)
	// go-git cleans a path such as `refs/heads/../heads/main` to a ref, where git refuses the name.
	// A linked worktree's per-worktree refs are its own, where go-git reads the main worktree's.
	case name == string(plumbing.HEAD) ||
		strings.HasPrefix(name, "refs/") && plainRefPath(name) && !hasAnyPrefix(name, perWorktreeRefPrefixes):
		ref, err := repo.Reference(plumbing.ReferenceName(name), true)
		if err != nil {
			return nil, errAskGit
		}
		hash = ref.Hash()
	default:
		return nil, errAskGit
	}

	for {
		obj, err := object.GetObject(repo.Storer, hash)
		if err != nil {
			return nil, errAskGit
		}
		switch typed := obj.(type) {
		case *object.Commit:
			return typed, nil
		case *object.Tag:
			hash = typed.Target
		default:
			return nil, errAskGit
		}
	}
}

// reaches reports whether ancestor is tip or reachable from tip, walking tip's history in process.
// A walk that visits inProcessWalkLimit commits without finding ancestor is errAskGit.
// So is a walk that meets a commit the store lacks, as in a shallow clone.
func reaches(tip, ancestor *object.Commit) (bool, error) {
	visited := 0
	found := false
	err := object.NewCommitPreorderIter(tip, nil, nil).ForEach(func(commit *object.Commit) error {
		if commit.Hash == ancestor.Hash {
			found = true
			return storer.ErrStop
		}
		visited++
		if visited >= inProcessWalkLimit {
			return errAskGit
		}
		return nil
	})
	if err != nil {
		return false, errAskGit
	}
	return found, nil
}

// reachesInProcess answers whether the commit ancestor names is tip or reachable from it, read in process.
// Both are revisions commitOf resolves.
// answered is false when this handle reads through git or the read in process cannot answer as git would.
// A repository with a replace ref or a grafts file is one where it cannot.
func (r *Repo) reachesInProcess(tip, ancestor string) (reachable, answered bool) {
	if !r.readsInProcess() || r.hasGrafts() {
		return false, false
	}
	reachable, err := readGoGit(r, func(repo *git.Repository) (bool, error) {
		replaced, err := readRefValues(repo, []string{replaceRefPrefix})
		if err != nil || len(replaced) > 0 {
			return false, errAskGit
		}
		tipCommit, err := commitOf(repo, tip)
		if err != nil {
			return false, err
		}
		ancestorCommit, err := commitOf(repo, ancestor)
		if err != nil {
			return false, err
		}
		return reaches(tipCommit, ancestorCommit)
	})
	if err != nil {
		return false, false
	}
	return reachable, true
}
