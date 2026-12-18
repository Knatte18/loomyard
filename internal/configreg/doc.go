// doc.go holds the package doc of configreg.

// Package configreg is the registry of lym's config modules and their templates.
// Callers branch on a module's registry entry rather than on its name.
//
// # Hub-wide modules
//
// A config module that describes a hub-level fact is marked HubWide here.
// Its file is read and written only at `<BoardDir>/_lym/config/`, never in a worktree's `_lym/config/`.
// Its never-tracked machine override is `<BoardDir>/.lym/config/<module>.machine.yaml`.
// The override holds only the module's machine keys and never sits in a worktree.
// `<BoardDir>/_lym/config/` also holds each per-worktree module's repo default, the base layer of that module's stack.
// A per-worktree module with machine keys reads the same machine override, above its worktree file.
// A hub-wide module also reads the reading worktree's local override, restricted to the module's LocalKeys.
//
// # Run settings
//
// PrepareRunSettings validates a task's run settings against the module's local layer.
// A key the module's Spec lists in `RetiredWayForward` or `HubOnlyWayForward` is refused,
// and the refusal carries that text as its way forward.
// The hub-only keys are set only in the hub's file, such as `drift.diff` and `drift.key_patterns`.
// They still load from the hub layers.
// PrepareRunSettings refuses a moved key by both its old and its new full name.
// MoveSettings moves the old keys of such an object, and MoveRunSettings those of one decoded from JSON.
// A SettingsMover reads the registry's move tables once, for a caller that moves many objects of one document.
// The RunSettingsBlocks flag marks the run-profile module, whose file holds one object per profile and recipe.
//
// # Cross-module names
//
// A key can move into one module from another, such as a `tapestry` key into `arras`.
// Such a key is read through its old name and refused on write.
// The profiles check, the module's CheckLoad, moves each recipe block in memory and writes nothing back,
// so a profile an older build wrote still loads.
// Every write names the new full key as its way forward.
// PrepareRunSettings, CheckSettingKey and the profiles module's CheckWrite refuse an old name.
// CheckModuleName refuses a retired module name, which RetiredModules lists.
//
// # Reinterpretations
//
// A binary that changes what a value in a module's hub base file means declares a Reinterpretation on that module.
// It is an ID and a rewrite that keeps what the hub meant, or flags a value it cannot settle with a way forward.
// A change whose value the board's entries can hold too may also carry FlagEntries, which flags theirs.
// It may carry CarryEntrySettings instead, which rewrites their run_settings once.
// A change whose value the local layers can hold may carry CarryLocal, which each machine runs once over its worktrees.
// A value the hub pinned only by holding a whole per-name entry was never chosen by the hub.
// That happens when the hub tuned another key of that entry.
// Such a value may instead move forward to the template's new default, and the rewrite reports each such move.
// The hub-wide reconcile applies each once per hub behind a board marker carrying its ID.
// It tells the hub's orch what it rewrote or flagged.
// The beam module and the profiles module each declare one for beam.autonomy's unattended to full.
// They each declare another for its false and true, and a third for the retired off, all three now halts.
// It matches a YAML or JSON boolean as it matches text.
package configreg
