// finalize_handoff.go decides how a landed run hands its landing on:
// through the parent's push ledger, or by committing its records itself.

package landingshed

// landingHandOff is what a landed run writes so its landing reaches origin and its task is marked done.
type landingHandOff struct {
	// ledger records the landing in the parent's push ledger, whose pusher pushes it and writes the board's done.
	// Without it the run commits its records itself.
	ledger bool
	// writesDone has the run write the board's done itself.
	writesDone bool
}

// decideHandOff returns how a landed run hands its landing on.
// A hub with pushes skipped has no origin to push the landing to, so it records none:
// the run commits its records and writes the board's done itself.
// A run whose ledger seam is not wired commits its records and records no landing.
// Any other run records its landing in the ledger.
func decideHandOff(pushSkipped, ledgerWired bool) landingHandOff {
	return landingHandOff{ledger: ledgerWired && !pushSkipped, writesDone: pushSkipped}
}
