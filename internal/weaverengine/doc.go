// Package weaverengine is Weaver.
// Weaver builds a plan's batches as cold strands and climbs a model ladder when an attempt fails.
//
// `Run` carries out one run of a plan; a stop caused by a build skew is an error wrapping `ErrBuildSkew`.
// `Reset` starts a run over, and `Run` refuses the batches a reset that did not finish left recorded.
// `RunState` reads the state of the run.
// `ArchiveRunRecord` moves the run record out of the way.
// `Git` answers Weaver's questions about a worktree's git repository.
// `NewGit` returns the `Git` over the repository on disk.
//
// Its settings are the keys of `weaver.yaml`, which `Config` holds.
// The local override layer cannot change `weaver.verify_gate`, since a narrower key would hollow that guard.
// Weaver's durable run directory is `_lym/weaver/`.
// It holds the state file, the per-attempt reports, `journal.md`, `summary.md` and `outcome.yaml`.
// Its prompts and locks sit under `.lym/weaver/`.
package weaverengine
