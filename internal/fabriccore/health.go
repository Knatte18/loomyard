// health.go holds the rules of whether a warp worktree and its weft sibling are in sync.
// They cover the health verdict of a pair and the verdict of its junctions,
// and the status line a pair report derives from them.

package fabriccore

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// JudgePairHealth says whether a warp worktree and its weft sibling are in sync.
// The checks run in order and the first failure is the verdict.
// The first check compares the weft branch with the branch paired with the warp branch.
// The next reports a failure to load the wired names, and the last reads each junction in turn.
// A zero verdict means the pair is in sync.
// readJunction reads one named junction and is called only for the junctions the verdict reaches,
// so an unreadable junction after the first unhealthy one never turns a verdict into an error.
// The error is the first one readJunction returns.
func JudgePairHealth(
	warpBranch, weftBranch string,
	configLoadErr error,
	names []string,
	readJunction func(name string) (JunctionFacts, error),
) (fabriclayout.HealthReason, error) {
	expectedWeftBranch := fabriclayout.RecordsBranchName(warpBranch)
	if weftBranch != expectedWeftBranch {
		return fabriclayout.HealthReason{
			Cause:  fabriclayout.CauseBranchMismatch,
			Detail: fmt.Sprintf("fabric out of sync: on %s (want %s)", warpBranch, expectedWeftBranch),
		}, nil
	}
	return JudgeJunctionsHealth(configLoadErr, names, readJunction)
}

// JudgeJunctionsHealth says whether every wired junction exists and points at its weft target.
// A failure to load the wired names is a verdict, not an error.
// Each junction is judged in the order of names, and the first unhealthy one is the verdict.
// A zero verdict means every junction is healthy.
// readJunction reads one named junction and is called only for the junctions the verdict reaches.
// The error is the first one readJunction returns.
func JudgeJunctionsHealth(
	configLoadErr error,
	names []string,
	readJunction func(name string) (JunctionFacts, error),
) (fabriclayout.HealthReason, error) {
	if configLoadErr != nil {
		return fabriclayout.HealthReason{
			Cause:  fabriclayout.CauseConfigLoadFailed,
			Detail: fmt.Sprintf("junction check unavailable: cannot load fabric.yaml: %v", configLoadErr),
		}, nil
	}
	for _, name := range names {
		facts, err := readJunction(name)
		if err != nil {
			return fabriclayout.HealthReason{}, err
		}
		if reason := judgeJunctionHealth(facts); reason != (fabriclayout.HealthReason{}) {
			return reason, nil
		}
	}
	return fabriclayout.HealthReason{}, nil
}

// JudgeWarpJunctions says whether every junction a code worktree wires exists and points at its weft target.
// A pair's status and the reconcile sweep report its verdict.
// The reason of an unhealthy verdict names the first unhealthy junction after "warp ".
// A junction that cannot be read is unhealthy, with the read's failure as the reason.
func JudgeWarpJunctions(configLoadErr error, names []string, readJunction func(name string) (JunctionFacts, error)) (healthy bool, reason string) {
	verdict, err := JudgeJunctionsHealth(configLoadErr, names, readJunction)
	switch {
	case err != nil:
		return false, err.Error()
	case verdict != (fabriclayout.HealthReason{}):
		return false, "warp " + verdict.Detail
	}
	return true, ""
}

// judgeJunctionHealth classifies one junction as missing, not a link, pointing elsewhere, or healthy (the zero reason).
func judgeJunctionHealth(facts JunctionFacts) fabriclayout.HealthReason {
	switch {
	case !facts.LinkPresent:
		return fabriclayout.HealthReason{
			Cause:  fabriclayout.CauseJunctionMissing,
			Detail: fmt.Sprintf("%s junction missing", facts.Name),
		}
	case !facts.IsLink:
		return fabriclayout.HealthReason{
			Cause:  fabriclayout.CauseNotAJunction,
			Detail: fmt.Sprintf("%s is not a junction", facts.Name),
		}
	case facts.ResolvedLink != facts.ResolvedTarget:
		return fabriclayout.HealthReason{
			Cause:  fabriclayout.CauseJunctionPointsElsewhere,
			Detail: fmt.Sprintf("%s junction points elsewhere", facts.Name),
		}
	}
	return fabriclayout.HealthReason{}
}

// JudgePairSync says whether a pair is in sync and, when it is not, why.
// The weft branch must be the branch paired with the warp branch, and the junctions must be healthy.
// The branch check comes first, so a branch mismatch hides an unhealthy junction.
// The reason is empty when the pair is in sync, and junctionReason when only the junctions fail.
func JudgePairSync(warpBranch, weftBranch string, junctionHealthy bool, junctionReason string) (inSync bool, driftReason string) {
	expectedWeftBranch := fabriclayout.RecordsBranchName(warpBranch)
	switch {
	case weftBranch != expectedWeftBranch:
		return false, fmt.Sprintf("warp on %s, weft on %s (want %s)", warpBranch, weftBranch, expectedWeftBranch)
	case !junctionHealthy:
		return false, junctionReason
	}
	return true, ""
}

// ScanFailurePollution is the pollution entry that records a failed scan of the warp index.
// Its Remedy is empty, which marks that no automated remedy applies.
func ScanFailurePollution(scanErr error) fabriclayout.PollutionEntry {
	return fabriclayout.PollutionEntry{Path: fmt.Sprintf("<scan error: %v>", scanErr)}
}
