// Package preflight checks the tier-1 and tier-2 preconditions of an orchestrated run:
// worktree geometry, worktree pair cleanliness, and fabric readiness and sync.
// It also offers cheap predicates and a mode resolver for a standalone-capable CLI.
// It is read-only: it acquires no lock, writes nothing, and records no mutation.
//
// # The report-not-error contract
//
// Every check in this package keeps the same split between a determined verdict and an infrastructure failure.
// A clean pass is (Report{OK:true}, nil).
// A determined negative verdict is (Report{OK:false, Failures}, nil), a normal outcome and not an error.
// An error comes with an empty Report and means only "could not determine";
// the caller must escalate it and never treat it as "not ready".
//
// A worktree for which no main worktree resolves is a CheckGeometry failure, not an error:
// there is no coherent worktree to check, and that is a determined verdict.
//
// The worktree-clean check skips lym's own state under `_lym` on the state side:
// the run-records root, the usage directory, the loom friction directory,
// and the friction directory's reflection archives.
// Counting them would make a run refuse its own bookkeeping on every re-step.
// Everything else under `_lym` still counts.
// On the code side it skips the anchor's `.lym`, which git never tracks, even when no exclude line hides it.
// lym's other links that no exclude line hides still fail the check, with a reason naming the lines to add.
//
// Told-geometry tier: preflight is the tier-2 layer, and it resolves geometry rather than being told it.
// See PATTERN-cwd-resolution.
//
// # Why the predicates are separate
//
// HubPresent is the stencil seed gate: it asks whether the hub-level directory a write targets exists,
// and it counts an error as no hub, so it never blocks a command.
// fabricengine.Ready asks the narrower, per-worktree question whether fabric is wired, and it is not the mode trigger.
// ResolveMode is the mode-selection trigger for a standalone-capable CLI:
// it selects hub mode when a hub exists for this location and standalone mode when one does not.
// Its error means refuse, never standalone mode.
//
// HubPresent alone is no mode trigger, because its false return collapses two different negatives:
// "there is no hub here" and "the location could not be resolved".
// An ordinary subdirectory of a healthy wired worktree is the second,
// so a HubPresent-only trigger would start a standalone session there.
// It would also relocate a live hub's state into the per-OS state directory.
//
// Neither mode selection nor the stencil seed gate can key on fabricengine.Ready.
// It answers for the paired sibling of the current worktree rather than the hub,
// so it is false at the Bolt checkout, in an unpaired sibling, and in a worktree whose pair was removed.
// These are healthy hub situations that run producer verbs.
// Keying on the board-level lym directory instead, as HubPresent does, gives a damaged hub hub mode.
// That mode then fails loudly at the point of use.
// A plain downloaded git repository lands in standalone, because it has no board-level lym directory beside it.
package preflight
