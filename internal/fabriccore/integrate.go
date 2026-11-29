// integrate.go holds the rules of replaying local records commits onto their upstream:
// which commits are skipped, how each changed path is carried and the wording of a conflict stop.

package fabriccore

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// IntegrateChangeVerdict says how one changed path of a replayed commit is carried onto the build.
type IntegrateChangeVerdict string

const (
	// IntegrateChangeHeld is a change the build already holds.
	IntegrateChangeHeld IntegrateChangeVerdict = "held"
	// IntegrateChangeApply is a change to apply to the build.
	IntegrateChangeApply IntegrateChangeVerdict = "apply"
	// IntegrateChangeConflict is a path the build holds differently from both sides of the change.
	IntegrateChangeConflict IntegrateChangeVerdict = "conflict"
)

// JudgeIntegrateChange judges one changed path by the blob the build holds there and the commit's old and new blobs.
// An empty blob is an absent file.
func JudgeIntegrateChange(current, oldBlob, newBlob string) IntegrateChangeVerdict {
	switch current {
	case newBlob:
		return IntegrateChangeHeld
	case oldBlob:
		return IntegrateChangeApply
	}
	return IntegrateChangeConflict
}

// IntegrateSkipsCommit reports whether a commit with the changed paths is left out of the replay:
// one that changed the anchor marker file.
func IntegrateSkipsCommit(paths []string, marker string) bool {
	return slices.Contains(paths, marker)
}

// IntegrateConflictText words the stop on the local commit sha of the records worktree at weftPath.
// It names the paths in conflicts, which the upstream changed too, and lists the manual steps.
// A tag on the local tip head keeps every dropped commit reachable until the saved changes are written back at target.
func IntegrateConflictText(weftPath, sha, head, target string, conflicts []string) string {
	slug := filepath.Base(weftPath)
	if warpSlug, ok := fabriclayout.WeftWarpSlug(slug); ok {
		slug = warpSlug
	}
	return fmt.Sprintf("local commit %s changed %s, which the upstream changed too; "+
		"tag the local tip by hand (`git -C %s tag archive/%s/%s %s`), "+
		"save the changes of %s and of every later local commit outside the weft, "+
		"reset the weft branch by hand to its parent (`git -C %s reset --keep %s^`), "+
		"re-run `lym fabric anchor %s --set %s`, "+
		"then write the saved changes back at %s and commit them; the tag keeps every dropped commit reachable until they are back",
		sha, strings.Join(conflicts, ", "),
		weftPath, slug, head, head,
		sha,
		weftPath, sha,
		slug, target,
		target)
}
