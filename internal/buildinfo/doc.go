// doc.go carries the package-level doc comment for internal/buildinfo.

// Package buildinfo reports the build channel of a binary, through IsDev() and IsProduction().
// An unstamped binary is neither dev nor production.
// Checkout names the worktree a dev build was made in.
//
// It is an import-free leaf, so that reading the build channel carries no cycle risk.
// Its accessors return plain booleans, and must not return a stencil mode:
// that type lives in a package that imports other internal packages, which would break the import-free property.
// stencilstore.ModeFor is the single place that maps the accessors to a stencil mode.
//
// Told-geometry tier: buildinfo is told nothing and resolves nothing.
// It carries a build-time stamp, so it requires no resolution tier.
// A test enforces that it imports nothing, not even the standard library.
// See PATTERN-cwd-resolution.
package buildinfo
