// Package shuttleengines is the registry of named shuttle engines: claude, for Claude Code, and codex, for the Codex CLI.
// It is the only production package that imports a concrete engine package.
// shuttleengine and its callers therefore stay blind to which providers exist.
//
// New builds a shuttleengine.EngineSet from a shuttle config and the configengine.Dirs of the location it serves.
// It builds one engine per registered name, with the config's engine: key as the default.
// New hands every engine those Dirs, so an engine loads its own config module lazily where it reads it.
// It refuses a config whose engine: key names no registered engine, whichever config layer set it.
// Names lists the registered names, which equal modelspec's closed set of engine names.
// The codex entry builds its engine with the claude engine's user-setup source and plugin hook runner.
// That is the one route from the user's Claude setup to a Codex launch.
//
// NewForWorktree builds the set New builds and tells the claude engine the worktree its launches run in.
// New and every other builder tell no worktree, so an engine read-only wiring builds serves reading alone.
// The codex entry ignores the told worktree.
// AccountKeeper builds each engine over given directories and a told worktree and returns the first that keeps accounts.
// A CLI verb and a worktree's creation reach the claude engine's account pick only through it.
//
// NewWithSeams builds the same set with a caller's plugin hook runner and sandbox probe, held in LaunchSeams.
// It is the one entry point that does, for `lym shuttle manifest` and the parity test;
// New and every other builder pass the zero seams, so a real launch is unchanged.
//
// Each registry entry carries its engine's config module as plain data.
// ConfigModules lists them sorted by name for the config registry.
// An engine's config module therefore reaches that registry through this package alone.
// The claude module's load check also validates the keep-warm caps and the batching nudge.
// A config write therefore refuses a value a run start would refuse.
//
// Each entry also declares the environment keys its engine's process injects.
// EnvScrub returns their union for reed's server spawn, so an engine's scrub keys reach reed through this package alone.
//
// SessionNamers returns each registered engine's session namer keyed by the provider tag shuttle sets on its strands.
// It also maps the empty tag to the claude engine's namer.
// Reed is provider-blind, so this wiring layer chooses the namer that reads and repairs a session's own name.
// It chooses per strand tag.
// RecordReaders returns each registered engine's offline read capabilities keyed by engine name.
// Both it and SessionNamers build their engines with a zero shuttle config and the hub's Dirs they are given.
// An engine then reads the sessions of every Claude account the hub lists, not only the default directory.
// A capability is set only when the engine implements it.
// Each set one is its own adapter, one per capability rather than one per engine:
// a reader of finished session records gets reading alone.
// No type assertion on a value in the set recovers an engine that can start, open, send to or stop a run.
// ToolBoundaryRenderer returns one registered engine's creel hook-delivery capability by name, built the same way:
// the hook-input parse, the hook output and the wake output the creel hook verbs render.
// BatchingNudger returns one registered engine's batching-nudge capability by name, built the same way.
// EditRecorder returns one registered engine's edit-hook capability by name, built the same way.
// WebLookupParser returns one registered engine's web-hook capability by name, built the same way.
// KeepWarm is the one keep-warm resolver, reading through the default engine's KeepWarmCaps.
// A numbered role such as implementer-2 resolves as its base role, implementer.
// When the strand does not parse, it answers a fallback.
// It answers the same fallback when the shuttle config, the engine set or the engine's caps cannot be resolved.
// The fallback is shuttleengine.DefaultAwaitCap for both caps, no break-even and the cause.
// Access is the one seam through which a verb takes its reed, runner and engine set, chosen once by the tent mark.
// Outside a tent it answers the in-process reed engine and a runner over it.
// Outside a tent it never calls the AccessSpec's Broker dial.
// Inside a tent it dials once and answers a brokered runner and reed over the broker.
// Inside a tent the Engine is nil, so no tmux socket is resolved.
// A tented call with no Broker dial is refused as a wiring defect, and a dial error is returned as is.
// The mark is an environment variable a process can clear;
// such a process takes the in-process path and fails on the socket grant a tent refuses,
// so the mark chooses a path and grants none.
// InProcessReed builds the in-process reed engine alone, for a caller whose reed work no broker request covers.
// Inside a tent it refuses, naming the host shell as the way forward, so such a caller never reaches for the socket.
// The package is told its Config and never imports internal/lymcwd.
package shuttleengines
