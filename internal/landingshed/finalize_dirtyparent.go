// finalize_dirtyparent.go words Finalize's refusals of a parent pair whose code checkout holds uncommitted paths.

package landingshed

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabricengine"
)

// maxListedDirtyPaths caps how many dirty paths a refusal lists before it counts the rest.
const maxListedDirtyPaths = 20

// dirtyPathList renders the first paths, up to the listing cap, Go-quoted and joined by ", ".
// It ends the list with ", and N more" when there are more paths.
// Quoting keeps a path holding a space or a comma one item,
// and the form holds no line break.
func dirtyPathList(paths []string) string {
	shown := paths
	if len(shown) > maxListedDirtyPaths {
		shown = shown[:maxListedDirtyPaths]
	}
	quoted := make([]string, len(shown))
	for i, p := range shown {
		quoted[i] = strconv.Quote(p)
	}
	list := strings.Join(quoted, ", ")
	if more := len(paths) - len(shown); more > 0 {
		list += fmt.Sprintf(", and %d more", more)
	}
	return list
}

// dirtyParentSubject names the parent's code checkout and the tracked paths dirty in it.
func dirtyParentSubject(checkout string, paths []string) string {
	return fmt.Sprintf("the parent's code checkout %s has uncommitted tracked paths: %s", checkout, dirtyPathList(paths))
}

// DirtyParentRefusal words the refusal for a parent whose code checkout holds uncommitted tracked paths.
// It names the checkout, the paths (capped and quoted), and the way forward when the dirt is the only obstacle.
func DirtyParentRefusal(checkout string, paths []string) string {
	return fmt.Sprintf("%s; way forward: commit or discard them in %s with plain git, then %s",
		dirtyParentSubject(checkout, paths), checkout, gotoResumeStep(finalizeName))
}

// dirtyParentReason words the Stuck reason for a parent-side merge that the dirty guard refused.
// The reason takes one of two forms: a detached HEAD, when the guard error also reports one, or dirt alone.
func (fz *Finalize) dirtyParentReason(guardErr *fabricengine.MergeGuardError) string {
	checkout := guardErr.Checkout
	text := guardErr.Error()
	if guardErr.DetachedHead() {
		return fmt.Sprintf("%s: %s; way forward: check out the parent branch %q in %s with plain git, and when the checkout refuses to carry the changes, set them aside first with plain git and restore them on the branch after it; then commit them on the parent branch or discard them in %s with plain git; then %s",
			text, dirtyParentSubject(checkout, guardErr.DirtyPaths), fz.deps.ParentBranch, checkout, checkout, gotoResumeStep(finalizeName))
	}
	return text + ": " + DirtyParentRefusal(checkout, guardErr.DirtyPaths)
}
