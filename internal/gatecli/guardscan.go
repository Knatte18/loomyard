// guardscan.go finds the //lym:guard tests a call's guard step runs:
// the module it scans, the guard tests its listed runs leave out, and the watched ones its changes leave alone.

package gatecli

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
)

// guardScanDir returns the directory of the module the guard scan lists, relative to the worktree root unless absolute:
// the scope's own guard directory, else the -C directory of explicit targets, else tier0's dir.
func guardScanDir(cfg gateslot.Config, request testRequest, sc scope) (string, error) {
	switch {
	case sc.guardDir != "":
		return sc.guardDir, nil
	case request.dir != "":
		return request.dir, nil
	}
	tier0, err := cfg.Tier(0)
	if err != nil {
		return "", fmt.Errorf("gate test: %w", err)
	}
	return tier0.Dir, nil
}

// scanGuards fills sc.guards with the guard tests the scope's listed runs leave out, grouped by their file's tier.
// Those are the guard tests outside every package in which a listed run runs tests of their tier.
// It scans the module at sc.guardDir.
// A whole scope and an explicit-targets scope hold no package of that module, so every guard test counts as left out.
// A guard test of a tier outside sc.guardTiers is dropped, when the scope names those tiers.
// It scans the guard packages for `//lym:watch` markers too.
// When the scope read its changes, it drops each watched guard test those changes leave alone.
// A scan error is returned as the refusal.
func scanGuards(sc scope, root string) (scope, error) {
	moduleDir := resolveRunDir(root, sc.guardDir)
	all, err := impactset.ModuleGuardTests(moduleDir)
	if err != nil {
		return scope{}, errors.New(guardScanRefusal(moduleDir, err))
	}
	leftOut := map[string][]impactset.GuardTest{}
	for dir, tests := range all {
		for _, test := range tests {
			if sc.guardTiers != nil && !slices.Contains(sc.guardTiers, test.Tier) {
				continue
			}
			if !sc.listedPackages[test.Tier][path.Clean(dir)] {
				leftOut[dir] = append(leftOut[dir], test)
			}
		}
	}
	watched, err := impactset.FindWatchedTests(moduleDir, slices.Sorted(maps.Keys(leftOut)))
	if err != nil {
		return scope{}, errors.New(guardScanRefusal(moduleDir, err))
	}
	dropUnconcernedWatched(leftOut, watched, moduleRelative(root, sc.guardDir, sc.changed), sc.changesRead)
	sc.guards = guardsByTier(leftOut)
	return sc, nil
}

// dropUnconcernedWatched removes from guards, per package directory, each watched test that changes leave alone.
// changes are slash-separated and relative to the module the guards were scanned in.
// A guard test that no watch marker covers stays, and nothing is dropped when the changes were not read.
func dropUnconcernedWatched(guards map[string][]impactset.GuardTest, watched map[string][]impactset.WatchedTest, changes []string, changesRead bool) {
	if !changesRead {
		return
	}
	for dir, names := range impactset.UnwatchedTests(watched, changes) {
		guards[dir] = slices.DeleteFunc(guards[dir], func(test impactset.GuardTest) bool { return slices.Contains(names, test.Name) })
	}
}
