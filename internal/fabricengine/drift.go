// drift.go implements Healthy, the stateless check that a warp worktree and its weft sibling are in sync.
// It checks branch correspondence and the health of every wired junction.

package fabricengine

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// Healthy reports whether the warp worktree and its paired weft worktree are in sync.
// It keeps no state between calls.
// It returns (false, reason, nil) when out of sync, and (false, HealthReason{}, err) on a system error.
func Healthy(l *lymcwd.Location) (ok bool, reason fabriclayout.HealthReason, err error) {
	// readBranch answers an unborn branch, the state of the weft primary just after a clone of an empty remote,
	// so a just-cloned hub does not hard-error loom's preflight.
	warpBranch, err := readBranch(l.WorktreePath())
	if err != nil {
		return false, fabriclayout.HealthReason{}, fmt.Errorf("get warp branch: %w", err)
	}

	weftWorktree := RecordsWorktree(l)
	weftBranch, err := readBranch(weftWorktree)
	if err != nil {
		return false, fabriclayout.HealthReason{}, fmt.Errorf("get weft branch: %w", err)
	}

	// A load failure of the wired name-set becomes a verdict with CauseConfigLoadFailed, not a Go error,
	// so the caller treats it as a failed check rather than an aborted preflight.
	names, configErr := RepoWiredNames(l)
	reason, err = fabriccore.JudgePairHealth(
		warpBranch, weftBranch, configErr, names, readWarpJunctionFacts(WarpJunctionsHere(l, names)),
	)
	if err != nil {
		return false, fabriclayout.HealthReason{}, err
	}
	return reason == fabriclayout.HealthReason{}, reason, nil
}

// readWarpJunctionFacts returns a reader of the facts of one named junction, read lazily.
// A real directory where the junction belongs reads as present and not a link, so it never looks merely missing.
func readWarpJunctionFacts(junctions []WarpJunction) func(name string) (fabriccore.JunctionFacts, error) {
	byName := make(map[string]WarpJunction, len(junctions))
	for _, j := range junctions {
		byName[j.Name] = j
	}
	return func(name string) (fabriccore.JunctionFacts, error) {
		j := byName[name]
		facts := fabriccore.JunctionFacts{Name: j.Name, Link: j.Link, Target: j.Target}
		if _, err := os.Lstat(j.Link); err != nil {
			if os.IsNotExist(err) {
				return facts, nil
			}
			return facts, fmt.Errorf("check warp junction: %w", err)
		}
		facts.LinkPresent = true

		isLink, err := fslink.IsLink(j.Link)
		if err != nil {
			return facts, fmt.Errorf("check warp junction: %w", err)
		}
		if !isLink {
			return facts, nil
		}
		facts.IsLink = true

		linkTarget, err := fslink.PointsTo(j.Link)
		if err != nil {
			return facts, fmt.Errorf("resolve warp junction: %w", err)
		}
		weftTargetResolved, err := filepath.EvalSymlinks(j.Target)
		if err != nil {
			return facts, fmt.Errorf("resolve weft target: %w", err)
		}
		facts.TargetResolves = true
		facts.ResolvedLink = filepath.Clean(linkTarget)
		facts.ResolvedTarget = filepath.Clean(weftTargetResolved)
		return facts, nil
	}
}
