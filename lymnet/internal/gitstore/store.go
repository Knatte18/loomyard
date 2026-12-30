// store.go holds the farm's git acts: making an empty store, taking a pack into it and checking a tree out of it.

package gitstore

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/lymnet/internal/records"
)

// asStoredAttributes is an attributes file under which git writes every blob as it is stored.
// A repository's own attributes file outranks the `.gitattributes` files of a tree.
const asStoredAttributes = "* -text -ident -filter -working-tree-encoding\n"

// InitEmpty makes a repository with no commit in dir whose exclude file holds excludes, one pattern per line.
func InitEmpty(ctx context.Context, dir string, excludes []string) error {
	if _, err := Run(ctx, dir, nil, "init", "-q"); err != nil {
		return err
	}
	// A git with no templates makes no info directory.
	info := filepath.Join(dir, ".git", "info")
	if err := os.MkdirAll(info, 0o777); err != nil {
		return fmt.Errorf("gitstore: make the info directory: %w", err)
	}
	var lines strings.Builder
	for _, pattern := range excludes {
		lines.WriteString(pattern + "\n")
	}
	if err := os.WriteFile(filepath.Join(info, "exclude"), []byte(lines.String()), 0o666); err != nil {
		return fmt.Errorf("gitstore: write the exclude file: %w", err)
	}
	return nil
}

// TakePack adds the objects of pack to the store at dir.
func TakePack(ctx context.Context, dir string, pack []byte) error {
	_, err := Run(ctx, dir, bytes.NewReader(pack), "index-pack", "--stdin")
	return err
}

// CheckOutTree writes the files of tree, an object of the store, into dir, overwriting what stands there.
// Each file holds the bytes of its blob, whatever line endings or other conversion the tree's `.gitattributes` ask for.
// The store's own attributes file is replaced to that end.
// It works through an index of its own at indexFile, which it removes before it returns.
// dir and indexFile are absolute paths.
func CheckOutTree(ctx context.Context, store, tree, dir, indexFile string) error {
	// A run that failed before it wrote the index leaves nothing to remove.
	defer func() { _ = os.Remove(indexFile) }()
	attributes := filepath.Join(store, ".git", "info", "attributes")
	if err := records.WriteFile(attributes, []byte(asStoredAttributes), 0o600); err != nil {
		return fmt.Errorf("gitstore: write the attributes file: %w", err)
	}
	env := []string{"GIT_WORK_TREE=" + dir, "GIT_INDEX_FILE=" + indexFile}
	if _, err := run(ctx, store, nil, env, "read-tree", tree); err != nil {
		return err
	}
	_, err := run(ctx, store, nil, env, "checkout-index", "--all", "--force")
	return err
}

// VersionLine returns the line `git --version` prints, trimmed.
func VersionLine(ctx context.Context) (string, error) {
	out, err := Run(ctx, ".", nil, "--version")
	return strings.TrimSpace(out), err
}
