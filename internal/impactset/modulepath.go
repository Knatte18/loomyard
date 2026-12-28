// modulepath.go reads the module path a directory's go.mod declares.

package impactset

import (
	"os"
	"path/filepath"

	"golang.org/x/mod/modfile"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// goModFile is the base name of the file that declares a Go module.
const goModFile = "go.mod"

// ModulePath returns the module path that dir's go.mod declares.
// It returns "" when dir holds no readable go.mod or the file declares no module.
func ModulePath(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, goModFile))
	if err != nil {
		return ""
	}
	return modfile.ModulePath(data)
}

// HubModulePath returns the module path that dir's go.mod declares when row narrows its gate to Go packages.
// It returns "" for a row of any other scope kind,
// so a hub of another language never takes a stray go.mod for its own.
func HubModulePath(row langtable.Row, dir string) string {
	if row.Gate.Scope != langtable.ScopeGoPackages {
		return ""
	}
	return ModulePath(dir)
}
