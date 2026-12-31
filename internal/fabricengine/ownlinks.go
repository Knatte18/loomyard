// ownlinks.go checks that the links of a code worktree still lead to the records of its own pair.

package fabricengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// CheckOwnLinks returns an error unless each junction of l's worktree is a link to the folder of its own pair's records.
// The scratch link may be missing or a real folder, and must otherwise lead to the pair's own too.
// An agent that writes the code worktree can replace a link, and lym would then read and write where the new one leads.
func CheckOwnLinks(l *lymcwd.Location) error {
	names, err := RepoWiredNames(l)
	if err != nil {
		return err
	}
	for _, junction := range WarpJunctionsHere(l, names) {
		// Without strict a link that leads nowhere reads as one that differs, and so gets the way forward.
		facts, err := readJunctionFacts(junction, false)
		if err != nil {
			return err
		}
		if !facts.IsLink || facts.ResolvedLink != facts.ResolvedTarget {
			return foreignLinkError(junction)
		}
	}
	scratch := WarpJunction{Name: scratchDirName, Link: ScratchLinkPath(l.AnchorPath()), Target: ScratchLinkTargetHere(l)}
	facts, err := readJunctionFacts(scratch, false)
	if err != nil {
		return err
	}
	if facts.LinkPresent && (!facts.TargetResolves || facts.IsLink && facts.ResolvedLink != facts.ResolvedTarget) {
		return foreignLinkError(scratch)
	}
	return nil
}

// foreignLinkError returns the error of a junction that does not lead to its target.
func foreignLinkError(junction WarpJunction) error {
	return fmt.Errorf("fabric: %s does not link to %s, the folder of its own pair, so no agent starts in the worktree; "+
		"way forward: see what stands there, move away what is worth keeping, and run `lym fabric reconcile`", junction.Link, junction.Target)
}
