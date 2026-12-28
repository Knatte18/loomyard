// doc.go carries the package godoc for shell.

// Package shell builds the command strings typed into a pane's shell, for a POSIX shell and for PowerShell.
// It offers the Shell interface and one implementation per dialect.
//
// Every string for a pane's shell is built here, so quoting is right in both dialects:
// no other package puts one together by hand.
// Review holds this; no test looks for it.
//
// The package imports only the standard library.
package shell
