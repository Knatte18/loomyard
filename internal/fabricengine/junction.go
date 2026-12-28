// junction.go wires the warp-to-weft directory junctions of a fabric worktree pair, atomically and idempotently.
// It refuses a warp that holds a real directory predating its weft.

package fabricengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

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
func WarpLymLinkHere(l *lymcwd.Location) string {
	return filepath.Join(l.WorktreePath(), l.AnchorRel, lymdirs.LymDirName)
}

// LymJunctionWiredHere reports whether the current warp worktree's _lym is a link, as wiring leaves it.
// A pair still being created has no link yet, and a reader must create nothing there.
func LymJunctionWiredHere(l *lymcwd.Location) (bool, error) {
	return fslink.IsLink(WarpLymLinkHere(l))
}

// AllJunctionsWiredHere reports whether every junction the current worktree's configuration names is a link.
func AllJunctionsWiredHere(l *lymcwd.Location) (bool, error) {
	names, err := RepoWiredNames(l)
	if err != nil {
		return false, err
	}
	for _, junction := range WarpJunctionsHere(l, names) {
		linked, err := fslink.IsLink(junction.Link)
		if err != nil || !linked {
			return false, err
		}
	}
	return true, nil
}

// WarpJunction represents a directory junction in the warp worktree that links to a weft directory.
type WarpJunction struct {
	Name string
	// Link is the warp-side path of the junction.
	Link string
	// Target is the weft-side path the junction points to.
	Target string
}

// WarpJunctions returns one record per name in names, in the order given, linked under the worktree of slug.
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

// WarpJunctionsHere returns one record per name in names, in the order given, linked under the current worktree.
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
// It is idempotent and returns an error if the warp holds a real directory that predates weft.
func WireJunctionsWith(rec *Mutations, l *lymcwd.Location, slug string, names []string) error {
	return wireJunctionsWith(rec, newSnapshotReader(), l, slug, names)
}

// wireJunctionsWith wires through reader.
// A scratch link left unwired or failing is only logged as a warning, and never fails wiring.
func wireJunctionsWith(rec *Mutations, reader *snapshotReader, l *lymcwd.Location, slug string, names []string) error {
	if err := wireJunctionSet(rec, reader, l, slug, names); err != nil {
		return err
	}

	if outcome := wireScratchLink(rec, reader, l, slug); outcome.left != "" {
		logger.Warn("fabric: scratch link not wired", "slug", slug, "left", outcome.left)
	}
	return nil
}

// wireJunctionSet creates the warp junctions for names and seeds the weft-side and warp-side excludes.
func wireJunctionSet(rec *Mutations, reader *snapshotReader, l *lymcwd.Location, slug string, names []string) error {
	cfg, err := LoadConfig(ConfigDirs(l))
	if err != nil {
		return fmt.Errorf("load fabric config for wiring %s: %w", slug, err)
	}

	if err := seedLymJunction(rec, l, slug, names); err != nil {
		return err
	}

	// The exclude entry must exist before anything writes into .lym.
	// Otherwise scratch shows as untracked dirt and trips Remove's no-force dirty gate.
	// A junction's Target parent is the worktree root only when AnchorRel is ".", so the path is resolved directly.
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
// It also creates each junction's weft-side target directory when absent.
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

// junctionLinks returns the Link of each junction, in the order given.
func junctionLinks(junctions []WarpJunction) []string {
	links := make([]string, len(junctions))
	for i, j := range junctions {
		links[i] = j.Link
	}
	return links
}

// readJunctionFacts reads what stands at junction j's link and weft target.
// Without strict, a link whose destination cannot be read reads as dangling.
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
// Only `.lym` is adopted: a worktree may already hold a real one.
// A directory present on both sides is merged recursively, since both sides can hold the same one, such as `logs`.
//
// It records KindFileWritten at target with Detail "adopted" once the merge completes, before the link is created.
// One entry at the destination root covers the moved tree under the coverage rule.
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

// refuseUnmergeableAdoption returns an error naming the first entry under src that collides with one under dst
// in a way adoption cannot resolve: present on both sides and not a real directory on both.
// It moves nothing.
// rootLink and rootTarget are the top-level adoption pair, so a nested refusal names the `.lym` directories.
// os.Lstat, not os.Stat, decides "is a directory": a symlink to a directory is not one to merge into.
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

// mergeAdoptionTree moves every entry of src into dst, merging a directory present on both sides
// and removing that source subdirectory once its own contents have moved.
// Every entry present on both sides must be a directory on both.
// rootLink and rootTarget are used only in error messages.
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

// UnwireResult reports what an unwire actually changed, telling a real reversal from a no-op.
type UnwireResult struct {
	fabriclayout.MutationRecord
	// JunctionsRemoved lists the Name of each junction actually removed, in visiting order.
	JunctionsRemoved []string
	// ExcludeChanged reports whether a junction-name line was removed from .git/info/exclude.
	ExcludeChanged bool
}

// UnwireJunctions removes every warp junction the names define for slug, and their shared .git/info/exclude entries.
// The worktree pairing, weft content, the anchor's scratch link and its exclude line stay.
// It loads no config itself.
//
// An unexpected junction state aborts the operation before the exclude file is touched.
// Such a state is a real directory, or a link to an unexpected target.
// A failure partway returns the error with JunctionsRemoved holding what was removed before it,
// so a partial removal is never reported as untouched.
// No wired junction returns an empty UnwireResult and a nil error.
func UnwireJunctions(l *lymcwd.Location, slug string, names []string) (res UnwireResult, err error) {
	rec := NewMutations(l.HubPath)
	defer func() { res.Mutations = rec.Snapshot() }()

	removed, err := unseedLymJunction(rec, l, slug, names)
	if err != nil {
		return UnwireResult{JunctionsRemoved: removed}, err
	}

	changed, err := unseedGitExclude(rec, newSnapshotReader(), l, slug, names, false)
	if err != nil {
		return UnwireResult{JunctionsRemoved: removed}, err
	}

	return UnwireResult{JunctionsRemoved: removed, ExcludeChanged: changed}, nil
}

// unseedLymJunction removes every warp junction of the worktree for the given names.
// It returns (nil, nil) when none exists, else the first junction error with the names removed before it.
func unseedLymJunction(rec *Mutations, l *lymcwd.Location, slug string, names []string) (removed []string, err error) {
	return unseedJunctionRecords(rec, WorktreePath(l, slug), WarpJunctions(l, slug, names))
}

// unseedJunctionRecords removes each junction in junctions, in order.
// removed holds the Name of every junction removed before a failing one.
// container is the boundary every junction must resolve strictly below.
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
//
// A line that another warp worktree in the same hub still needs is kept, even if this worktree no longer wires the name.
// The repo has one exclude file, so removing it would show a sibling's live junctions as untracked dirt.
//
// With dryRun set, the file is not written and nothing is appended to rec, and changed reports whether it would change.
// The lock is still taken, which creates the info directory and lock file when absent and waits behind a writer.
// It records KindFileWritten only when the rewrite changes the file.
func unseedGitExclude(rec *Mutations, reader *snapshotReader, l *lymcwd.Location, slug string, names []string, dryRun bool) (changed bool, err error) {
	wouldChange := false
	warpPath := WorktreePath(l, slug)
	excludePath, changed, err := mutateGitExclude(reader.repo(warpPath), warpPath, func(content string) (string, error) {
		// The census runs inside the lock, so a concurrent wire in another worktree cannot invalidate it.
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

// namesWiredInSiblingWorktrees returns the names whose exclude line another worktree of this repo still needs.
// Each name is read at that worktree's own anchor.
// A junction's line is needed while the worktree links it.
// A never-committed structural name's line is needed while any entry stands there,
// since a real directory is written at that path before it is linked.
// The exclude file is repo-wide, so removing a needed line would leave that sibling dirty.
func namesWiredInSiblingWorktrees(l *lymcwd.Location, slug string, names []string) map[string]bool {
	siblings, err := siblingWorktreePaths(l, slug)
	census := fabriccore.SiblingCensus{ListFailed: err != nil}
	for _, entryPath := range siblings {
		sibling := fabriccore.SiblingFacts{Needed: map[string]bool{}}
		named, err := lymcwd.NamedWorktree(l.HubPath, filepath.Base(entryPath))
		if err != nil {
			sibling.AnchorError = err.Error()
		} else {
			sibling.AnchorRel = named.AnchorRel
			for _, name := range names {
				entry := filepath.Join(entryPath, named.AnchorRel, name)
				if slices.Contains(fabriclayout.StructuralNeverCommittedDirs(), name) {
					_, statErr := os.Lstat(entry)
					sibling.Needed[name] = !errors.Is(statErr, fs.ErrNotExist)
					continue
				}
				isLink, linkErr := fslink.IsLink(entry)
				sibling.Needed[name] = linkErr == nil && isLink
			}
		}
		census.Siblings = append(census.Siblings, sibling)
	}
	return fabriccore.NamesWiredInSiblings(census, l.AnchorRel, names)
}

// siblingWorktreePaths returns the cleaned path of every worktree of the repo other than slug's own.
// The worktree of slug need not be listable when the current worktree is.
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

// seedGitExclude appends to the warp worktree's .git/info/exclude the pattern of each junction it does not hold.
// It records KindFileWritten only when the file changed.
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
