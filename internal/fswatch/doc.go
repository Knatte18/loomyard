// doc.go carries the package godoc for fswatch: the surface, the no-coalescing rule and the fallback contract.

// Package fswatch is the one file-change event source for every lym process.
//
// Watch opens one fsnotify watcher on a directory.
// It returns a Watcher whose Events channel delivers one Event per create, write, rename or remove of an entry.
// Names filter the entries; with none, every entry of the directory is delivered.
//
// The package coalesces and debounces nothing: one filesystem change is one Event, and the caller owns timing.
//
// Watch returns an fsnotify failure at open or add, such as the inotify watch limit or an unsupported filesystem.
// The caller then falls back to its poll cadence.
//
// An fsnotify error after the watch opens, such as an overflow of the kernel's event queue, is dropped unlogged.
// The package imports only the standard library and fsnotify,
// so every test binary's entry point can watch a directory without lym's logger.
package fswatch
