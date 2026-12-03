// junction.go wires the warp-to-weft directory junctions of a fabric worktree pair, atomically and idempotently.
// It is keyed by the worktree's slug and refuses a warp that holds a real directory predating its weft.
// Wiring ends by linking the anchor's `.scratch` into the weft-side `.lym`, in scratchlink.go.

package fabricengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// WorktreePath returns the path to a sibling worktree with the given slug, directly under the hub.
func WorktreePath(l *lymcwd.Location, slug string) string {
	return filepath.Join(l.HubPath, slug)
}

// WarpLymLinkHere returns the path to the _lym junction link in the current warp worktree.
// It is the warp-side end of the junction that points into the paired weft worktree.
func WarpLymLinkHere(l *lymcwd.Location) string {
	return filepath.Join(l.WorktreePath(), l.AnchorRel, lymdirs.LymDirName)
}

// LymJunctionWiredHere reports whether the current warp worktree's _lym is a link, as wiring leaves it.
// A pair still being created has no link there yet.
// A reader that goes through the path before then reads nothing and must create nothing there.
func LymJunctionWiredHere(l *lymcwd.Location) (bool, error) {
	return fslink.IsLink(WarpLymLinkHere(l))
}

// WarpJunction represents a directory junction in the warp worktree that links to a weft directory.
type WarpJunction struct {
	Name   string // Name is the directory name (e.g., "_lym")
	Link   string // Link is the warp-side path to the junction
	Target string // Target is the weft-side path the junction points to
}

// WarpJunctions returns one record per name in names, in the order given.
// Each record holds the warp-side Link, under the worktree of slug, and the weft-side Target.
func WarpJunctions(l *lymcwd.Location, slug string, names []string) []WarpJunction {
	junctions := make([]WarpJunction, 0, len(names))
	for _, name := range names {
		junctions = append(junctions, WarpJunction{
			Name:   name,
			Link:   filepath.Join(WorktreePath(l, slug), l.AnchorRel, name),
			Target: filepath.Join(RecordsWorktreePath(l, slug), l.AnchorRel, name),
		})
	}
	return junctions
}

// WarpJunctionsHere returns one record per name in names, in the order given, for the current worktree.
// Each record holds the warp-side Link, under the current worktree, and the weft-side Target.
// It serves health checks that run in the current worktree and have no slug.
func WarpJunctionsHere(l *lymcwd.Location, names []string) []WarpJunction {
	junctions := make([]WarpJunction, 0, len(names))
	for _, name := range names {
		junctions = append(junctions, WarpJunction{
			Name:   name,
			Link:   filepath.Join(l.WorktreePath(), l.AnchorRel, name),
			Target: filepath.Join(RecordsWorktree(l), l.AnchorRel, name),
		})
	}
	return junctions
}

// WireJunctionsWith creates the warp junctions for names of the worktree of slug and seeds their git-exclude entries.
// It records every junction it creates or re-points into rec.
// names is the filtered set of wired names; the caller supplies it.
// The scratch step runs after the junctions and never fails wiring; a leave or failure is logged as a warning.
// It is idempotent and returns an error if the warp holds a real directory that predates weft.
func WireJunctionsWith(rec *Mutations, l *lymcwd.Location, slug string, names []string) error {
	return wireJunctionsWith(rec, newSnapshotReader(l.HubPath, nil), l, slug, names)
}

// wireJunctionsWith creates the warp junctions for names of the worktree of slug and seeds their git-exclude entries.
// It records every junction it creates or re-points into rec.
// The scratch step runs after the junctions and never fails wiring; a leave or failure is logged as a warning.
// The pair's repositories are opened through reader.
func wireJunctionsWith(rec *Mutations, reader *snapshotReader, l *lymcwd.Location, slug string, names []string) error {
	if err := wireJunctionSet(rec, reader, l, slug, names); err != nil {
		return err
	}

	// The scratch step never fails wiring.
	// Its leave or failure report goes to the log, since the wiring verbs' results carry no detail field.
	if outcome := wireScratchLink(rec, reader, l, slug); outcome.left != "" {
		logger.Warn("fabric: scratch link not wired", "slug", slug, "left", outcome.left)
	}
	return nil
}

// wireJunctionSet creates the warp junctions for names and seeds the weft-side exclude.
// It also appends the junction names to the warp git-exclude and seeds the warp exclude list.
// It loads the fabric config first, so a load failure fails the wiring before anything is written.
// It records every change into rec.
// The pair's repositories are opened through reader.
func wireJunctionSet(rec *Mutations, reader *snapshotReader, l *lymcwd.Location, slug string, names []string) error {
	cfg, err := LoadConfig(ConfigDirs(l))
	if err != nil {
		return fmt.Errorf("load fabric config for wiring %s: %w", slug, err)
	}

	if err := seedLymJunction(rec, l, slug, names); err != nil {
		return err
	}

	// Seed the weft-side .lym exclude here as well as from ensureWeftLockDir.
	// seedLymJunction has just materialised the weft-side target.
	// So the exclude entry exists before anything writes into .lym.
	// Without it, scratch shows as untracked dirt and trips Remove's no-force dirty gate.
	// ensureWeftLockDir still seeds it on the self-healing path for machines that never re-wire.
	// Resolve the path with RecordsWorktreePath(l, slug), not a junction's Target parent:
	// that parent is the worktree root only when AnchorRel is ".", and a subdirectory otherwise.
	weftPath := RecordsWorktreePath(l, slug)
	if err := seedWeftArtifactExcludes(reader.repo(weftPath), weftPath); err != nil {
		return err
	}

	if err := seedGitExclude(rec, reader, l, slug, names); err != nil {
		return err
	}

	warpPath := WorktreePath(l, slug)
	return seedWarpExcludeLines(rec, reader.repo(warpPath), warpPath, l.AnchorRel, cfg.WarpExcludePaths())
}

// seedLymJunction creates, verifies, or re-points the warp junctions pointing to weft directories.
// It materializes each junction's weft-side target before any check.
// A correct link is left alone; a dangling or wrong link is re-pointed; a real directory is refused.
// rec is the calling verb's recorder, which the re-point and creation steps write to.
func seedLymJunction(rec *Mutations, l *lymcwd.Location, slug string, names []string) error {
	junctions := WarpJunctions(l, slug, names)
	container := WorktreePath(l, slug)
	links := junctionLinks(junctions)

	for _, j := range junctions {
		link := j.Link
		target := j.Target

		// Materialise the weft-side target before the checks below, which resolve it.
		if err := os.MkdirAll(target, 0o755); err != nil {
			return fmt.Errorf("materialise weft target %s: %w", target, err)
		}

		facts, err := readJunctionFacts(j, false)
		if err != nil {
			return err
		}
		facts.DotLym = j.Name == lymdirs.DotLymDirName

		step, stop := fabriccore.JudgeJunction(facts)
		if stop != "" {
			return errors.New(stop)
		}
		switch step {
		case fabriccore.JunctionKeep:
			continue
		case fabriccore.JunctionAdopt:
			if err := adoptDotLymContent(rec, link, target); err != nil {
				return err
			}
			continue
		case fabriccore.JunctionRepoint:
			// A drifted or dangling link is corrupted wiring, not user content.
			if err := repointLink(rec, "re-point junction", container, link, ownedDriftedWiredJunction(links)); err != nil {
				return fmt.Errorf("re-point junction %s: %w", link, err)
			}
		}
		if err := fslink.CreateDirLink(link, target); err != nil {
			return err
		}
		rec.Append(fabriclayout.KindLinkCreated, link, "")
	}

	return nil
}

// junctionLinks returns the warp-side link path of each junction, in order.
func junctionLinks(junctions []WarpJunction) []string {
	links := make([]string, len(junctions))
	for i, j := range junctions {
		links[i] = j.Link
	}
	return links
}

// readJunctionFacts reads what stands at junction j's link and weft target, as the junction rules take it.
// A link whose destination cannot be read is an error when strict;
// otherwise it reads as dangling, which the rules re-point like any drifted link.
func readJunctionFacts(j WarpJunction, strict bool) (fabriccore.JunctionFacts, error) {
	link, target := j.Link, j.Target
	facts := fabriccore.JunctionFacts{Name: j.Name, Link: link, Target: target}
	if _, err := os.Lstat(link); err == nil {
		facts.LinkPresent = true
	} else if !os.IsNotExist(err) {
		return fabriccore.JunctionFacts{}, fmt.Errorf("lstat %s: %w", link, err)
	}
	if facts.LinkPresent {
		if resolved, err := filepath.EvalSymlinks(target); err == nil {
			facts.TargetResolves, facts.ResolvedTarget = true, resolved
		}
	}
	if facts.TargetResolves {
		isLink, err := fslink.IsLink(link)
		if err != nil {
			return fabriccore.JunctionFacts{}, fmt.Errorf("islink %s: %w", link, err)
		}
		facts.IsLink = isLink
	}
	if facts.IsLink {
		resolved, err := fslink.PointsTo(link)
		if err != nil && strict {
			return fabriccore.JunctionFacts{}, fmt.Errorf("resolve link target %s: %w", link, err)
		}
		if err == nil {
			facts.ResolvedLink = resolved
		}
	}
	return facts, nil
}

// adoptDotLymContent merges every entry of the warp-side real directory at link into target.
// It then removes the now-empty warp directory and creates the junction in its place.
// Only `.lym` is adopted this way.
// Several of lym's own subsystems write it unconditionally, so a worktree may already hold a real `.lym`;
// without adoption, `reconcile` would hard-error on it.
//
// A directory present on both sides is merged recursively rather than refused.
// Refusing it is not an option: adoption's own steady state produces this collision.
// `lym fabric unwire` removes the `.lym` junction.
// A later `lym` run that logs at Info or above, or exits non-zero, opens `internal/logger`'s durable sink.
// It is ungated outside `go test` and runs `os.MkdirAll(<anchor>/.lym/logs)`.
// That recreates a real warp-side `.lym/logs` on top of the `logs` an earlier adoption moved into weft.
// Refusing that collision would leave `lym fabric reconcile`, the documented remedy, unable to heal the pair:
// it would refuse every time, and `junction_healthy:false` would stay forever.
// The seeding aborts before the exclude step re-runs, so the warp worktree is left untracked-dirty.
// That trips the destruction gate's own dirtiness checks on a pair the operator never dirtied.
//
// A collision that is not a directory on both sides is still refused.
// That asymmetry is the safety argument: merging two directories composes their contents and destroys nothing.
// Resolving a file-vs-file or file-vs-directory collision would require choosing a winner.
// Fabric never chooses a winner on the operator's behalf.
// The refusal check walks the whole tree before anything moves, so a refusal leaves both sides as it found them.
//
// A rename failure is wrapped in an error that names the entry.
// The operator is told to stop reed and re-run `lym fabric reconcile`.
// On Windows, moving a directory with an open handle inside it fails, which is the expected cause.
// The error names whatever was already moved, so a partial move is never reported as success.
//
// Idempotent: a second call finds a link, not a real directory.
// So this helper is never reached again for an already-adopted `.lym`.
// rec is the calling verb's own recorder.
// It records KindFileWritten at target with Detail "adopted" once the merge completes, before the link is created.
// The moved tree is a hub-visible addition.
// One entry at the destination root covers the whole tree under the coverage rule.
// It then records KindLinkCreated for the link created in the now-empty source's place.
func adoptDotLymContent(rec *Mutations, link, target string) error {
	if err := refuseUnmergeableAdoption(link, target, link, target); err != nil {
		return err
	}

	if err := mergeAdoptionTree(link, target, link, target); err != nil {
		return err
	}

	rec.Append(fabriclayout.KindFileWritten, target, "adopted")

	if err := os.Remove(link); err != nil {
		return fmt.Errorf("remove now-empty %s after adoption: %w", link, err)
	}

	if err := fslink.CreateDirLink(link, target); err != nil {
		return err
	}
	rec.Append(fabriclayout.KindLinkCreated, link, "")
	return nil
}

// refuseUnmergeableAdoption walks src against dst and returns an error naming the first entry that
// collides in a way adoption cannot resolve: present on both sides and not a real directory on both.
//
// It runs to completion before any entry is moved, so a refusal is non-destructive.
// A collision three levels down must not surface after two levels were already renamed away.
// rootLink and rootTarget are the top-level adoption pair.
// They are passed down so a nested refusal names the `.lym` directories, not an interior path.
// os.Lstat, not os.Stat, decides "is a directory" on both sides: a symlink pointing at a directory
// is a link, not a directory to merge into, and renaming one is the safe answer.
func refuseUnmergeableAdoption(src, dst, rootLink, rootTarget string) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return fmt.Errorf("read %s for adoption: %w", src, err)
	}

	for _, entry := range entries {
		srcPath := filepath.Join(src, entry.Name())
		dstPath := filepath.Join(dst, entry.Name())

		dstInfo, dstErr := os.Lstat(dstPath)
		if os.IsNotExist(dstErr) {
			continue
		}
		if dstErr != nil {
			return fmt.Errorf("lstat %s: %w", dstPath, dstErr)
		}

		srcInfo, srcErr := os.Lstat(srcPath)
		if srcErr != nil {
			return fmt.Errorf("lstat %s: %w", srcPath, srcErr)
		}

		if srcInfo.IsDir() && dstInfo.IsDir() {
			if err := refuseUnmergeableAdoption(srcPath, dstPath, rootLink, rootTarget); err != nil {
				return err
			}
			continue
		}

		return fmt.Errorf(
			"adopt %s into %s: %s already exists at the weft target and is not a directory on both sides, so adoption cannot merge it — move or delete the warp-side copy at %s and re-run `lym fabric reconcile`",
			rootLink, rootTarget, dstPath, srcPath,
		)
	}

	return nil
}

// mergeAdoptionTree moves every entry of src into dst, recursing into a directory present on both
// sides and removing each source subdirectory once its own contents have moved.
//
// It is only called once the whole tree has been checked for unmergeable collisions.
// A collision reaching this function is therefore a directory on both sides by construction;
// anything else would be a broken invariant, not an input to handle.
// rootLink and rootTarget are the top-level adoption pair, used only in error messages.
func mergeAdoptionTree(src, dst, rootLink, rootTarget string) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return fmt.Errorf("read %s for adoption: %w", src, err)
	}

	for _, entry := range entries {
		srcPath := filepath.Join(src, entry.Name())
		dstPath := filepath.Join(dst, entry.Name())

		if _, dstErr := os.Lstat(dstPath); os.IsNotExist(dstErr) {
			if renameErr := os.Rename(srcPath, dstPath); renameErr != nil {
				return fmt.Errorf(
					"adopt %s into %s: move %s failed: %w — stop reed (an open handle inside %s is the expected cause on Windows) and re-run `lym fabric reconcile`",
					rootLink, rootTarget, srcPath, renameErr, rootLink,
				)
			}
			continue
		}

		if err := mergeAdoptionTree(srcPath, dstPath, rootLink, rootTarget); err != nil {
			return err
		}
		// os.Remove, never RemoveAll: it is refused by the OS the moment the directory still holds
		// anything, so it can only ever delete a directory the recursion above has just emptied.
		if err := os.Remove(srcPath); err != nil {
			return fmt.Errorf("remove now-empty %s after adoption: %w", srcPath, err)
		}
	}

	return nil
}

// UnwireResult reports what an unwire actually changed.
// It tells a real reversal apart from a no-op on an already-clean or never-wired worktree.
// It embeds MutationRecord, which carries the mutations recorded over the call.
type UnwireResult struct {
	fabriclayout.MutationRecord
	// JunctionsRemoved lists the Name of each junction that was actually removed, in visiting order.
	// It is a name list, not a count or a bool: which junctions were removed is CLI-observable.
	// A count such as "1 of 2 removed" does not say which junction is still wired.
	// A name list does.
	JunctionsRemoved []string
	// ExcludeChanged reports whether a junction-name line was removed from
	// .git/info/exclude.
	ExcludeChanged bool
}

// UnwireJunctions reverses the wiring of the current worktree for the given names, keyed by slug.
// It removes every warp junction those names define, and their shared .git/info/exclude entries.
// It undoes only that wiring: the worktree pairing and weft content are untouched.
// The anchor's scratch link and its exclude line stay.
// It loads no config itself.
//
// The junctions are unwired before the exclude entries, in the reverse of their creation order.
// Any junction inconsistency is a hard error: if junction removal reports one, the exclude file is never touched.
// An unexpected junction state (a real directory, or a link to an unexpected target) aborts the whole operation,
// so a corrupted or externally modified junction is never silently worked around.
//
// It returns an empty UnwireResult and a nil error when no junction was wired.
// That is the no-op case, not an error.
// It returns an error if junction removal aborts partway through.
// It also returns an error if the exclude-file update fails after the junctions were removed.
// JunctionsRemoved then holds whatever was removed before the failure.
// A zero UnwireResult on a mid-loop failure would misreport a partial removal as untouched:
// with two or more junctions, the first may already be gone before the second fails.
func UnwireJunctions(l *lymcwd.Location, slug string, names []string) (res UnwireResult, err error) {
	rec := NewMutations(l.HubPath)
	defer func() { res.Mutations = rec.Snapshot() }()

	removed, err := unseedLymJunction(rec, l, slug, names)
	if err != nil {
		return UnwireResult{JunctionsRemoved: removed}, err
	}

	changed, err := unseedGitExclude(rec, newSnapshotReader(l.HubPath, nil), l, slug, names, false)
	if err != nil {
		return UnwireResult{JunctionsRemoved: removed}, err
	}

	return UnwireResult{JunctionsRemoved: removed, ExcludeChanged: changed}, nil
}

// unseedLymJunction removes every warp junction of the worktree for the given names.
// It wraps unseedJunctionRecords, which owns the per-junction loop.
//
// Returns (nil, nil) if no junction exists: none were ever wired, or all were already unwired.
// That no-op is not an error.
// Otherwise it returns the first junction error, with the names removed before it.
// rec is the calling verb's own recorder, passed through to the loop.
func unseedLymJunction(rec *Mutations, l *lymcwd.Location, slug string, names []string) (removed []string, err error) {
	return unseedJunctionRecords(rec, WorktreePath(l, slug), WarpJunctions(l, slug, names))
}

// unseedJunctionRecords removes each junction in junctions, in order.
// It checks each junction in the order seeding does: the target is resolved before the link-type check.
// Seeding and unseeding stay in lockstep as the junction model evolves.
//
// It aborts on the first junction error instead of continuing best-effort.
// A junction inconsistency is a hard error the operator must see.
// The exclude-file update runs only when this function succeeds.
// Continuing past a corrupted junction would silently work around the state this guard exists to surface.
//
// Returns (nil, nil) if junctions is empty or none of its entries exist on disk: the no-op case, not an error.
// Returns (removed, err) when a junction is in an unexpected state:
// its weft-side target is missing or unreachable, its warp path is a real directory rather than a junction,
// or it resolves to an unexpected target.
// removed holds the Name of every junction removed before the failing one.
// Each of these states means corruption or external modification, not a normal unwire.
// container is the boundary every junction must resolve strictly below.
// The removal gate checks containment against it, so the caller must pass it in.
// The caller passes the worktree path.
// rec is the calling verb's own recorder, passed to removeLink for each junction.
func unseedJunctionRecords(rec *Mutations, container string, junctions []WarpJunction) (removed []string, err error) {
	links := junctionLinks(junctions)

	for _, j := range junctions {
		link := j.Link

		facts, err := readJunctionFacts(j, true)
		if err != nil {
			return removed, err
		}

		step, stop := fabriccore.JudgeJunctionRemoval(facts)
		if stop != "" {
			return removed, errors.New(stop)
		}
		if step == fabriccore.JunctionKeep {
			continue
		}

		req := pathRequest{
			what:      "remove warp junction",
			container: container,
			target:    link,
			slug:      nil,
			ownership: ownedWiredJunction(links, facts.ResolvedTarget),
			dirtiness: dirtinessNA("a junction holds no content; the weft target it points at is untouched"),
			force:     false,
		}
		if err := removeLink(rec, req); err != nil {
			return removed, fmt.Errorf("remove warp junction %s: %w", link, err)
		}
		removed = append(removed, j.Name)
	}

	return removed, nil
}

// unseedGitExclude removes the junction-name lines from the warp worktree's .git/info/exclude file.
// For each junction, it removes each line that trims to its anchored exclude pattern.
//
// A line that another warp worktree in the same hub still needs is kept.
// That holds even when this worktree no longer wires the name.
// The repo has one exclude file, so removing such a line would show a sibling's live junctions as untracked dirt.
// That dirt would trip the no-force dirty gate on worktrees the caller never touched.
//
// Returns (false, nil) without touching the file if the exclude file does not exist or no matching line was found;
// both are no-ops, not errors.
// With dryRun set, the exclude file is not written and nothing is appended to rec.
// The stripped content is still computed under the exclude lock.
// The changed result reports whether it differs from the original.
// Taking that lock still creates the info directory and the lock file when they are absent,
// and it waits behind a concurrent exclude writer.
// rec is the calling verb's own recorder.
// It records KindFileWritten at the exclude file's resolved path only when the rewrite changes it.
// The warp worktree is opened through reader.
func unseedGitExclude(rec *Mutations, reader *snapshotReader, l *lymcwd.Location, slug string, names []string, dryRun bool) (changed bool, err error) {
	wouldChange := false
	warpPath := WorktreePath(l, slug)
	excludePath, changed, err := mutateGitExclude(reader.repo(warpPath), warpPath, func(content string) (string, error) {
		// The sibling census runs inside the lock.
		// A concurrent wire in another worktree cannot invalidate its answer before the write it feeds.
		wired := namesWiredInSiblingWorktrees(l, slug, names)
		stripped := fabriccore.WithoutExcludeLines(content, fabriccore.ExcludeLinesToStrip(l.AnchorRel, names, wired))
		if dryRun {
			wouldChange = stripped != content
			return content, nil
		}
		return stripped, nil
	})
	if err != nil {
		return false, err
	}
	if dryRun {
		return wouldChange, nil
	}
	if changed {
		rec.Append(fabriclayout.KindFileWritten, excludePath, "")
	}
	return changed, nil
}

// namesWiredInSiblingWorktrees takes the census of names over the other warp worktrees registered in this repo.
// Each is read at its own anchored directory.
// It returns the names fabriccore says another worktree still links.
// It is what keeps one worktree's unwire from dirtying every sibling: the exclude file it would edit is repo-wide.
func namesWiredInSiblingWorktrees(l *lymcwd.Location, slug string, names []string) map[string]bool {
	siblings, err := siblingWorktreePaths(l, slug)
	census := fabriccore.SiblingCensus{ListFailed: err != nil}
	for _, entryPath := range siblings {
		sibling := fabriccore.SiblingFacts{Linked: map[string]bool{}}
		named, err := lymcwd.NamedWorktree(l.HubPath, filepath.Base(entryPath))
		if err != nil {
			sibling.AnchorError = err.Error()
		} else {
			sibling.AnchorRel = named.AnchorRel
			for _, name := range names {
				isLink, linkErr := fslink.IsLink(filepath.Join(entryPath, named.AnchorRel, name))
				sibling.Linked[name] = linkErr == nil && isLink
			}
		}
		census.Siblings = append(census.Siblings, sibling)
	}
	return fabriccore.NamesWiredInSiblings(census, l.AnchorRel, names)
}

// siblingWorktreePaths returns the cleaned path of every worktree of the repo other than slug's own.
// It lists from slug's worktree and falls back to the current worktree when that listing fails.
func siblingWorktreePaths(l *lymcwd.Location, slug string) ([]string, error) {
	entries, err := List(WorktreePath(l, slug))
	if err != nil {
		entries, err = List(l.WorktreePath())
	}
	if err != nil {
		return nil, err
	}
	ownPath := filepath.Clean(WorktreePath(l, slug))
	var siblings []string
	for _, entry := range entries {
		entryPath := filepath.Clean(filepath.FromSlash(entry.Path))
		if entryPath != ownPath {
			siblings = append(siblings, entryPath)
		}
	}
	return siblings, nil
}

// seedGitExclude adds junction names to the warp worktree's .git/info/exclude file if not already present.
//
// It appends the anchored exclude pattern of each warp junction that the file does not already hold.
// Idempotent: re-running when all junction patterns are already present is a no-op.
// rec is the calling verb's recorder.
// It records KindFileWritten at the resolved exclude path via Append, only when the rewrite reports changed.
// The warp worktree is opened through reader.
func seedGitExclude(rec *Mutations, reader *snapshotReader, l *lymcwd.Location, slug string, names []string) error {
	warpPath := WorktreePath(l, slug)
	excludePath, changed, err := mutateGitExclude(reader.repo(warpPath), warpPath, func(content string) (string, error) {
		junctions := WarpJunctions(l, slug, names)
		lines := make([]string, 0, len(junctions))
		for _, j := range junctions {
			lines = append(lines, fabriccore.ExcludePattern(l.AnchorRel, j.Name))
		}
		return fabriccore.WithExcludeLines(content, lines), nil
	})
	if err != nil {
		return err
	}
	if changed {
		rec.Append(fabriclayout.KindFileWritten, excludePath, "")
	}
	return nil
}
