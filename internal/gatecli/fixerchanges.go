// fixerchanges.go lists the files a card gate's cold fixer changed, as the worktree shows them and not as its reply says.

package gatecli

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
)

// fixerStartFile holds the worktree's content as it was before the run's cold fixer started.
const fixerStartFile = "fixer-start.json"

// worktreeContent is what a worktree holds at one moment.
type worktreeContent struct {
	// Tree is HEAD's tree.
	Tree string `json:"tree"`
	// Uncommitted maps the slash path of each uncommitted file to the digest of its content.
	Uncommitted map[string]string `json:"uncommitted"`
}

// readWorktreeContent returns what the git worktree at root holds now.
func readWorktreeContent(root string) (worktreeContent, error) {
	tree, _, err := headIdentity(root)
	if err != nil {
		return worktreeContent{}, err
	}
	entries, err := gitrepo.New(root).Status(gitrepo.StatusQuery{Untracked: gitrepo.UntrackedAll})
	if err != nil {
		return worktreeContent{}, err
	}
	content := worktreeContent{Tree: tree, Uncommitted: map[string]string{}}
	for _, entry := range entries {
		for _, path := range []string{entry.Path, entry.From} {
			if path == "" {
				continue
			}
			if content.Uncommitted[path], err = contentDigest(root, path); err != nil {
				return worktreeContent{}, err
			}
		}
	}
	return content, nil
}

// contentDigest returns a digest of the mode and content of the file at the slash path under root.
// It is "" for a path that holds no file, and covers the mode alone for a path that holds no regular file.
func contentDigest(root, path string) (string, error) {
	file := filepath.Join(root, filepath.FromSlash(path))
	info, err := os.Lstat(file)
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return "", nil
	case err != nil:
		return "", err
	case !info.Mode().IsRegular():
		return info.Mode().String(), nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s %x", info.Mode(), sha256.Sum256(data)), nil
}

// changedFiles returns the sorted slash paths of the files of the worktree at root that differ between before and after.
// after is the worktree as it stands now.
// A file committed in between counts, also when it was uncommitted with the same content before.
func changedFiles(root string, before, after worktreeContent) ([]string, error) {
	var changed []string
	if before.Tree != after.Tree {
		committed, err := gitrepo.New(root).ChangedPaths(before.Tree, after.Tree, gitrepo.DiffQuery{})
		if err != nil {
			return nil, err
		}
		changed = committed
	}
	for path, digest := range after.Uncommitted {
		if earlier, found := before.Uncommitted[path]; !found || earlier != digest {
			changed = append(changed, path)
		}
	}
	for path, earlier := range before.Uncommitted {
		if _, found := after.Uncommitted[path]; found {
			continue
		}
		digest, err := contentDigest(root, path)
		if err != nil {
			return nil, err
		}
		if digest != earlier {
			changed = append(changed, path)
		}
	}
	slices.Sort(changed)
	return slices.Compact(changed), nil
}

// recordFixerStart writes what the kit's worktree holds before the run's cold fixer starts.
// A failure is only logged, and the files the fixer changed are then reported as unknown.
func (d detachRun) recordFixerStart(kit cardFixerKit) {
	content, err := kit.content()
	var data []byte
	if err == nil {
		data, err = json.Marshal(content)
	}
	if err == nil {
		err = fsx.AtomicWriteBytes(d.path(fixerStartFile), data)
	}
	if err != nil {
		logger.Warn("gate run-detached: could not record the worktree's content before the cold fixer", "dir", d.dir, "cause", err)
	}
}

// fixerChangesText returns the report text naming the files changed since the run's cold fixer started.
// It says why when they are unknown.
// kit holds the worktree they are in, and what describes them.
func (d detachRun) fixerChangesText(kit cardFixerKit, what string) string {
	opening := fmt.Sprintf("\ngate test: %s, read from the worktree: ", what)
	before, found := readRunFile[worktreeContent](d.path(fixerStartFile))
	if !found {
		return opening + "unknown, since the worktree's content before the fixer was not recorded\n"
	}
	after, err := kit.content()
	var changed []string
	if err == nil {
		changed, err = changedFiles(kit.worktreeRoot, before, after)
	}
	switch {
	case err != nil:
		return fmt.Sprintf("%sunknown: %v\n", opening, err)
	case len(changed) == 0:
		return opening + "none\n"
	}
	return opening + "`" + strings.Join(changed, "`, `") + "`\n"
}
