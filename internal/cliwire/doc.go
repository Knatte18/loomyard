// doc.go holds the package documentation of internal/cliwire.

// Package cliwire owns standalone/hub CLI wiring resolution for the standalone-capable CLIs.
// It does not select the mode: preflight.ResolveMode tells hub from standalone.
// What happens once that verdict is in hand lives here:
// resolving --target-dir;
// deriving the standalone state directory;
// guarding against nested standalone geometry;
// redirecting the durable trace sink;
// and seeding the standalone stencils directory.
//
// Per-CLI variance is carried as data on a Module descriptor each CLI declares in its own package.
// No production file in this package names a caller.
//
// cliwire's production dependency set is fixed: the standard library plus these packages:
//
//   - internal/standalonestate, internal/standalonegeom, internal/logger, internal/stencilstore
//   - internal/buildinfo, internal/buildvcs
//   - contracts/stencils, contracts/specs
//
// The Told-Geometry Invariant bars internal/lymcwd: the cwd arrives from the caller rather than being resolved.
//
// cliwire constructs no Geometry struct of its own.
// It returns told strings;
// internal/hubgeom and internal/standalonegeom remain the only Geometry-struct constructors.
//
// The directories a standalone run is told pass an installable guard before anything under them is read.
// The guard is installed by the program, since what it refuses is outside this package's imports.
//
// ResolveStandalone is a single entry point so that the standalone prologue's ordering obligation lives once:
// the durable-sink redirect must run before anything earlier in the sequence can log.
package cliwire
