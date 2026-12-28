// driver.go pins the role names of a loom run's own strands: the driver's and the status strand's.

package loomengine

import "github.com/Knatte18/loomyard/internal/agentname"

// LoomDriverStrandName is the role of a strand that holds a run's driver session.
// The driver is a process with no strand,
// so a strand of this role is a leftover of a run an earlier lym started.
const LoomDriverStrandName = agentname.RoleDriver

// LoomStatusStrandName is the role of the strand `lym loom start` adds to draw a run's gate checklist.
// Every add and lookup must use this constant,
// because an add is refused when another strand already holds its explicit role.
const LoomStatusStrandName = "loom-status"

// IsDriverStrand reports whether a strand recorded under name has the driver role.
func IsDriverStrand(name string) bool {
	return agentname.Matches(name, LoomDriverStrandName)
}
