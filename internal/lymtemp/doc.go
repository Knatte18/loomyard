// Package lymtemp owns lym's per-user temp root in the system temp directory.
// Inside it, each process owns one locked run directory.
//
// The root is `<system temp>/lym-<uid>` off Windows and `<system temp>\lym` on Windows.
// The root is a real directory, created with mode 0700.
// Off Windows its mode is exactly 0700 and the user owns it.
// Nothing falls back to the bare system temp directory.
//
// A run directory is `r` plus four random lower-case letters or digits, created 0700.
// It holds a lock file `run.lock`, which its process holds until it removes the directory.
// The names stay short so a Unix socket path below a run directory stays under the `sun_path` limit.
// A process whose system temp directory is itself a run directory under a lym root takes that root as its own,
// so a child works beside its parent and never inside it.
//
// A session directory is `s` plus the first four bytes of the SHA-256 of an owner path, hex-encoded.
// SessionDir makes it, for temporary files whose path has to stay the same from one process to the next.
// The file `<directory>.owner` beside it names the owner path, whose life bounds the directory's.
// A process whose system temp directory is a session directory takes the root above it as its own.
//
// Dir, MkdirTemp, CreateTemp and Remove are the process API.
// RemoveTree removes any tree, read-only directories included.
//
// Root.Sweep removes the run directories of dead owners and the session directories whose owner path is gone.
// A child of the root is a candidate only when its name carries the run or session prefix and it is a directory, no link.
// A session directory whose owner file is missing is never a candidate;
// one whose owner is a run directory the same sweep found dead is.
// An owner file, or a temporary one a crash left, whose session directory is gone is a candidate too.
// A run directory within the creation grace of its modification time is skipped.
// A killed process's lock is released, so a later sweep removes its run directory.
// The sweep never reads inside a live run directory.
// It never touches an unprefixed entry or a link, nor any file but a session directory's owner file.
//
// Before removing a dead run directory, the sweep gives every directory in its tree owner read, write
// and search permission, because a killed test binary can leave one read-only.
// Root.SweepRemovingDenied hands a directory whose removal is still denied permission to its caller's remover.
// A tree owned by a subordinate id the user mapped is one the user's own permissions cannot remove.
// The package starts no process, so the caller runs whatever removes such a tree.
//
// While something keeps re-adding entries to a dead directory,
// every sweep may wait for it, up to one budget that all its removals share.
//
// The run directory's lock refuses no tracked tree, since the root lies in the system temp directory.
// The package imports the standard library and `internal/lock/oslock` only,
// so every test binary's entry point can take its run directory without lym's directory names.
package lymtemp
