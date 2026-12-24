// Package preflightshed owns the general Preflight producer, which any producer list may name.
// The producer is content-free: it gates a run on the preconditions of the worktree at a told cwd.
// NewPreflightWithChecks builds it, with optional checks whose faults stop a run before any agent row.
//
// Told-geometry tier: preflightshed is a tier-2 resolver, not a told package.
// It resolves geometry, so it takes no absolute paths from its caller beyond the cwd it is told to resolve.
// PATTERN-cwd-resolution's membership predicate requires taking absolute paths from the caller,
// so this package has no seam_enforcement_test.go import allowlist.
//
// The producer also reconciles a hub whose build stamp is stale, and a failed reconcile is only logged.
// The reconcile must stay ahead of the precondition check,
// so that the config it commits leaves the tree clean for the worktree-clean check.
//
// The context checks in ctx.go are duplicated by design.
//
// This package describes one repository.
// It is not in the Fabric Vocabulary Invariant's owner set,
// so none of its identifiers, string literals, or comments may name either fabric-internal side,
// and an enforcement test holds that ban.
package preflightshed
