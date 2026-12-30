// pathrules.go declares PathRules, which tells a derivation the changed files it passes over.
// It also places a file under the manifest of a module or package.

package impactset

import (
	"os"
	"path"
	"path/filepath"
)

// PathRules tells which changed files count for no test of the language a derivation serves.
// Every path is worktree-relative with forward slashes.
// The zero value passes over no file.
type PathRules struct {
	// Inert reports whether a path counts for no test at all.
	Inert func(rel string) bool
	// ReadByTest reports whether a test may read a path that the inert patterns match.
	ReadByTest func(rel string) bool
	// Foreign reports whether a path is source of another language.
	// Such a file still counts where the derivation can place it, such as one inside a package directory.
	Foreign func(rel string) bool
}

// IsInert reports whether rel counts for no test at all.
func (r PathRules) IsInert(rel string) bool {
	return r.Inert != nil && r.Inert(rel)
}

// IsReadByTest reports whether a test may read rel although the inert patterns match it.
func (r PathRules) IsReadByTest(rel string) bool {
	return r.ReadByTest != nil && r.ReadByTest(rel)
}

// IsForeign reports whether rel is source of another language.
func (r PathRules) IsForeign(rel string) bool {
	return r.Foreign != nil && r.Foreign(rel)
}

// Skips reports whether rel counts for no test of a language that places its own source files alone.
func (r PathRules) Skips(rel string) bool {
	return r.IsInert(rel) || r.IsForeign(rel)
}

// UnderManifest reports whether a file named manifest lies in the directory of rel or in one above it, up to worktree.
// rel is a worktree-relative slash path and need not exist.
func UnderManifest(worktree, rel, manifest string) bool {
	for dir := path.Dir(rel); ; dir = path.Dir(dir) {
		if _, err := os.Stat(filepath.Join(worktree, filepath.FromSlash(dir), manifest)); err == nil {
			return true
		}
		if dir == "." {
			return false
		}
	}
}
