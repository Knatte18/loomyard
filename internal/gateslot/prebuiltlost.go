// prebuiltlost.go renders and finds the notice a failed tier run prints when its prebuilt lym binary has vanished.

package gateslot

import (
	"fmt"
	"strings"
)

// prebuiltLostNoticePrefix opens the line about a failed tier run whose prebuilt lym binary is gone.
const prebuiltLostNoticePrefix = "gate test: prebuilt lym vanished: "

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
	rest, ok := findLineAfter(log, prebuiltLostNoticePrefix)
	tier, _, _ = strings.Cut(rest, ";")
	return tier, ok
}
