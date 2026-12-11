// Package frictionengine builds the launch spec and prompt of the Tier 2 friction reflection agent.
// The agent reflects on a set of friction notes, file names in a friction directory the caller tells.
// The package spawns nothing itself; it also names the statuses a reflection reports.
//
// The reflection agent's stencil carries the parent directive.
// internal/parentdirective renders it from the told Deps.ParentName.
package frictionengine
