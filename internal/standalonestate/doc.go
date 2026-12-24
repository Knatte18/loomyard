// doc.go carries the package-level doc comment for internal/standalonestate.

// Package standalonestate derives a per-target-directory hash8 and a per-OS state directory.
// It imports only the standard library.
// Hash8 answers a directory's identity alone, for a per-directory record that needs no state directory.
//
// Derive requires target to be absolute.
// Resolving a relative target against the process working directory belongs at the CLI argument-parsing boundary;
// the Cwd Resolution Invariant forbids doing it inside this package.
//
// UserStateDir returns the per-user `lym` directory that every state directory sits under.
// It reads the same environment as Derive and creates nothing.
// That directory is the place for a record that belongs to the machine and to no target,
// and for state no confined session may reach.
// On every platform but Windows both sit under a state base:
// an absolute LYM_STATE_HOME, else an absolute XDG_STATE_HOME, else `~/.local/state`.
//
// UserConfigDir and AbsoluteUserConfigDir resolve the per-user `lym` config directory.
// UserConfigDir takes a relative XDG_CONFIG_HOME as given.
// AbsoluteUserConfigDir ignores it and answers only an absolute path,
// so its answer never depends on a working directory.
//
// Told-geometry tier: the package is told its geometry.
// See PATTERN-cwd-resolution.
//
// Hash8 normalizes the target before hashing: symlinks resolved, the result cleaned, lower-cased on Windows.
// Two spellings of the same directory therefore hash identically.
// The case fold is Windows-only, to match how lym compares paths.
// Another case-insensitive filesystem, such as the default macOS APFS, behaves differently:
// two differently-cased spellings of one repository hash to two state directories, two sockets and two tmux sessions.
//
// A hash8 collision is accepted rather than handled:
// at 32 bits, two distinct targets can in principle share one state directory, which is wrong but not corrupting.
package standalonestate
