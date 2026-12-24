// doc.go carries the package-level doc comment for internal/lymdirs.

// Package lymdirs is a leaf that names lym's directories and files, so that no engine owns those names.
// It offers the names in a worktree, a hub and the per-user lym state directory, and those of the gate farm.
// Each constant's doc comment says where its directory sits and what it holds.
package lymdirs
