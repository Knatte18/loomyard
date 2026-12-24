// Package fswatch is the one file-change event source for every lym process.
//
// Watch returns a Watcher on a directory, whose Events channel delivers one Event per create, write, rename or remove
// of an entry.
// Names filter the entries; with none, every entry of the directory is delivered.
//
// The package coalesces and debounces nothing: one filesystem change is one Event, and the caller owns timing.
//
// An error after the watch opens, such as an overflow of the kernel's event queue, is dropped unlogged.
// The package imports only the standard library and fsnotify,
// so every test binary's entry point can watch a directory without lym's logger.
package fswatch
