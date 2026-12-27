// objectrestore.go finds the refs whose object the repository lacks and brings those objects back from origin.
// One such ref fails every fetch of the repository, so the restore reaches origin from a throwaway repository.

package gitrepo

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymtemp"
)

// restoreFetchBatch is how many objects one fetch of a restore names.
// It keeps the fetch's command line within Windows' command-line limit.
const restoreFetchBatch = 128

// restoredRefPrefix opens the refs that hold restored objects in the throwaway repository.
const restoredRefPrefix = "refs/restored/"

// MissingRefTips lists the refs that name an object the repository does not hold, sorted by name.
func (r *Repo) MissingRefTips() ([]RefTip, error) {
	tips, err := r.RefTips()
	if err != nil || len(tips) == 0 {
		return nil, err
	}
	var objects strings.Builder
	for _, tip := range tips {
		objects.WriteString(tip.Object + "\n")
	}
	stdout, err := r.runCheckedStdin(objects.String(), "cat-file", "--batch-check=%(objectname)")
	if err != nil {
		return nil, fmt.Errorf("gitrepo: look up the objects of the refs of %s: %w", r.path, err)
	}
	missing := map[string]bool{}
	for _, line := range strings.Split(stdout, "\n") {
		if object, isMissing := strings.CutSuffix(strings.TrimSpace(line), " missing"); isMissing {
			missing[object] = true
		}
	}
	return slices.DeleteFunc(tips, func(tip RefTip) bool { return !missing[tip.Object] }), nil
}

// fetchChecked runs `git fetch` with args and returns git's stdout.
// A fetch that fails over refs whose objects are missing here runs once more after their restore from origin.
// A non-zero exit returns *gitexec.GitError.
func (r *Repo) fetchChecked(args ...string) (string, error) {
	command := r.fetchCommand(args...)
	stdout, err := r.runChecked(command...)
	var gitErr *gitexec.GitError
	if errors.As(err, &gitErr) && !gitexec.IsTransportFailure(err) && r.restoreMissingObjects() {
		return r.runChecked(command...)
	}
	return stdout, err
}

// restoreMissingObjects fetches from origin the objects that refs name and the repository lacks.
// It moves and deletes no ref, and reports whether it restored any object.
// An object origin does not advertise stays missing, and a failure is only logged.
func (r *Repo) restoreMissingObjects() bool {
	missing, err := r.MissingRefTips()
	if err != nil {
		logger.Warn("gitrepo: looking for refs whose object is missing failed", "repo", r.path, "error", err)
		return false
	}
	if len(missing) == 0 {
		return false
	}
	listing, err := r.ListRemote(fetchRemote, RemoteQuery{})
	if err != nil {
		logger.Warn("gitrepo: refs name missing objects and origin cannot be listed", "repo", r.path, "refs", len(missing), "error", err)
		return false
	}
	advertised := map[string]bool{}
	for _, ref := range listing.Refs {
		advertised[ref.SHA] = true
	}
	var objects []string
	for _, tip := range missing {
		if advertised[tip.Object] {
			objects = append(objects, tip.Object)
		}
	}
	slices.Sort(objects)
	objects = slices.Compact(objects)
	if len(objects) == 0 {
		logger.Warn("gitrepo: refs name missing objects that origin does not hold", "repo", r.path, "refs", len(missing), "first", missing[0].Name)
		return false
	}
	if err := r.restoreFromOrigin(objects); err != nil {
		logger.Warn("gitrepo: restoring missing objects from origin failed", "repo", r.path, "objects", len(objects), "error", err)
		return false
	}
	logger.Info("gitrepo: missing objects restored from origin", "repo", r.path, "refs", len(missing), "objects", len(objects))
	return true
}

// restoreFromOrigin fetches objects, each with all it reaches, from origin into the repository's object store.
func (r *Repo) restoreFromOrigin(objects []string) error {
	commonDir, err := r.CommonDir()
	if err != nil {
		return err
	}
	url, err := gitexec.RemoteURL(r.gitDirArgs, r.path, fetchRemote, false)
	if err != nil {
		return fmt.Errorf("gitrepo: read the URL of %s in %s: %w", fetchRemote, r.path, err)
	}
	dir, err := lymtemp.MkdirTemp("object-restore-*")
	if err != nil {
		return fmt.Errorf("gitrepo: make a throwaway repository: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := r.Init(dir, InitQuery{Bare: true, NoTemplate: true}); err != nil {
		return err
	}
	throwaway := &Repo{path: dir, gitDirArgs: bareGitDirArgs, ctx: r.ctx}
	return throwaway.fetchObjectsInto(filepath.Join(commonDir, "objects"), absoluteLocalURL(r.path, url), objects)
}

// fetchObjectsInto fetches objects from the repository at url into the object store at objectDir.
// This repository gets a ref to each of them.
func (r *Repo) fetchObjectsInto(objectDir, url string, objects []string) error {
	env := []string{"GIT_OBJECT_DIRECTORY=" + objectDir}
	for batch := range slices.Chunk(objects, restoreFetchBatch) {
		// Maintenance here would prune the shared store by this repository's few refs, so it must never start.
		args := []string{"-c", "gc.auto=0", "-c", "maintenance.auto=false",
			"fetch", "--quiet", "--no-tags", "--no-auto-maintenance", "--no-write-fetch-head", "--no-write-commit-graph", url}
		for _, object := range batch {
			args = append(args, object+":"+restoredRefPrefix+object)
		}
		if _, err := r.runCheckedEnv(env, args...); err != nil {
			return fmt.Errorf("gitrepo: fetch %d missing objects from %s: %w", len(batch), url, err)
		}
	}
	return nil
}
