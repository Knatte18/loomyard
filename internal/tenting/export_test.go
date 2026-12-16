// export_test.go exposes to the external tests the reading of a check start's exit status and output,
// and the resolving of an agent's confinement and of the events path under a temp root and a home of the test's own.
// An agent's confinement creates the Go caches its policy names under that home.
// It also lets a test set the time limit of a confinement's check starts.

package tenting

import "time"

// EventsPathUnder answers EventsPath's file with the user's home directory at home.
func EventsPathUnder(configDir, home string) (string, error) {
	return eventsPath(configDir, func() (string, error) { return home, nil })
}

// GrantsFileName is the file name of tenter's policy in a config directory.
const GrantsFileName = grantsFileName

// WithCheckLimit answers c with limit bounding its check starts.
func WithCheckLimit(c Confinement, limit time.Duration) Confinement {
	c.checkLimit = limit
	return c
}

// CheckOf reads a check start's exit status and standard error.
var CheckOf = checkOf

// ForAgentUnder answers ForAgent's Confinement with lym's per-user temp root at tempRoot and the user's home at home.
func ForAgentUnder(tenterPath, boltDir, worktreeRoot, recordsRoot, sessionOwner string, account func() (Account, error), tempRoot, home string) (Confinement, error) {
	return forAgent(tenterPath, boltDir, worktreeRoot, recordsRoot, sessionOwner, account,
		func() (string, error) { return tempRoot, nil }, func() (string, error) { return home, nil })
}
