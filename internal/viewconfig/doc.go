// doc.go carries the package godoc for viewconfig.

// Package viewconfig owns the hub-wide view.yaml: the layouts of the hub view and the panels each one tiles.
//
// The module's one key, view.layouts, is classified cross-pair.
// The layouts belong to the hub's one view, served by a process shared across pairs.
// A worktree's local override therefore cannot set it.
//
// LoadConfig degrades to the template when the hub holds no view.yaml.
// It only parses: whether a layout fits its panels is for the code that knows the panels.
// LoadConfig never resolves cwd itself: the caller hands it the directories.
package viewconfig
