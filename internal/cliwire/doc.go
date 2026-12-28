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
// The package is the sole owner of this wiring: a CLI declares its Module and calls in.
// It never re-implements --target-dir resolution, the repository-root lift or mode-derived state.
// Nor does it re-implement plan and stencils resolution, the nested-geometry guard or the durable-sink redirect.
// No other production package calls standalonestate.Derive;
// a test may, to build fixtures and to assert the real derivation.
// Tests here enforce both, but the scan for a re-implemented helper knows only the names and packages it lists.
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
// internal/standalonegeom builds the Geometry of a standalone run from them.
//
// The directories a standalone run is told pass an installable guard before anything under them is read.
// The guard is installed by the program, since what it refuses is outside this package's imports.
//
// ResolveStandalone is a single entry point so that the standalone prologue's ordering obligation lives once:
// the durable-sink redirect must run before anything earlier in the sequence can log.
package cliwire
