// indexbuild.go holds the writes to an index file the caller names in place of the checkout's own index.
// A caller builds a tree there entry by entry, so the checkout's index, working tree and refs stay untouched.

package gitrepo

import (
	"fmt"
	"strings"
)

// indexFileEnv returns the environment that points git at indexFile and keeps pathspecs literal.
func indexFileEnv(indexFile string) []string {
	return []string{"GIT_INDEX_FILE=" + indexFile, "GIT_LITERAL_PATHSPECS=1"}
}

// ReadTreeIntoIndex fills the index file indexFile with rev's tree, replacing what it held.
// indexFile is one the caller made for its build, never the checkout's own index.
func (r *Repo) ReadTreeIntoIndex(indexFile, rev string) error {
	if !validRev(rev) {
		return ErrInvalidSHA
	}
	if _, err := r.runCheckedEnv(indexFileEnv(indexFile), "read-tree", rev); err != nil {
		return fmt.Errorf("gitrepo: read %s into the index %s: %w", rev, indexFile, err)
	}
	return nil
}

// SetIndexEntry sets the entry of the slash-separated path relPath in the index file indexFile to blob with mode.
// An empty blob leaves relPath out of the index file instead.
// indexFile is one the caller made for its build, never the checkout's own index.
func (r *Repo) SetIndexEntry(indexFile, relPath, mode, blob string) error {
	args := []string{"update-index", "--add", "--cacheinfo", mode + "," + blob + "," + relPath}
	if blob == "" {
		args = []string{"update-index", "--force-remove", "--", relPath}
	}
	if _, err := r.runCheckedEnv(indexFileEnv(indexFile), args...); err != nil {
		return fmt.Errorf("gitrepo: set %s in the index %s: %w", relPath, indexFile, err)
	}
	return nil
}

// WriteIndexTree writes the content of the index file indexFile as a tree object and returns the tree's SHA.
func (r *Repo) WriteIndexTree(indexFile string) (string, error) {
	stdout, err := r.runCheckedEnv(indexFileEnv(indexFile), "write-tree")
	if err != nil {
		return "", fmt.Errorf("gitrepo: write the tree of the index %s: %w", indexFile, err)
	}
	return strings.TrimSpace(stdout), nil
}
