// prebuiltlost.go renders and finds the two lines about a vanished prebuilt lym binary.
// One is the notice a failed tier run prints, the other the line a call closes with when no failed run judged the code.

package gateslot

import "fmt"

const (
	// prebuiltLostPrefix opens the line closing a gate call whose runs lost their prebuilt lym binary.
	prebuiltLostPrefix = "lym gate test: prebuilt lym lost: "
	// prebuiltLostNoticePrefix opens the line about a failed tier run whose prebuilt lym binary is gone.
	prebuiltLostNoticePrefix = "gate test: prebuilt lym vanished: "
)

// PrebuiltLostNoticeLine renders the line a failed tier run prints when its prebuilt lym binary is gone.
// tier names the run, and holds no semicolon;
// bin is the binary's path.
// It speaks for that run alone: another failed run of the same call may still have judged the code.
func PrebuiltLostNoticeLine(tier, bin string) string {
	return fmt.Sprintf("%s%s; the prebuilt lym binary %s vanished while the run used it, so its failures need not judge the code",
		prebuiltLostNoticePrefix, tier, bin)
}

// FindPrebuiltLostNotice returns the run the first prebuilt-lost notice in log names, and false when log holds none.
func FindPrebuiltLostNotice(log string) (tier string, ok bool) {
	return findClosingRuns(log, prebuiltLostNoticePrefix)
}

// PrebuiltLostLine renders the line closing a gate call whose runs lost their prebuilt lym binary.
// The line applies only when no failed run of the call judged the code.
// runs names each such run with its exit code, and holds no semicolon.
// Tests that run the binary fail on its absence whatever the code,
// so the line means a call that judged no code.
func PrebuiltLostLine(runs string) string {
	return fmt.Sprintf("%s%s; the prebuilt lym binary of each vanished while its tests used it, and no other failed run judged the code; way forward: re-run the same command",
		prebuiltLostPrefix, runs)
}

// FindPrebuiltLost returns the runs the first prebuilt-lost closing line in log names, and false when log holds none.
func FindPrebuiltLost(log string) (runs string, ok bool) {
	return findClosingRuns(log, prebuiltLostPrefix)
}
