// codestore.go tells whether a checkout belongs to the code store of the session this process runs in.

package tenting

import (
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/dotgit"
)

// CodeStoreEnv names the git common dir of the worktree of an agent session started inside tenter.
// A worktree with no git data sets none.
const CodeStoreEnv = "LYM_CODE_STORE"

// InCodeStore reports whether this process runs inside a tent, in a checkout of the store CodeStoreEnv names.
// The checkout is the one at dir, and its store is its git common dir.
// dir must be absolute.
// It answers false for an unset CodeStoreEnv and for a dir whose git data cannot be read.
func InCodeStore(dir string) bool {
	store := os.Getenv(CodeStoreEnv)
	if !Inside() || store == "" {
		return false
	}
	geometry, err := dotgit.Read(dir)
	return err == nil && filepath.Clean(geometry.CommonDir) == filepath.Clean(store)
}
