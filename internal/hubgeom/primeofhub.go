// primeofhub.go resolves a hub path to the location of the hub's prime worktree.

package hubgeom

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// PrimeOfHub returns the location of the prime worktree of the hub at hub.
// It asks each worktree of the hub that has its records sibling beside it which worktree is the main one.
// Any other git checkout in the hub directory, such as a standalone clone, has no records sibling,
// so it is never taken for the prime.
// An answer counts only when the main worktree it names lies in the hub directory.
// It fails when no answer counts.
// It also fails on more than one named prime, with an error naming each prime and the worktrees that name it.
func PrimeOfHub(hub string) (*lymcwd.Location, error) {
	children, err := os.ReadDir(hub)
	if err != nil {
		return nil, fmt.Errorf("read the hub %s: %w; way forward: check that the hub directory exists and can be read", hub, err)
	}
	var primeNames []string
	claimants := map[string][]string{}
	for _, child := range children {
		if !child.IsDir() || child.Name() == fabriclayout.BoltDirName {
			continue
		}
		location, err := lymcwd.ResolveWorktree(filepath.Join(hub, child.Name()))
		if err != nil {
			continue
		}
		if info, err := os.Stat(fabricengine.RecordsWorktree(location)); err != nil || !info.IsDir() {
			continue
		}
		primeName, found := mainWorktreeInHub(hub, location)
		if !found {
			continue
		}
		if !slices.Contains(primeNames, primeName) {
			primeNames = append(primeNames, primeName)
		}
		claimants[primeName] = append(claimants[primeName], location.WorktreeName)
	}
	switch len(primeNames) {
	case 0:
		return nil, fmt.Errorf("no worktree of the hub %s with a records sibling names a prime inside it, so its prime is unknown; "+
			"way forward: check that %s is a hub and that `git worktree list` succeeds in its prime worktree, "+
			"then restore a missing prime worktree or records sibling, or re-clone the hub", hub, hub)
	case 1:
		return lymcwd.NamedWorktree(hub, primeNames[0])
	default:
		described := make([]string, len(primeNames))
		for i, primeName := range primeNames {
			described[i] = fmt.Sprintf("%s (named by %s)", primeName, strings.Join(claimants[primeName], ", "))
		}
		return nil, fmt.Errorf("the hub %s holds more than one prime worktree with a records sibling, %s, so its prime is unknown; "+
			"way forward: move each checkout that is not the hub's own out of %s",
			hub, strings.Join(described, " and "), hub)
	}
}

// mainWorktreeInHub returns the directory name of the main worktree of the repository l belongs to.
// It reports false when that main worktree is not a child of the hub directory, or the worktree list cannot be read.
func mainWorktreeInHub(hub string, l *lymcwd.Location) (string, bool) {
	entries, err := fabricengine.List(l.AnchorPath())
	if err != nil {
		return "", false
	}
	mainIndex := slices.IndexFunc(entries, func(entry fabriclayout.WorktreeEntry) bool { return entry.Main })
	if mainIndex < 0 {
		return "", false
	}
	// Git may emit forward slashes.
	mainPath := filepath.Clean(filepath.FromSlash(entries[mainIndex].Path))
	name := filepath.Base(mainPath)
	// Compared as files, since git reports a resolved path where hub may run through a symlink.
	mainInfo, mainErr := os.Stat(mainPath)
	childInfo, childErr := os.Stat(filepath.Join(hub, name))
	if mainErr != nil || childErr != nil || !os.SameFile(mainInfo, childInfo) {
		return "", false
	}
	return name, true
}
