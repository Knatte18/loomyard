// Package autorunfiles names the files an editor or direnv runs on its own when the operator opens or enters a directory.
// Such a file that an agent writes runs outside every confinement the agent ran in, so agents must not place one.
// The list is the one place lym names these files: a newly found trigger file is one more entry.
// It covers files run on open or entry, never code that an editor extension runs by design, such as a linter's config.
// It imports only the standard library.
package autorunfiles
