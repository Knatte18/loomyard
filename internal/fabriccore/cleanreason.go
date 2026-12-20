// cleanreason.go holds the wording of the reason a pair of worktrees is not clean.

package fabriccore

import "strings"

// CleanReason words why a pair is not clean from the dirty status of each side and the code side's unexcluded links.
// unexcludedLinks holds the repository-relative paths of lym's own links that git lists as untracked.
// Their reason names the exclude lines to add, since committing or deleting a link would be wrong.
// An empty status means that side is clean, and an empty result means the pair is clean.
// The reasons join with "; ", code first and links last, so an operator reads them as one line.
func CleanReason(codeDirty, recordsDirty string, unexcludedLinks []string) string {
	var reasons []string
	if codeDirty != "" {
		reasons = append(reasons, "uncommitted code changes: "+codeDirty)
	}
	if recordsDirty != "" {
		reasons = append(reasons, "uncommitted state changes under `_lym`: "+recordsDirty)
	}
	if len(unexcludedLinks) > 0 {
		lines := make([]string, len(unexcludedLinks))
		for i, link := range unexcludedLinks {
			lines[i] = "/" + link
		}
		reasons = append(reasons, "lym's own links that git does not ignore: "+strings.Join(unexcludedLinks, ", ")+
			"; add the lines "+strings.Join(lines, ", ")+" to the repository's info/exclude, neither commit nor delete the links, then re-step")
	}
	return strings.Join(reasons, "; ")
}
