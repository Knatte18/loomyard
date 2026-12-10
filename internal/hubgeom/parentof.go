// parentof.go implements ParentOf, the one resolver of the parent every owner reader is handed.
// It also implements DriverOf, the pair whose dobby and orch drive an entry.

package hubgeom

import (
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// ParentOrchName returns the agent name of the orch that parents the entry slug:
// the orch of the pair DriverOf answers, or the prime's orch when it answers the prime.
// It serves a run driven from the prime, whose own worktree tells no parent.
// A hub with no recorded shortname yields "" and a warning, since no name can be formed.
// A read error from DriverOf is returned.
func ParentOrchName(prime *lymcwd.Location, slug string) (string, error) {
	shortname, found := fabricengine.ReadShortname(fabriclayout.BoltDir(prime.HubPath))
	if !found {
		logger.Warn("hubgeom: hub has no recorded shortname; the run's prompts name no parent", "slug", slug)
		return "", nil
	}
	driver, err := DriverOf(prime, slug)
	if err != nil {
		return "", err
	}
	return agentname.Format(shortname, driver, agentname.RoleOrch)
}

// DriverOf returns the slug of the pair whose dobby and orch drive the entry slug, "" meaning the prime.
// It is the parent ParentOf answers, unless the local board marks that parent a root-driven beam:
// such a beam runs neither, so the answer is the parent above it, walked up the same way.
// A read error from ParentOf or the board is returned.
func DriverOf(prime *lymcwd.Location, slug string) (string, error) {
	driver, err := ParentOf(prime, slug)
	if err != nil || driver == "" {
		return driver, err
	}
	tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(prime.HubPath))
	if err != nil {
		return "", fmt.Errorf("hubgeom: read the board for the driver of %q: %w", slug, err)
	}
	rootDriven := boardengine.RootDrivenBeams(tasks)
	visited := map[string]bool{slug: true}
	for driver != "" && rootDriven[driver] && !visited[driver] {
		visited[driver] = true
		if driver, err = ParentOf(prime, driver); err != nil {
			return "", err
		}
	}
	return driver, nil
}

// RootDriven reports whether the local board marks the beam slug root-driven, open and not landed.
func RootDriven(prime *lymcwd.Location, slug string) (bool, error) {
	tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(prime.HubPath))
	if err != nil {
		return false, fmt.Errorf("hubgeom: read the board for whether %q is root-driven: %w", slug, err)
	}
	return boardengine.RootDrivenBeams(tasks)[slug], nil
}

// ParentOf returns the slug of the pair that is the parent of the entry slug, "" meaning the prime.
// A pair's origin record decides, read over the prime's location, and its recorded parent worktree is the answer.
// The answer is the prime when the record names no parent worktree, the prime's worktree or its checked-out branch.
// The parent is never derived by matching the recorded branch against the pairs present here,
// so a member whose beam pair is absent on this machine still reads the beam as its parent.
// Only when the slug has no origin record does the local board decide, through the nearest open beam above the entry.
// A read error from the record, the worktree listing or the board is returned.
func ParentOf(prime *lymcwd.Location, slug string) (string, error) {
	origin, found, err := fabricengine.ReadOriginFor(prime, slug)
	if err != nil {
		return "", fmt.Errorf("hubgeom: read origin record for %q: %w", slug, err)
	}
	if !found {
		tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(prime.HubPath))
		if err != nil {
			return "", fmt.Errorf("hubgeom: read the board for the parent of %q: %w", slug, err)
		}
		return boardengine.ParentBeam(tasks, slug), nil
	}
	if origin.ParentWorktree == "" {
		return "", nil
	}
	entries, err := fabricengine.List(prime.AnchorPath())
	if err != nil {
		return "", fmt.Errorf("hubgeom: list the worktrees for the parent of %q: %w", slug, err)
	}
	for _, entry := range entries {
		if !entry.Main {
			continue
		}
		if origin.ParentBranch == entry.Branch || origin.ParentWorktree == filepath.Base(filepath.Clean(filepath.FromSlash(entry.Path))) {
			return "", nil
		}
	}
	return origin.ParentWorktree, nil
}
