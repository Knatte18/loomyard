// doc.go carries the package godoc for hibernateconfig.

// Package hibernateconfig owns the hub-wide hibernate.yaml:
// whether the wake from a `lym hibernate request` lifts the hub pause that request added.
//
// The module's key, hibernate.resume_on_wake, is off in the template.
// The operator often works on another machine while this one sleeps, and does not want runs to go on after the wake.
// The key is classified cross-pair: lifting a hub pause lets every pair's run go on.
// A worktree's local override therefore cannot set it.
//
// LoadConfig degrades to the template when the hub holds no hibernate.yaml.
// Keep this module apart from the hibernate engine: the config registry imports its template,
// and the engine already imports that registry, so merging the two would make an import cycle.
// LoadConfig never resolves cwd itself: the caller hands it the directories.
package hibernateconfig
