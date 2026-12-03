// unwire.go implements the Unwire verb, a full per-worktree deactivation of fabric wiring.
// Without `apply` the verb only reports what it would remove and changes nothing.
//
// Unwire leaves the repo-wide `weft:main` records (`<BoardDir>/_lym/config/fabric.yaml`) in place.
// It also leaves every worktree's `.lym-anchor` marker at its weft root in place.
// A later `lym fabric reconcile` still needs those records and markers to rewire.
// An applied Unwire removes every fabric junction on disk, except the anchor's `.scratch` link and its exclude line.
// It reverses the warp `.git/info/exclude` entries of the junctions it removes.
// It never deletes weft-side content: `_lym` and `.lym` are preserved.
// No committed `.gitignore` block needs reverting: `.lym` is excluded through `.git/info/exclude` alone.

package fabricengine

import (
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// Unwire reverses every warp junction wired for the worktree at cwd, and their warp `.git/info/exclude` entries.
// It is a full per-worktree deactivation of fabric wiring.
// With apply false it is a dry run: nothing is removed.
// The result then reports what an applied run would remove, with Applied false.
// A dry run still takes the exclude-file lock, creating the info directory and the lock file when they are absent.
// The junction names come from a full on-disk scan, so stale junctions outside the repo-wide pathspec are removed too.
// The anchor's `.scratch` link and its exclude line are kept.
// Ownership is decided by where a link resolves.
// A hand-authored symlink checked into the warp repo is never claimed or removed.
// It never deletes weft-side content: every weft-side directory, including `.lym`, is left intact.
// It never touches the repo-wide `weft:main` records or any worktree's `.lym-anchor` marker at its weft root.
// A later `lym fabric reconcile` can rewire this worktree.
func Unwire(cwd string, apply bool) (res fabriclayout.UnwireVerbResult, err error) {
	var rec *Mutations
	defer func() { res.Mutations = rec.Snapshot() }()

	l, err := lymcwd.Resolve(cwd)
	if err != nil {
		return fabriclayout.UnwireVerbResult{}, err
	}
	rec = NewMutations(l.HubPath)

	slug := filepath.Base(l.WorktreePath())

	names, err := scanOnDiskJunctionNames(l, slug)
	if err != nil {
		return fabriclayout.UnwireVerbResult{}, err
	}
	names = withoutScratchLink(names)

	facts := fabriccore.UnwireFacts{Applied: apply}
	if apply {
		junctionResult, err := UnwireJunctions(l, slug, names)
		rec.Extend(junctionResult.Mutated())
		if err != nil {
			return fabriclayout.UnwireVerbResult{}, err
		}
		facts.JunctionsRemoved = junctionResult.JunctionsRemoved
		facts.ExcludeChanged = junctionResult.ExcludeChanged
	} else {
		facts.JunctionsRemoved = names
		facts.ExcludeChanged, err = unseedGitExclude(rec, newSnapshotReader(l.HubPath, nil), l, slug, names, true)
		if err != nil {
			return fabriclayout.UnwireVerbResult{}, err
		}
	}

	// The weft-side _lym is only observed, never mutated, and .lym is left alone too.
	// It disappears with the weft worktree when the pair is torn down, and on Windows an open handle makes that fail.
	// The remedy is to stop the daemons and re-run.
	weftWorktree := RecordsWorktree(l)
	if _, statErr := os.Stat(weftWorktree); statErr != nil && !os.IsNotExist(statErr) {
		return fabriclayout.UnwireVerbResult{}, statErr
	} else if statErr == nil {
		facts.WeftPresent = true
		_, lymErr := os.Stat(WeftLymDirFor(l, slug))
		if lymErr != nil && !os.IsNotExist(lymErr) {
			return fabriclayout.UnwireVerbResult{}, lymErr
		}
		facts.WeftLymPresent = lymErr == nil
	}

	return fabriccore.UnwireVerdict(facts), nil
}
