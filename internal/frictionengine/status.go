// status.go names the statuses of a friction reflection.

package frictionengine

// The three statuses a reflection reports.
// There is no "filed" status: nothing in Go parses the agent's report file,
// so this package cannot tell whether an issue was created.
const (
	// StatusSkipped reports that no reflection agent was spawned.
	StatusSkipped = "skipped"
	// StatusReflected reports that a reflection agent ran to completion.
	StatusReflected = "reflected"
	// StatusFailed reports a reflection that did not complete.
	StatusFailed = "failed"
)
