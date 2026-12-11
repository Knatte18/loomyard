// export_test.go exposes to the external tests the reading of a check start's exit status and output,
// and the resolving of an agent's confinement under a temp root of the test's own.

package tenting

// CheckOf reads a check start's exit status and standard error.
var CheckOf = checkOf

// ForAgentUnder answers ForAgent's Confinement with lym's per-user temp root at tempRoot.
func ForAgentUnder(tenterPath, boltDir, worktreeRoot, recordsRoot string, accountDir func() (string, error), tempRoot string) (Confinement, error) {
	return forAgent(tenterPath, boltDir, worktreeRoot, recordsRoot, accountDir, func() (string, error) { return tempRoot, nil })
}
