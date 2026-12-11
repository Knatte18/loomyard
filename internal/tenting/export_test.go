// export_test.go exposes to the external tests the reading of a check start's exit status and output,
// and the resolving of an agent's confinement and of the events path under a temp root and a home of the test's own.

package tenting

// EventsPathUnder answers EventsPath's file with the user's home directory at home.
func EventsPathUnder(configDir, home string) (string, error) {
	return eventsPath(configDir, func() (string, error) { return home, nil })
}

// GrantsFileName is the file name of tenter's policy in a config directory.
const GrantsFileName = grantsFileName

// CheckOf reads a check start's exit status and standard error.
var CheckOf = checkOf

// ForAgentUnder answers ForAgent's Confinement with lym's per-user temp root at tempRoot.
func ForAgentUnder(tenterPath, boltDir, worktreeRoot, recordsRoot, sessionOwner string, accountDir func() (string, error), tempRoot string) (Confinement, error) {
	return forAgent(tenterPath, boltDir, worktreeRoot, recordsRoot, sessionOwner, accountDir, func() (string, error) { return tempRoot, nil })
}
