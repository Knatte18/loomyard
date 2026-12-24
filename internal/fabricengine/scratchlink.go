// scratchlink.go implements the scratch step of fabric wiring:
// the `.scratch` at the warp worktree's anchor becomes a directory link into the pair's weft-side `.lym`.
// It never fails wiring: what it cannot settle it leaves as found and reports with a way forward.

package fabricengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

const scratchTargetName = "scratch"

// scratchBeforeLinkHook, when non-nil, runs between classifying the anchor's `.scratch` and creating its link.
// It is a test seam.
var scratchBeforeLinkHook func()

// scratchPathTracked is a test seam over the tracked-path check.
var scratchPathTracked = PathTracked

// scratchOutcome is what wiring the scratch link changed, and what it left as found or could not do.
type scratchOutcome struct {
	// changed names what the step changed; empty when nothing changed.
	changed string
	// left names what the step left as found or could not do, with its way forward; empty when nothing was left.
	left string
}

// detail returns what was changed and what was left as one text, empty when there is neither.
func (o scratchOutcome) detail() string {
	return joinNonEmpty(o.changed, o.left)
}

// joinNonEmpty returns the non-empty parts joined by "; ".
func joinNonEmpty(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, "; ")
}

// scratchLinkPath returns the path of the `.scratch` link at the anchor of slug's warp worktree.
func scratchLinkPath(l *lymcwd.Location, slug string) string {
	return filepath.Join(WorktreePath(l, slug), l.AnchorRel, scratchDirName)
}

// ScratchLinkPath returns the `.scratch` link at the anchor of the worktree at l, under which agents keep scratch files.
func ScratchLinkPath(l *lymcwd.Location) string {
	return filepath.Join(l.AnchorPath(), scratchDirName)
}

// scratchLinkTarget returns the path in slug's weft worktree that the scratch link points at.
// Build it like every weft-side junction target, never by resolving the warp `.lym` link.
func scratchLinkTarget(l *lymcwd.Location, slug string) string {
	return filepath.Join(RecordsWorktreePath(l, slug), l.AnchorRel, lymdirs.DotLymDirName, scratchTargetName)
}

// withoutScratchLink returns names without the scratch link's name.
// An on-disk junction scan finds that link beside the junctions although it is never one.
func withoutScratchLink(names []string) []string {
	kept := make([]string, 0, len(names))
	for _, name := range names {
		if name != scratchDirName {
			kept = append(kept, name)
		}
	}
	return kept
}

// seedScratchLinkExclude makes git ignore the `.scratch` link at anchorRel of the warp worktree at worktreeDir.
// Never give the exclude pattern a trailing slash:
// git matches a link as a file, so a directory-only pattern would not exclude it.
// It records KindFileWritten only when the content changed, and returns the exclude path as far as it is known.
func seedScratchLinkExclude(rec *Mutations, repo *gitrepo.Repo, worktreeDir, anchorRel string) (excludePath string, err error) {
	pattern := fabriccore.ExcludePattern(anchorRel, scratchDirName)

	excludePath, changed, err := mutateGitExclude(repo, worktreeDir, func(content string) (string, error) {
		return fabriccore.WithExcludeLines(content, []string{pattern}), nil
	})
	if err != nil {
		return excludePath, err
	}
	if changed {
		rec.Append(fabriclayout.KindFileWritten, excludePath, "")
	}
	return excludePath, nil
}

// unseedScratchExclude drops the `.scratch` exclude line of anchorRel from the exclude file of slug's repository.
// It keeps the line while another worktree has an entry at that anchored `.scratch` path.
// The exclude file is shared.
// It records KindFileWritten only when the content changed.
func unseedScratchExclude(rec *Mutations, reader *snapshotReader, l *lymcwd.Location, slug, anchorRel string) error {
	pattern := fabriccore.ExcludePattern(anchorRel, scratchDirName)
	warpPath := WorktreePath(l, slug)
	excludePath, changed, err := mutateGitExclude(reader.repo(warpPath), warpPath, func(content string) (string, error) {
		stripped := fabriccore.WithoutExcludeLines(content, map[string]bool{pattern: true})
		if stripped == content {
			return content, nil
		}
		// The census runs inside the exclude lock, so a concurrent wire in a sibling cannot invalidate it before the write.
		if scratchLinkedInSibling(l, slug, anchorRel) {
			return content, nil
		}
		return stripped, nil
	})
	if err != nil {
		return err
	}
	if changed {
		rec.Append(fabriclayout.KindFileWritten, excludePath, "")
	}
	return nil
}

// scratchLinkedInSibling reports whether a worktree other than slug's may have an entry
// at the `.scratch` path anchored at anchorRel.
func scratchLinkedInSibling(l *lymcwd.Location, slug, anchorRel string) bool {
	siblings, err := siblingWorktreePaths(l, slug)
	census := fabriccore.SiblingCensus{ListFailed: err != nil}
	for _, entryPath := range siblings {
		var sibling fabriccore.SiblingFacts
		_, err := os.Lstat(filepath.Join(entryPath, anchorRel, scratchDirName))
		switch {
		case err == nil:
			sibling.ScratchPresent = true
		case !errors.Is(err, fs.ErrNotExist):
			sibling.ScratchError = err.Error()
		}
		census.Siblings = append(census.Siblings, sibling)
	}
	return fabriccore.ScratchHeldBySibling(census)
}

// wireScratchLink makes the `.scratch` at the anchor of slug's warp worktree a directory link.
// It adopts a real `.scratch` directory by moving it into the link target; every other unfit shape is left as found.
// Anything left or undone comes back in the outcome with its way forward.
// It removes nothing, and creates nothing when the pair's weft worktree is absent.
func wireScratchLink(rec *Mutations, reader *snapshotReader, l *lymcwd.Location, slug string) scratchOutcome {
	warp := WorktreePath(l, slug)
	link := scratchLinkPath(l, slug)
	target := scratchLinkTarget(l, slug)
	relLink := filepath.ToSlash(filepath.Join(l.AnchorRel, scratchDirName))

	facts := fabriccore.ScratchFacts{Link: link, Target: target, RelLink: relLink}
	failed := func(path string, err error) scratchOutcome {
		return scratchOutcome{left: fabriccore.ScratchFailureText(link, target, path, err.Error())}
	}

	excludePath, err := seedScratchLinkExclude(rec, reader.repo(warp), warp, l.AnchorRel)
	if err != nil {
		if excludePath == "" {
			excludePath = warp
		}
		facts.ExcludeFailed, facts.ExcludeDetail, facts.ExcludePath = true, err.Error(), excludePath
		_, left := fabriccore.JudgeScratchLink(facts)
		return scratchOutcome{left: left}
	}

	if facts.Tracked, err = scratchPathTracked(warp, relLink); err != nil {
		return failed(link, err)
	}
	if !facts.Tracked {
		info, err := os.Lstat(link)
		switch {
		case err == nil:
			facts.EntryPresent, facts.IsDir = true, info.IsDir()
		case !errors.Is(err, fs.ErrNotExist):
			return failed(link, err)
		}
	}
	if facts.EntryPresent {
		if facts.IsLink, err = fslink.IsLink(link); err != nil {
			return failed(link, err)
		}
	}
	if facts.IsLink {
		if facts.RawTarget, err = fslink.RawTarget(link); err != nil {
			return failed(link, err)
		}
	}
	facts.WeftPresent = weftWorktreePresent(l, slug)

	step, left := fabriccore.JudgeScratchLink(facts)
	// The target is read only for an entry its shape alone does not leave,
	// so a read of it never turns a leave into a failure.
	if facts.EntryPresent && step != fabriccore.ScratchLeave {
		if facts.TargetExists, err = scratchTargetExists(target); err != nil {
			return failed(target, err)
		}
		step, left = fabriccore.JudgeScratchLink(facts)
	}

	switch step {
	case fabriccore.ScratchLink:
		return linkAbsentScratch(rec, link, target)
	case fabriccore.ScratchRestoreTarget:
		return restoreScratchTarget(rec, link, target)
	case fabriccore.ScratchAdoptDirectory:
		return adoptScratchDirectory(rec, l, link, target)
	}
	return scratchOutcome{left: left}
}

// unlinkScratchLink removes slug's scratch link and leaves its target untouched.
// It skips an entry that is absent, not a link, or a link not resolving into the pair's weft worktree.
func unlinkScratchLink(rec *Mutations, l *lymcwd.Location, slug string) error {
	link := scratchLinkPath(l, slug)
	if _, err := removeOwnedScratchLink(rec, l, slug, link); err != nil {
		return fmt.Errorf("remove scratch link %s: %w; remove the %s link by hand and rerun `lym fabric remove`", link, err, link)
	}
	return nil
}

// removeOwnedScratchLink removes link when it is a link into slug's weft worktree.
// It also removes such a link when a junction scan misses it.
func removeOwnedScratchLink(rec *Mutations, l *lymcwd.Location, slug, link string) (removed bool, err error) {
	if _, err := os.Lstat(link); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("inspect scratch link: %w", err)
	}
	isLink, err := fslink.IsLink(link)
	if err != nil || !isLink {
		return false, err
	}
	owned, err := linkIsFabricOwned(l, slug, link)
	if err != nil || !owned {
		return false, err
	}

	req := pathRequest{
		what:      "remove scratch link",
		container: WorktreePath(l, slug),
		target:    link,
		slug:      nil,
		ownership: ownedDriftedWiredJunction([]string{link}),
		dirtiness: dirtinessNA("a link holds no content; the weft target it points at is untouched"),
		force:     false,
	}
	if err := removeLink(rec, req); err != nil {
		return false, err
	}
	return true, nil
}

// linkAbsentScratch creates the target directory and links the absent link to it.
// It records its changes in rec and returns the outcome.
func linkAbsentScratch(rec *Mutations, link, target string) scratchOutcome {
	if failedPath, err := mkdirScratchTarget(rec, target); err != nil {
		return scratchOutcome{left: fabriccore.ScratchFailureText(link, target, failedPath, err.Error())}
	}
	return createScratchLink(rec, link, target, scratchOutcome{changed: fmt.Sprintf("scratch linked: %s → %s", link, target)})
}

// restoreScratchTarget creates the missing target directory of the link at link.
// It records its changes in rec and returns the outcome.
func restoreScratchTarget(rec *Mutations, link, target string) scratchOutcome {
	if failedPath, err := mkdirScratchTarget(rec, target); err != nil {
		return scratchOutcome{left: fabriccore.ScratchFailureText(link, target, failedPath, err.Error())}
	}
	return scratchOutcome{changed: fmt.Sprintf("scratch target restored at %s", target)}
}

// adoptScratchDirectory moves the real directory at link to target and links link to it.
// It records its changes in rec and returns the outcome.
func adoptScratchDirectory(rec *Mutations, l *lymcwd.Location, link, target string) scratchOutcome {
	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return scratchOutcome{left: fabriccore.ScratchFailureText(link, target, parent, err.Error())}
	}
	if err := os.Rename(link, target); err != nil {
		return scratchOutcome{left: fmt.Sprintf(
			"scratch left as found at %s: a real directory whose move to %s failed: %v; stop reed (an open handle inside %s is the expected cause on Windows), move its content into the target %s and remove %s, %s",
			link, target, err, scratchDirName, target, link, fabriccore.ScratchReconcileHint)}
	}
	rec.Append(fabriclayout.KindPathRenamed, target, hubRelativeTarget(l.HubPath, link))

	if scratchBeforeLinkHook != nil {
		scratchBeforeLinkHook()
	}
	if err := fslink.CreateDirLink(link, target); err != nil {
		return scratchOutcome{left: fmt.Sprintf(
			"scratch link not created at %s after its content moved to %s: %v; move the recreated %s's content into %s, remove %s, %s",
			link, target, err, scratchDirName, target, link, fabriccore.ScratchReconcileHint)}
	}
	rec.Append(fabriclayout.KindLinkCreated, link, "")
	return scratchOutcome{changed: fmt.Sprintf("moved %s into %s and linked it", link, target)}
}

// createScratchLink links link to target.
// It records its changes in rec and returns success when the link is created, otherwise an outcome saying what was left.
func createScratchLink(rec *Mutations, link, target string, success scratchOutcome) scratchOutcome {
	if scratchBeforeLinkHook != nil {
		scratchBeforeLinkHook()
	}
	if err := fslink.CreateDirLink(link, target); err != nil {
		return scratchOutcome{left: fabriccore.ScratchFailureText(link, target, link, err.Error())}
	}
	rec.Append(fabriclayout.KindLinkCreated, link, "")
	return success
}

// mkdirScratchTarget creates the target directory, recording KindDirCreated when it was absent.
// On failure it returns the path the error concerns.
func mkdirScratchTarget(rec *Mutations, target string) (failedPath string, err error) {
	exists, err := scratchTargetExists(target)
	if err != nil {
		return target, err
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return target, err
	}
	if !exists {
		rec.Append(fabriclayout.KindDirCreated, target, "")
	}
	return "", nil
}

// scratchTargetExists reports whether anything stands at target; a parent that is not a directory reports false.
func scratchTargetExists(target string) (bool, error) {
	_, err := os.Lstat(target)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return false, nil
	}
	return false, err
}

// weftWorktreePresent reports whether slug's weft worktree directory exists.
// Create nothing for the scratch link without it, or a weft torn down mid-repair would get a plain directory back.
func weftWorktreePresent(l *lymcwd.Location, slug string) bool {
	_, err := os.Stat(RecordsWorktreePath(l, slug))
	return !errors.Is(err, fs.ErrNotExist)
}
