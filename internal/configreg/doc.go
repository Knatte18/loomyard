// doc.go holds the package doc of configreg.

// Package configreg is the registry of lym's config modules and their templates.
// Branch on a module's registry entry rather than on its name.
//
// # Hub-wide modules
//
// A config module that describes a hub-level fact is marked HubWide here.
// Its file is read and written only at `<BoardDir>/_lym/config/`, never in a worktree's `_lym/config/`.
// Its never-tracked machine override is `<BoardDir>/.lym/config/<module>.machine.yaml`.
// The override holds only the module's machine keys and never sits in a worktree.
// `<BoardDir>/_lym/config/` also holds each per-worktree module's repo default, the base layer of that module's stack.
// A per-worktree module with machine keys reads the same machine override, above its worktree file.
// A hub-wide module also reads the reading worktree's local override.
// That override holds only the keys the module's Spec opens to the local layer.
//
// # Run settings
//
// PrepareRunSettings validates a task's run settings against the module's local layer.
// The hub-only keys are set only in the hub's file, such as `drift.diff` and `drift.key_patterns`.
// They load from the hub layers.
// MoveSettings moves the old keys of a run-settings object, and MoveRunSettings those of one decoded from JSON.
// Use a SettingsMover to move many objects of one document.
// The RunSettingsBlocks flag marks the run-profile module, whose file holds one object per profile and recipe.
//
// # Cross-module names
//
// A key can move into one module from another, such as a `tapestry` key into `arras`.
// Such a key is read through its old name and refused on write.
// A profile an older build wrote still loads through the profiles module's CheckLoad, which writes nothing back.
// RetiredModules lists the retired module names.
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
// Each is applied once per hub, tracked by its ID.
// An ID is never used again once its change is removed, since the hubs still hold its marker.
package configreg
