// Package frictionengine builds the prompt and launch spec of the Tier 2 friction reflection agent.
// The agent reflects on the friction notes several runs handed on and files each distinct lym problem once.
// It reads them from a runs directory that holds one subdirectory per run slug.
// The package scans such a directory for its notes, each with the slug it came from;
// the prompt lists them under one heading per slug.
// It spawns nothing itself: a dobby starts and settles the agent.
// It also names the statuses a loom run reports for its reflection.
//
// The reflection agent's stencil carries the parent directive.
// internal/parentdirective renders it from the told parent name.
package frictionengine
