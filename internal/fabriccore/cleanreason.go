// cleanreason.go holds the wording of the reason a pair of worktrees is not clean.

package fabriccore

import "strings"

// CleanReason words why a pair is not clean from the dirty status of each side.
// An empty status means that side is clean, and an empty result means the pair is clean.
// Both reasons join with "; ", code first, so an operator reads them as one line.
func CleanReason(codeDirty, recordsDirty string) string {
	var reasons []string
	if codeDirty != "" {
		reasons = append(reasons, "uncommitted code changes: "+codeDirty)
	}
	if recordsDirty != "" {
		reasons = append(reasons, "uncommitted state changes under `_lym`: "+recordsDirty)
	}
	return strings.Join(reasons, "; ")
}
