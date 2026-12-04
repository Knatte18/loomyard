// toldguard.go holds the guard on the directories a standalone run is told.

package cliwire

import "fmt"

// toldDirGuard refuses a told directory before a standalone run reads anything under it; nil refuses none.
var toldDirGuard func(path string) error

// InstallToldDirGuard makes ResolveStandalone call guard on its target, stencils and plan directories.
// Each call comes before anything under the directory is read.
// A guard's error is the resolution's error.
// It is not safe to call while a resolution runs.
func InstallToldDirGuard(guard func(path string) error) {
	toldDirGuard = guard
}

// guardToldDirs refuses the first of dirs the installed guard refuses; an empty entry names no directory.
func (m Module) guardToldDirs(dirs ...string) error {
	if toldDirGuard == nil {
		return nil
	}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		if err := toldDirGuard(dir); err != nil {
			return fmt.Errorf("%s: %w", m.Name, err)
		}
	}
	return nil
}
