// spawnwatchdog.go holds the reed CLI's attempt to start the watchdog daemon after an operation.

package reedcli

import "github.com/Knatte18/loomyard/internal/reedengine"

// ensureWatchdogSpawned starts the watchdog daemon for this CLI's hub.
// Under a test binary the spawn is skipped, since os.Executable() there is the test binary itself.
// Re-executing it would run the whole test suite again.
func (c *reedCLI) ensureWatchdogSpawned() {
	reedengine.SpawnWatchdog(c.hubPath, c.eng.TmuxPath(), c.eng.ShellPath(), c.suppressWatchdogSpawn)
}
