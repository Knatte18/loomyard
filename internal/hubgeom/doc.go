// Package hubgeom is the hub-mode adapter that tells engines their geometry:
// it converts a resolved *lymcwd.Location into the geometry struct each engine holds.
// No engine therefore derives its own coordinates from a Location itself.
// The engines it serves never import it, so the told direction stays one-way:
// hubgeom depends on the engines, never the reverse.
// New teller functions belong here, not in per-engine packages or inline at each call site.
//
// Each teller converts a Location, or a hub path or worktree name, into one engine's geometry:
// reed, burler, weaver, hub reconcile, pause, dobby and slack.
// UsageFiles names the hub's session history and engine versions.
// GateSlots is the one constructor of a hub's gate-slot pool.
// ReedGeometry also tells reed the hub's spawn order:
// the prime first, then each pair by its run's start time, then pairs without one by name.
// A run's start time is never read from a file's modification time,
// so a checkout, rebase or re-materialized worktree cannot move it.
// BurlerGeometry tells the same shortname and slug as ReedGeometry,
// so the agent names burler forms match the names reed gives the strands.
// hubgeom is the only reader of the parent: no engine resolves one, per the Told-Geometry Invariant.
// The tellers spawn nothing.
// The package's spawns are the hub reconcile, DobbyStart, SetAutonomy and InheritAutonomy.
// The AccountMoved of a task's EngineWorktree also spawns, when called: a detached render of the board files.
//
// The package also offers what is no teller.
// PrimeOfHub resolves a hub path to its prime's location.
// ReconcileBeforeLoad serves a verb about to load a reconciled config, and its hub reconcile writes, commits and spawns.
// ParentOf is the one parent resolver, and DriverOf, ParentOrchName and ResolveParent answer who parents an entry or pair.
// NearestLiveOrch, OrchChain and OrchChainAbove answer the orchs up the beam chain.
// Autonomy and AutonomyWithRefusal read the autonomy settings, and AutonomyTableKeys names them.
// ReadAutonomyState also tells whether a worktree's level is its own or inherited, and from where.
// SetAutonomy gives a worktree a level of its own, and InheritAutonomy takes a beam's away.
// TaskSettingChain and TaskSettingChainFromBoard build the chain a per-task setting is looked up through.
// BeamModes, BoardSettingKeys and ReadAccountOverview serve the settings and accounts the board shows.
// HubConfigChecks holds the checks of a hub-wide config write.
// OrchAway returns the hub's away record and the name of a beam's orch in it.
// EngineWorktree tells an engine its worktree, with its kind and account.
// TaskSkills narrows the hub's language skills to the languages a worktree's task touches.
// SettleAgentFolders moves the files of a run an earlier build started to their present places, and commits the move.
// ReedEngine builds the reed engine of a worktree's session.
// NewReedAccess adds the shuttle runner and its engine set, and NewPausingReedAccess also has the runner heed pauses.
//
// The package serves hub mode only: a standalone CLI has no Location to convert.
package hubgeom
