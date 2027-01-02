// Package shuttleengines is the registry of named shuttle engines: claude, for Claude Code, and codex, for the Codex CLI.
// It is the only production package that imports a concrete engine package,
// so the rest of the code stays blind to which providers exist.
//
// New builds a shuttleengine.EngineSet from a shuttle config and the configengine.Dirs of the location it serves.
// It builds one engine per registered name, with the config's engine: key as the default.
// Every engine is handed those Dirs.
// Names lists the registered names, which equal the closed set of engine names a model spec takes.
// This package is the one route from the user's Claude setup, its plugin hooks included, to a Codex launch.
//
// NewForWorktree builds the set New builds and tells the claude engine the worktree its launches run in.
// New tells no engine a worktree.
// The codex engine ignores the told worktree.
// AccountKeeper returns the account-keeping capability of the first registered engine that keeps accounts,
// built over given Dirs and a told worktree.
// HubMovers returns the engines that take their provider's sessions along when a hub is moved.
//
// NewWithSeams builds the same set with a caller's plugin hook runner and sandbox probe, held in LaunchSeams.
// It is the one entry point that does;
// New and every other builder pass the zero seams, so a real launch is unchanged.
//
// ConfigModules lists each engine's config module as plain data, sorted by name,
// so a module can be listed without importing its engine.
// The claude module's load check also validates the keep-warm caps and the batching nudge,
// so a config write and a run start hold a value to the same rules.
//
// EnvScrub returns the union of the environment keys the engines' processes inject,
// which a spawned process must not inherit.
// WithoutSessionPath takes the PATH entries an engine adds for its own session out of an environment.
//
// SessionNamers returns each registered engine's session namer keyed by the provider tag shuttle sets on its strands.
// It also maps the empty tag to the claude engine's namer.
// The provider that reads and repairs a session's own name is chosen here, per strand tag.
// RecordReaders returns each registered engine's offline read capabilities keyed by engine name.
// Neither it nor SessionNamers needs a shuttle config.
// Given a hub's Dirs, both read the sessions of every Claude account the hub lists, not only the default directory.
// A record-reading capability is set only when the engine implements it, and each one gives reading alone:
// no type assertion on a value in the set recovers an engine that can start, open, send to or stop a run.
//
// Some functions return one hook capability of a registered engine by name, and need no shuttle config.
// They are ToolBoundaryRenderer, BatchingNudger, AskEndRecorder, WebLookupParser, ForkSpawnReader, EditedFilesReader:
// creel mail delivery, the batching nudge, the end of asks, web lookups, fork targets and edits of rendered files.
//
// KeepWarm resolves a strand's keep-warm caps on the default engine, and KeepWarmOn on a named one.
// A numbered role such as implementer-2 resolves as its base role, implementer.
// ReadDialogWaits returns the sessions of a worktree that wait on a dialog.
// CurrentSessionRevival rewrites a strand's stored resume line to name the session a resume of its run continues.
// The package is told its Config and never imports internal/lymcwd.
package shuttleengines
