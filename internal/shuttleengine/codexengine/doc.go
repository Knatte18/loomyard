// Package codexengine implements shuttleengine.Engine for the Codex CLI, driving its interactive TUI in a reed pane.
// Its engine name is codex, and its config module is codex.yaml.
//
// Every launch runs under one shared lym Codex home, codex.home, set as CODEX_HOME on the launch line;
// the operator's own Codex home is never written.
// The lym home links auth.json and sessions to the operator home's,
// so one login and its token refresh serve both and rollouts land where the operator's tools read them.
// Codex keys folder trust on a git root and a `-c` flag cannot set it;
// so every launch renders the lym home's config.toml from lym's own record of trusted roots.
//
// The launch line runs `-a never`, so no approval prompt shows, and `-s` with the mode settled from codex.sandbox_mode.
// danger-full-access runs the session with no sandbox, as a Claude seat runs.
// Under auto, the template's value, and under workspace-write,
// each launch depends on whether Codex's sandbox starts on the machine.
// A machine's bubblewrap may not be able to create a user namespace.
// Then every shell command of a sandboxed session fails and the session writes no output.
// A sandbox that starts runs workspace-write.
// One that cannot start runs danger-full-access with a warning under auto.
// The key is a machine key: the hub's machine override sets it for one machine, and a local override may not.
//
// The workspace-write line adds writable roots: the records checkout and the checkout's git dirs.
// It adds codex.writable_roots that exist, which a local override may not set.
// It also sets `sandbox_workspace_write.network_access`.
// Codex's Linux sandbox refuses every socket connect without it, a Unix socket's included.
// Codex has no setting that opens Unix sockets alone.
// A session could not otherwise reach the creel daemon.
// Writes stay bound to the workspace, the writable roots and the temporary folders.
//
// An allow rule in a worktree's `.codex/rules` folder lifts the sandbox.
// A `.codex/config.toml` in the worktree is named in a Warn, since its hooks run unreviewed.
// Codex has no advisor tool, so the engine offers no advisor.
// The resume line starts no Codex, since Codex mints its session id at the first turn.
//
// Hooks given by `-c` write the run's events file, which feeds the session signals.
// Codex fires no hook on its own exit, so an exit record appended by the launch line stands in for it,
// and a run whose Codex exited reads dead as a Claude run does.
// A Stop is the turn end and carries the reply; an interrupt fires no Stop, so the rollout marks the turn interrupted.
// The standing items ride the launch line as the `developer_instructions` setting.
// Codex has no session registry, so liveness reads unproven.
// The engine prices no messages, so a run's dollar cost stays unknown.
// A session's usage reading also gives the Codex version that its rollout's session metadata names.
//
// The installed rows of the shell guard table ride the launch line as one PreToolUse hook matching Bash.
// Codex takes all hooks of an event as one argument, whose size Linux bounds.
// The hook thus holds the text the rows' patterns share once.
// A refused call gets the deny of the first row that matches.
// A hook that fails to run fails open in Codex, so a guard is a guardrail and not a barrier.
// A spec that sets `ReadOnly` installs the read-only rows alone.
// The engine installs no deny of a path other than the output files, so it meets no read-only requirement.
// Every launch denies an `apply_patch` call on a file heddle rendered, whose next render would overwrite the edit.
// A shell command that replaces such a file, such as a cp onto it, passes.
// The fork target row is never installed, since no field of Codex's hook payload is known to mark the call of a fork.
// An autonomous launch also denies Codex's question tools.
//
// The batching nudge is a PostToolUse hook.
// It adds one line to the calling thread's context when the thread's recent calls break lym's batching rules.
// It never denies a call, because a block after a tool call would make Codex read the call as failed.
// Its keys and defaults are claude.yaml's.
// Each thread, a child included, has its own count and cap.
//
// A skill `<plugin>:<name>` is a file the model reads: the load line names its SKILL.md under codex.skill_roots.
// A skill named with no plugin is a project skill.
// It is read from the project skills folder of the anchor or of a directory above it, up to the repository root.
//
// An engine told a hub board directory adds creel's hook delivery to its run and marks the run CreelHooks:
// creel hands its mail over at the session's boundaries and wakes it when idle.
// Mail is handed over as a block decision, which Codex shows to the operator as `Blocked by hook`.
// No exit of a Codex hook wakes an idle session, so waking one queues the mail as a turn through `codex queue`.
// An engine told no board directory, a standalone run, adds no creel hook.
//
// NewFromConfig takes Seams: the user-setup source, the plugin hook runner and the sandbox probe.
// A nil source adds no user setup, a nil probe runs Codex's own, and a nil runner lists each plugin hook as not run.
// The source and the hook runner are the one route from the user's Claude setup to this engine.
//
// Codex reads one instruction file in each directory from the checkout root down to the engine's anchor.
// The developer instructions also name the CLAUDE.md files of the worktree that Codex does not read itself.
// The one beside a heddle-rendered AGENTS.override.md in the working directory is left out.
// That render holds the instructions written for Codex, and a CLAUDE.md is written for Claude Code.
//
// Each launch writes into the run directory a launch manifest of what its launch line delivers.
//
// OpenLaunch opens a named interactive session with no prompt.
// Its line runs Codex with no hooks and no first turn, so the session carries no shell guard and no creel hooks.
// It is a pane-mail strand, and its resume line is empty.
//
// The engine has no fork audit and no transcript reading.
package codexengine
