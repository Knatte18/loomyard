// leftoverremove.go holds the seam and helpers of removing a worktree directory git deregistered but left on disk.
// The removal itself stays in destroy.go; this file makes a read-only tree owner-writable for it.

package fabricengine

import (
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// leftoverRemoveAttempts bounds the removal of a leftover worktree directory: the first try and two retries.
const leftoverRemoveAttempts = 3

// ownerFullPermission is the owner's read, write and search bits.
// Listing a directory and unlinking its entries need all three.
const ownerFullPermission fs.FileMode = 0o700

// leftoverSeam holds the injectable steps of a leftover worktree removal; a nil step means production.
type leftoverSeam struct {
	remove func(container, target string) (removed, wasDir bool, err error)
	sleep  func(delay time.Duration)
	// refill runs on target after a clean `git worktree remove`.
	refill func(target string)
}

// makeTreeOwnerWritable gives target and every directory below it the owner's read, write and search permission.
// It works through an os.Root at container, so a symlink cannot carry a change outside container.
// It sets a directory's bits before it lists the directory, so an unreadable directory is opened too.
// Files and links keep their bits, since removing one needs only its parent's write permission;
// a link is never followed.
// The pass is best-effort: a directory it cannot change or list is skipped, and the removal's own result decides.
func makeTreeOwnerWritable(container, target string) {
	rel, err := filepath.Rel(filepath.Clean(container), filepath.Clean(target))
	if err != nil {
		return
	}
	root, err := os.OpenRoot(container)
	if err != nil {
		return
	}
	defer root.Close()
	makeDirectoryTreeOwnerWritable(root, rel)
}

// makeDirectoryTreeOwnerWritable gives the owner's full permission to the directory at rel under root.
// Every directory below it gets the same.
func makeDirectoryTreeOwnerWritable(root *os.Root, rel string) {
	info, err := root.Lstat(rel)
	if err != nil || !info.IsDir() {
		return
	}
	if perm := info.Mode().Perm(); perm&ownerFullPermission != ownerFullPermission {
		_ = root.Chmod(rel, perm|ownerFullPermission)
	}
	dir, err := root.Open(rel)
	if err != nil {
		return
	}
	// ReadDir returns the entries it read before a failure, so they are walked either way.
	entries, _ := dir.ReadDir(-1)
	_ = dir.Close()
	for _, entry := range entries {
		if entry.IsDir() {
			makeDirectoryTreeOwnerWritable(root, filepath.Join(rel, entry.Name()))
		}
	}
}
