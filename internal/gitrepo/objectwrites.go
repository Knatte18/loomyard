// objectwrites.go writes loose objects straight into the object store: blobs, a one-level tree and a root commit.
// None of them moves a ref or touches the index or a work tree, so they build history in a bare repository too.

package gitrepo

import (
	"fmt"
	"strings"
)

// WriteBlob writes content as a blob object and returns the blob's SHA.
// No filter or line-ending conversion applies, so the blob holds content exactly.
func (r *Repo) WriteBlob(content []byte) (string, error) {
	stdout, err := r.runCheckedStdin(string(content), "hash-object", "-w", "--stdin")
	if err != nil {
		return "", fmt.Errorf("gitrepo: write a blob in %s: %w", r.path, err)
	}
	return strings.TrimSpace(stdout), nil
}

// WriteFileBlob writes the bytes of the file at filePath as a blob object and returns the blob's SHA.
// No filter or line-ending conversion applies, so the blob holds the file's bytes exactly.
func (r *Repo) WriteFileBlob(filePath string) (string, error) {
	stdout, err := r.runChecked("hash-object", "-w", "--no-filters", "--", filePath)
	if err != nil {
		return "", fmt.Errorf("gitrepo: write %s as a blob in %s: %w", filePath, r.path, err)
	}
	return strings.TrimSpace(stdout), nil
}

// TreeObjectEntry is one entry of a single tree object, named without its directory.
type TreeObjectEntry struct {
	// Mode is the entry's octal mode: 040000 for a subtree, 160000 for a submodule, otherwise a file mode such as 100644.
	Mode string

	// Object is the full hex name of the entry's tree, commit or blob.
	Object string

	// Name is the entry's name inside the tree, holding no slash.
	Name string
}

// WriteTree writes one tree object holding entries, in any order, and returns the tree's SHA.
// Every object an entry names must already exist in the repository.
func (r *Repo) WriteTree(entries []TreeObjectEntry) (string, error) {
	lines := make([]string, 0, len(entries))
	for _, entry := range entries {
		kind := "blob"
		switch entry.Mode {
		case "040000":
			kind = "tree"
		case "160000":
			kind = "commit"
		}
		lines = append(lines, entry.Mode+" "+kind+" "+entry.Object+"\t"+entry.Name)
	}
	stdout, err := r.runCheckedStdin(strings.Join(lines, "\x00")+"\x00", "mktree", "-z")
	if err != nil {
		return "", fmt.Errorf("gitrepo: write a tree in %s: %w", r.path, err)
	}
	return strings.TrimSpace(stdout), nil
}

// WriteRootCommitAs writes a parentless commit holding tree with message, and returns the commit's SHA.
// name and email are its author and its committer, so it needs no configured identity.
// An invalid tree returns ErrInvalidSHA before git runs.
func (r *Repo) WriteRootCommitAs(tree, message, name, email string) (string, error) {
	if !validSHA(tree) {
		return "", ErrInvalidSHA
	}
	identity := []string{
		"GIT_AUTHOR_NAME=" + name, "GIT_AUTHOR_EMAIL=" + email,
		"GIT_COMMITTER_NAME=" + name, "GIT_COMMITTER_EMAIL=" + email,
	}
	stdout, err := r.runCheckedEnv(identity, "commit-tree", tree, "-m", message)
	if err != nil {
		return "", fmt.Errorf("gitrepo: commit-tree %s in %s: %w", tree, r.path, err)
	}
	return strings.TrimSpace(stdout), nil
}
