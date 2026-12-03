// unwire.go implements the Unwire verb, a full per-worktree deactivation of fabric wiring.

package fabricengine

import (
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// Unwire reverses every warp junction wired for the worktree at cwd, and their warp `.git/info/exclude` entries.
// With apply false it is a dry run: the result reports what an applied run would remove, with Applied false.
// A dry run still takes the exclude-file lock, creating the info directory and the lock file when they are absent.
// The junction names come from a full on-disk scan, so stale junctions outside the repo-wide pathspec are removed too.
// Ownership is decided by where a link resolves, so a hand-authored symlink checked into the warp repo is never removed.
// The anchor's `.scratch` link, every weft-side directory and every `.lym-anchor` marker are left intact,
// so a later `lym fabric reconcile` can rewire the worktree.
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
