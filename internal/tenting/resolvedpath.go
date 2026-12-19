// resolvedpath.go resolves the symbolic links of a PATH list.
// A tent then finds each program at the directory it is installed in.

package tenting

import (
	"os"
	"path/filepath"
	"strings"
)

// ResolvedPath returns path, a PATH list, with every symbolic link in each entry resolved.
// A tent grants a toolchain at its install directory.
// A PATH entry may reach that directory only through a link outside every grant.
// An entry that is empty or resolves nowhere is dropped, and the others keep their order, duplicates included.
func ResolvedPath(path string) string {
	var resolved []string
	for _, entry := range filepath.SplitList(path) {
		// EvalSymlinks reads an empty entry as the working directory.
		if entry == "" {
			continue
		}
		if target, err := filepath.EvalSymlinks(entry); err == nil {
			resolved = append(resolved, target)
		}
	}
	return strings.Join(resolved, string(os.PathListSeparator))
}
