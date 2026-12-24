// Package cardverify runs the `**Verify:**` lines of a plan's cards.
//
// It offers Runner, which runs one line in a worktree and returns how it failed,
// and IsGateCall, which reports whether a line is a `lym gate test` call that takes its own slots.
// A Runner with a gate-slot pool runs every other line slot-held, and one without a pool runs every line unslotted.
//
// The package runs only lines a plan card already holds, which are checked before they reach it.
// It adds no slot rule beyond the gate-call form and the slotted form.
package cardverify
