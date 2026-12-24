// specsdir.go implements SpecsDir, the told-mode helper for the standalone deployed-specs path.

package standalonegeom

import (
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// SpecsDir returns the standalone deployed-specs directory for stateDir: <stateDir>/_lym/specs.
//
// It is the one construction site for that directory in standalone mode.
// No CLI flag overrides this directory, so this result is the only spelling standalone mode uses.
//
// It reads no environment and touches no disk.
func SpecsDir(stateDir string) string {
	return filepath.Join(stateDir, lymdirs.LymDirName, "specs")
}
