// movedhub.go mends the links a hub's folder leaves behind when it moves:
// git's links between each store and its worktrees, and the links from a warp worktree into its weft.

package fabricengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// mendAgain is the way forward of a link whose mending failed for a cause outside the hub's links.
const mendAgain = "fix the cause it names, then run the same `lym hub move` again"

// HubMend is what mending a moved hub's links changed, and what it left.
type HubMend struct {
	// GitWorktrees counts the worktrees whose git links were rewritten.
	GitWorktrees int
	// Links counts the links from warp worktrees into their weft that were made anew.
	Links int
	// Left names every link that could not be mended.
	Left []UnmendedLink
}

// UnmendedLink is one link of a moved hub that still names the folder the hub left.
type UnmendedLink struct {
	// Path is the worktree or repository the link belongs to.
	Path       string
	Cause      string
	WayForward string
}

// movedHub is one call's mending of a hub whose folder moved.
type movedHub struct {
	former []string
	path   string
	reader *snapshotReader
	mend   HubMend
}

// MendMovedHub makes the links in the hub at hub that still name a folder in former name the hub's present folder.
// It leaves the git link of the Bolt checkout as it is.
// former holds each spelling of each folder the hub left.
// Every path is absolute, and hub is spelled with its symlinks resolved.
// A missing junction of a warp worktree is made too.
// Any other link that names no folder in former is left as it is, so a call on a whole hub changes nothing.
// A link it cannot mend is named in the result.
func MendMovedHub(former []string, hub string) (HubMend, error) {
	m, children, err := openMovedHub(former, hub)
	if err != nil {
		return HubMend{}, err
	}
	// Making a warp link anew writes git's exclude file, which needs the worktree's git link whole.
	pending, unlisted := m.mendGitLinks(children)
	// An unlisted worktree gets its way forward before a warp mend of it fails.
	m.leaveUnlisted(children, unlisted, pending)
	for _, name := range children {
		if err := m.mendWarpLinks(name); err != nil {
			m.leave(filepath.Join(hub, name), err, mendAgain)
		}
	}
	return m.mend, nil
}

// MendMovedBolt makes the git link of the Bolt checkout name the hub's present folder, and reports whether it changed.
// While that link names a folder in former, the hub at hub counts as not mended,
// so the caller must first have mended everything else that names such a folder.
// former holds each spelling of each folder the hub left.
// Every path is absolute, and hub is spelled with its symlinks resolved.
// A Bolt checkout that no repository of the hub lists is left as it is.
func MendMovedBolt(former []string, hub string) (bool, error) {
	m, children, err := openMovedHub(former, hub)
	if err != nil {
		return false, err
	}
	bolt := fabriclayout.BoltDir(hub)
	var unlisted []error
	for _, store := range m.stores(children) {
		stale, err := m.staleWorktrees(store)
		if err != nil {
			unlisted = append(unlisted, fmt.Errorf("list the worktrees of %s: %w", store, err))
			continue
		}
		if slices.Contains(stale, bolt) {
			err := m.reader.repo(store).RepairWorktree(bolt)
			return err == nil, err
		}
	}
	if _, stale := m.formerGitDir(bolt); stale {
		return false, errors.Join(unlisted...)
	}
	return false, nil
}

// openMovedHub returns the mending of the hub at hub, which left the folders in former, and the names of its folders.
func openMovedHub(former []string, hub string) (*movedHub, []string, error) {
	entries, err := os.ReadDir(hub)
	if err != nil {
		return nil, nil, fmt.Errorf("read the moved hub: %w", err)
	}
	var children []string
	for _, entry := range entries {
		if entry.IsDir() {
			children = append(children, entry.Name())
		}
	}
	return &movedHub{former: former, path: hub, reader: newSnapshotReader()}, children, nil
}

// stores returns the path of each of children that holds a repository of its own.
func (m *movedHub) stores(children []string) []string {
	var stores []string
	for _, name := range children {
		store := filepath.Join(m.path, name)
		if info, err := os.Stat(filepath.Join(store, ".git")); err == nil && info.IsDir() {
			stores = append(stores, store)
		}
	}
	return stores
}

// leave records that the link of path could not be mended.
func (m *movedHub) leave(path string, cause error, wayForward string) {
	m.mend.Left = append(m.mend.Left, UnmendedLink{Path: path, Cause: cause.Error(), WayForward: wayForward})
}

// present returns the path in the hub's present folder that stands for path, which lay in the folder the hub left.
// It reports false for a path that lay elsewhere.
func (m *movedHub) present(path string) (string, bool) {
	for _, former := range m.former {
		if rel, err := filepath.Rel(former, path); err == nil && filepath.IsLocal(rel) {
			return filepath.Join(m.path, rel), true
		}
	}
	return "", false
}

// mendGitLinks repairs each linked worktree but the Bolt checkout of the repositories among children.
// It returns the Bolt checkout when that is still to be repaired, "" when not,
// and the repositories whose worktrees could not be listed.
func (m *movedHub) mendGitLinks(children []string) (pending string, unlisted []string) {
	bolt := fabriclayout.BoltDir(m.path)
	for _, store := range m.stores(children) {
		stale, err := m.staleWorktrees(store)
		if err != nil {
			m.leave(store, err, mendAgain)
			unlisted = append(unlisted, store)
			continue
		}
		for _, worktree := range stale {
			if worktree == bolt {
				pending = bolt
				continue
			}
			m.repairWorktree(store, worktree)
		}
	}
	return pending, unlisted
}

// leaveUnlisted records each child that no repository lists although its git link names the folder the hub left.
// The child at pending, listed and still to be repaired, is passed over, "" for none.
// So is a child that is already recorded, or whose repository is one of unlisted.
func (m *movedHub) leaveUnlisted(children, unlisted []string, pending string) {
	for _, name := range children {
		worktree := filepath.Join(m.path, name)
		gitDir, stale := m.formerGitDir(worktree)
		if !stale || worktree == pending || slices.ContainsFunc(m.mend.Left, func(left UnmendedLink) bool { return left.Path == worktree }) {
			continue
		}
		// The git dir is `<store>/.git/worktrees/<id>`.
		store := filepath.Dir(filepath.Dir(filepath.Dir(gitDir)))
		if slices.Contains(unlisted, store) {
			continue
		}
		m.leave(worktree, fmt.Errorf("the repository at %s no longer lists this worktree", store),
			fmt.Sprintf("move the folder %s out of the hub, run `git -C %s worktree add %s <its branch>`, "+
				"and copy back the files that git does not hold",
				worktree, fabriclayout.CommandPath(store), fabriclayout.CommandPath(worktree)))
	}
}

// staleWorktrees returns each linked worktree of the repository at store whose links name the folder the hub left.
// Such a worktree may lie outside the hub.
func (m *movedHub) staleWorktrees(store string) ([]string, error) {
	entries, err := List(store)
	if err != nil {
		return nil, err
	}
	var stale []string
	for _, entry := range entries {
		if entry.Main {
			continue
		}
		worktree := filepath.Clean(filepath.FromSlash(entry.Path))
		moved, registrationStale := m.present(worktree)
		if registrationStale {
			worktree = moved
		}
		if _, err := os.Stat(filepath.Join(worktree, ".git")); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if _, linkStale := m.formerGitDir(worktree); !registrationStale && !linkStale {
			continue
		}
		stale = append(stale, worktree)
	}
	return stale, nil
}

// repairWorktree repairs the git links between the repository at store and its worktree.
// It counts the worktree, or records it as one that could not be mended.
func (m *movedHub) repairWorktree(store, worktree string) {
	if err := m.reader.repo(store).RepairWorktree(worktree); err != nil {
		m.leave(worktree, err, mendAgain)
		return
	}
	m.mend.GitWorktrees++
}

// formerGitDir returns the present path of the git dir that the `.git` file of worktree names in the folder the hub left.
// It reports false when worktree has no such file or the file names a git dir elsewhere.
func (m *movedHub) formerGitDir(worktree string) (string, bool) {
	entry := filepath.Join(worktree, ".git")
	if info, err := os.Stat(entry); err != nil || info.IsDir() {
		return "", false
	}
	named, err := dotgit.ReadGitFile(entry)
	if err != nil {
		return "", false
	}
	return m.present(filepath.Clean(filepath.FromSlash(named)))
}

// mendWarpLinks makes the links of the warp worktree called name anew where they name the folder the hub left.
// A junction that is missing is made too.
// A child of the hub with no weft beside it has no such links.
func (m *movedHub) mendWarpLinks(name string) error {
	l, err := lymcwd.NamedWorktree(m.path, name)
	if err != nil {
		return err
	}
	if info, err := os.Stat(RecordsWorktreePath(l, name)); err != nil || !info.IsDir() {
		return nil
	}
	rec := NewMutations(m.path)
	defer func() {
		for _, entry := range rec.entries {
			if entry.Kind == fabriclayout.KindLinkCreated {
				m.mend.Links++
			}
		}
	}()

	// The wiring below leaves a scratch link with another target as found, so this one goes first.
	scratch := scratchLinkPath(l, name)
	if m.namesFormer(scratch) {
		if err := repointLink(rec, "re-point scratch link", WorktreePath(l, name), scratch, ownedDriftedWiredJunction([]string{scratch})); err != nil {
			return fmt.Errorf("re-point scratch link %s: %w", scratch, err)
		}
		if err := fslink.CreateDirLink(scratch, scratchLinkTarget(l, name)); err != nil {
			return err
		}
		rec.Append(fabriclayout.KindLinkCreated, scratch, "")
	}

	names, err := RepoWiredNames(l)
	if err != nil {
		return err
	}
	needsWiring := func(link string) bool {
		_, err := os.Lstat(link)
		return errors.Is(err, fs.ErrNotExist) || m.namesFormer(link)
	}
	if !slices.ContainsFunc(junctionLinks(WarpJunctions(l, name, names)), needsWiring) {
		return nil
	}
	return WireJunctionsWith(rec, l, name, names)
}

// namesFormer reports whether link is a link whose own target lies in the folder the hub left.
func (m *movedHub) namesFormer(link string) bool {
	target, err := fslink.RawTarget(link)
	if err != nil {
		return false
	}
	_, former := m.present(filepath.Clean(target))
	return former
}
