// Package shuttleparity compares what each engine hands a session of the same seat at launch.
// It prepares one launch per engine and reads back each launch manifest.
// It reports the items of the reference engine's manifest that the compared engine's lacks.
// Report does this for one seat of the catalog and returns both manifests with that verdict.
//
// # Shared probe and runner
//
// A comparison starts no session.
// ConfiguredSandbox reports a sandbox that starts, so a manifest lists the configured sandbox mode.
// UnrunHooks lists each plugin session-start hook without running it.
//
// # Prompt items
//
// An engine is told no stencils directory, so it cannot tell its copy of the edit directive in a prompt.
// PromptItems reads that item off the prompt rendered for the engine.
//
// # Comparison
//
// Compare checks the compared engine's manifest against the reference engine's by channel and key alone,
// so each engine words its copy its own way, and a plugin context left out or unrun counts as present.
// The webster fork deny belongs to fork support, so it is asked only of an engine that meets the fork requirement.
// An item keyed to one engine and a settings item are not compared, and no other item is exempt.
// A seat an engine cannot start is compared like any other.
//
// # Seat catalog
//
// The catalog holds one entry per production seat-table builder.
// An entry runs its builder on the worktree's configuration, with stand-ins for a run's own inputs,
// and each seat of the built tables yields the launch spec a fresh start gives that seat on a named engine.
// A failing builder costs only its own seats.
//
// Bound: the seats of a MultiLLM recipe row come from an operator-written row config, so the catalog does not list them.
package shuttleparity
