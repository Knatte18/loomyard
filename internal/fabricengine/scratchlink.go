// scratchlink.go implements the scratch step of fabric wiring.
// The `.scratch` at the warp worktree's anchor becomes a directory link into the pair's weft-side `.lym`.
// Files an agent writes under `.scratch/` never change the link's own modification time.
// Source-scan tests hash that modification time into their `go test` cache key.
// The step runs under every wiring verb and adopts an existing real `.scratch` by moving it into the link target.
// Nothing of lym's lands at the repository root at a subpath anchor.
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

// scratchTargetName is the directory under the weft-side `.lym` the anchor's `.scratch` link points at.
const scratchTargetName = "scratch"

// scratchBeforeLinkHook, when non-nil, runs between the classification of the anchor's `.scratch` and the creation of its link.
// Production never sets it.
var scratchBeforeLinkHook func()

// scratchPathTracked answers whether the warp index tracks a path.
// Production uses the real check.
var scratchPathTracked = PathTracked

// scratchOutcome is what the scratch step reports.
type scratchOutcome struct {
	// changed names what the step changed; empty when nothing changed.
	changed string
	// left names what the step left as found or could not do, with its way forward; empty when nothing was left.
	left string
}

func (o scratchOutcome) detail() string {
	return joinNonEmpty(o.changed, o.left)
}

func joinNonEmpty(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, "; ")
}

// scratchLinkPath returns the `.scratch` link at the anchor of slug's warp worktree, the worktree root at anchor ".".
func scratchLinkPath(l *lymcwd.Location, slug string) string {
	return filepath.Join(WorktreePath(l, slug), l.AnchorRel, scratchDirName)
}

// ScratchLinkPath returns the `.scratch` link at the anchor of the worktree at l, under which agents keep scratch files.
func ScratchLinkPath(l *lymcwd.Location) string {
	return filepath.Join(l.AnchorPath(), scratchDirName)
}

// scratchLinkTarget returns the weft-side directory the `.scratch` link of slug's warp worktree points at.
// It is built like every weft-side junction target and never by resolving the warp `.lym` link.
func scratchLinkTarget(l *lymcwd.Location, slug string) string {
	return filepath.Join(RecordsWorktreePath(l, slug), l.AnchorRel, lymdirs.DotLymDirName, scratchTargetName)
}

// withoutScratchLink returns names without the scratch link's name.
// The link sits in the anchored directory beside the junctions, so an on-disk junction scan finds it, yet it is never a junction.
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
// It writes a `/<anchorRel>/.scratch` line, or `/.scratch` at anchor ".".
// The pattern carries no trailing slash, because git matches a link as a file.
// A directory-only pattern would not exclude it.
// It records KindFileWritten at the exclude file only when the content changed.
// It returns the exclude path as far as it is known.
// repo is the handle on worktreeDir.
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
// It keeps the line while another worktree has an entry at that anchored `.scratch` path, link or not.
// The exclude file is shared by every worktree of the repository.
// It records KindFileWritten at the exclude file only when the content changed.
// The warp worktree is opened through reader.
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

// scratchLinkedInSibling inspects `<anchorRel>/.scratch` in every warp worktree other than slug's.
// It reports whether fabriccore says a sibling holds that path's exclude line.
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
// The link points at the `scratch` directory under the weft-side `.lym`.
// In order it seeds the exclude, refuses to link over tracked paths, then classifies the entry.
// An absent entry is linked.
// A correct link has its target restored.
// A real directory with an absent target is moved into the target and linked.
// Every other shape is left as found.
// It never returns an error; anything it leaves as found or cannot do comes back in the outcome with its way forward.
// It removes nothing, and creates nothing when the pair's weft worktree is absent.
// The warp worktree is opened through reader.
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
		// Resolving the exclude path can fail and leave it empty; the warp worktree then stands in as the location named.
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

// unlinkScratchLink removes slug's scratch link through the destructive gate and leaves its target untouched.
// It skips an entry that is absent, is not a link, or is a link that does not resolve into the pair's weft worktree;
// git's own worktree removal unlinks such a link without following it.
// A gate refusal comes back naming the link and the manual removal that lets a rerun proceed.
func unlinkScratchLink(rec *Mutations, l *lymcwd.Location, slug string) error {
	link := scratchLinkPath(l, slug)
	if _, err := removeOwnedScratchLink(rec, l, slug, link); err != nil {
		return fmt.Errorf("remove scratch link %s: %w; remove the %s link by hand and rerun `lym fabric remove`", link, err, link)
	}
	return nil
}

// removeOwnedScratchLink removes link through the destructive gate when it is a link into slug's weft worktree.
// It reports whether it removed the link.
// It inspects the path itself, so it finds a link that a scan of the anchor's junctions misses.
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

// linkAbsentScratch creates the target and the link for an anchor `.scratch` that does not exist.
func linkAbsentScratch(rec *Mutations, link, target string) scratchOutcome {
	if failedPath, err := mkdirScratchTarget(rec, target); err != nil {
		return scratchOutcome{left: fabriccore.ScratchFailureText(link, target, failedPath, err.Error())}
	}
	return createScratchLink(rec, link, target, scratchOutcome{changed: fmt.Sprintf("scratch linked: %s → %s", link, target)})
}

// restoreScratchTarget recreates the missing target of an anchor `.scratch` that already links to it.
func restoreScratchTarget(rec *Mutations, link, target string) scratchOutcome {
	if failedPath, err := mkdirScratchTarget(rec, target); err != nil {
		return scratchOutcome{left: fabriccore.ScratchFailureText(link, target, failedPath, err.Error())}
	}
	return scratchOutcome{changed: fmt.Sprintf("scratch target restored at %s", target)}
}

// adoptScratchDirectory moves a real anchor `.scratch` into the absent target and links it.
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

// createScratchLink runs the before-link hook and links link to target, returning success when the link was made.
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

// mkdirScratchTarget creates the target directory and records KindDirCreated when it was absent.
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

// scratchTargetExists reports whether anything stands at target.
// A missing path and a parent that is not a directory both report false.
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
// The scratch steps create nothing without it.
// A weft torn down mid-repair would otherwise get a plain directory recreated at its `.lym/scratch` path.
func weftWorktreePresent(l *lymcwd.Location, slug string) bool {
	_, err := os.Stat(RecordsWorktreePath(l, slug))
	return !errors.Is(err, fs.ErrNotExist)
}
