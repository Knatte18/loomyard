// status.go defines Status, the loom-owned product payload that shedengine.Status carries verbatim.
// It holds the handoff pointers written at spawn time.

// Package loomengine holds loom's own engine pieces.
// They are the status product payload and the guard that refuses a status file inherited from another task.
// It holds the loom, arras and motif config modules.
// It also holds the discussion, raddle, plan and review tables a loom run reads.
package loomengine

// Status is loom's product payload, carried verbatim inside the status file's shell per
// contracts/specs/loom-status-spec.md.
// It is only loom's half of that file.
// StartSha is optional, so it is a pointer that is nil for JSON null or absent; Slug and Parent are required values.
// The zero Status value is invalid.
type Status struct {
	Slug     string  `json:"slug"`
	Parent   string  `json:"parent"`
	StartSha *string `json:"start_sha"`
}
