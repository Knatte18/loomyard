// Package claudeengine is the Claude adapter behind shuttleengine.Engine.
// All Claude-specific knowledge lives here and nowhere else:
// CLI flags, the settings.json hook schema, TUI startup and trust markers, and pane key choreography.
//
// # Startup screens and keys
//
// Never confirm Claude's trust-this-folder gate as it stands:
// it is a selection list whose caret does not start on the accepting option, and confirming there quits claude.
// Never classify a gate from a phrase alone:
// once a run is under way a capture is the agent's own transcript, and every such phrase is ordinary English.
// Claude Code's first-run screens, the onboarding theme picker and the login method picker, classify as StartupSetup.
// No key a run sends answers such a screen; the way forward is `lym claude login` for the run's account.
// Open no key sequence with an Escape, which could complete a double-Esc or interrupt a turn.
//
// # Configuration
//
// The engine owns a layered config module, `claude.yaml`, declared in config.go.
// A local override may set every key but `claude.binary` and the tool denies.
// The engine is told its directories and derives none.
//
// # Accounts
//
// The Claude accounts are the machine's, registered once for every hub in one machine-wide registry.
// Account `<n>` is the login in `~/.claude-account<n>`, derived from the number and never configured.
// It shares `settings.json`, `plugins` and `CLAUDE.md` with `~/.claude` through links.
// A hub names its accounts by letter, since numbers differ per machine and its board is shared.
// `claude.account_letters`, set in the hub's default layer, lists them.
// `claude.account_numbers`, a machine key, maps a letter to this machine's number;
// a letter it leaves out maps to its position, `A` to 1.
// While the hub sets no list, its letters are every letter whose number the registry holds.
//
// A worktree's setting is `auto`, which lets the engine pick, or a letter.
// SetAccount pins or unpins a task worktree's setting, and a pinned one wins over the worktree's setting up the hub.
// Every launch runs on a registered numbered account that holds a login, exported as `CLAUDE_CONFIG_DIR`,
// and none falls back to `~/.claude` or to another number.
// Never set that variable to `~/.claude`, which moves `.claude.json`: such an account unsets it instead.
// An env module's `CLAUDE_CONFIG_DIR` never reaches a Claude launch.
// AccountEnv gives a process that is no session, such as a gate, the account of its worktree's sessions.
// An engine told no worktree launches on `auto` over every registered account.
// Under `auto` each fresh session picks anew, a resume stays on the account its run recorded while that is registered,
// and a usage limit can move a run to another account.
//
// A pick chooses among the logged-in accounts the hub's letters map to, judged against the `claude.pacing` machine keys.
// It weighs the factors `weekly_spend` and `window_room`, and keeps a reserve for the hub's orchs.
// The package also reserves accounts for launches, holds a fresh `auto` launch in a task worktree
// until an account admits it, and reports the accounts, their windows and the recorded picks.
//
// The account file `accounts.json` and the machine-wide usage records `usage/<n>.json` are caches
// that a fresh machine starts without, and a rewrite keeps the keys it does not declare.
// A killed write leaves its temporary file beside a machine-wide record.
// A later status line call removes that file once it is a day old.
// Never take the account file's lock while holding the session ledger's lock:
// writers of the account file read the ledger under the account file's lock, so the two would wait on each other.
// The retired keys `claude.registered_accounts`, `claude.accounts` and `claude.account_pins` read as absent.
//
// Usage readings come from the sessions' status lines and from Claude's account usage endpoint, a Claude Code internal.
// The endpoint's figure is the account's true one:
// at an unchanged reset time it replaces the stored figure, lower or higher, since usage can be reset early.
// A status line repeats the figure of its session's last answer, so it only raises the stored figure.
// It does so only when that session had an answer since the endpoint's last reading.
// A judgment of the accounts asks the endpoint at most once per account in ten minutes, also while sessions run.
// The request takes the token in the credentials file of the account's config directory,
// so a darwin keychain login gives no endpoint reading.
// Never renew a token past its expiry there: that would rotate the login under the sessions that hold it.
//
// # Launch environment
//
// Every Bash command an agent runs gets `/dev/null` as its default stdin through Claude Code's `CLAUDE_ENV_FILE`,
// and the parent directory of `agentname.LymBinEnv` leads its `PATH`.
// This grants or denies nothing, and overrides an operator's own `CLAUDE_ENV_FILE` for lym-spawned sessions only.
//
// The role's prompt-cache TTL, `5m` or `1h`, comes from `claude.prompt_cache_ttl_roles`,
// else `claude.prompt_cache_ttl`, and is fixed for the session's life.
// A user settings file does not override it.
// Subagents and forks get the same TTL: a fork on a longer one would write the parent's whole context again.
// On a TTL under an hour the session is told to keep gate calls out of its subagents and forks,
// since Claude Code moves such a subagent's Bash call to the background after 180 seconds.
// `claude.keep_warm_cap` and `claude.keep_warm_cap_roles` set the longest single wait an agent of a role blocks on,
// at least 60 seconds.
// Only a test build of lym lowers that floor, by stamping KeepWarmFloorStamp through the linker,
// so the floor stays closed to configuration.
// No Bash call stays in the foreground past one hour.
// The scribe plugin's session-start reminder is off.
//
// Every session, the operator's own `lym claude` sessions included, gets the lym status line,
// which replaces the operator's own; an opened session gets it only when the lym binary resolves.
// It shows `<account>: [5h: <n>%] [7d: <n>%]` and records the account's usage and the session's activity.
//
// # Hooks, prompt and denies
//
// The recording hooks write the events file that turn ends and session signals are read from.
// A turn that ended with background work still running reads as EventWaiting, with that work in Event.Outstanding.
// The outstanding-fork reading can turn empty while a session that waits on its forks is still inside the waiting call.
// No recording hook prints to standard output, so the `PermissionRequest` recording answers no request;
// the one exception is the command Spec.ContextAfterCompaction adds after a compaction.
// The ask of a call that ran ends when the call ends, through `PostToolUse` or `PostToolUseFailure`.
// A denied or timed-out call reaches neither.
// Its ask stands until its batch ends, also while another call of the batch still runs.
// `PostToolBatch` then ends every ask of its agent.
// Never end an ask on a `PreToolUse`: a call of the same batch can start while the dialog still stands.
// An elicitation dialog belongs to no call, so it is an ask of its own.
// The `elicitation_response` notification ends it.
// Install no SubagentStart or SubagentStop hook: an unmatched start would read a crashed fork active without bound.
// Leave `autoContinueAtUsageLimit` unset, so a session the usage limit stopped waits for the orch instead of racing it.
// A run's settings hold only what differs per session or role;
// the rest comes from the worktree's `.claude/settings.local.json`.
//
// An engine told a hub board directory also delivers creel's mail to the session and the operator,
// and wakes an idle session for it.
// Mail output carries no `decision` or `reason`:
// a blocking hook would reach the model twice and the operator once.
// Further hooks record web lookups for the hub's web log and fork targets,
// and nudge an agent that breaks lym's batching rules, configured by `claude.batching_nudge`.
// None of the web, fork-target and nudge hooks denies a call.
//
// Every run gets an append-system-prompt.txt with the deny notice, the creel trust sentence, the subagent passage
// and heddle's standing passages.
// The text goes in a file because pwsh's Legacy argument passing would drop its double quote.
//
// The deny hooks and the notice are built from one deny list in settings.go.
// Every row is a guardrail over static text and not a barrier.
// One row covers Agent calls with `isolation: "worktree"`, and one edits whose old or new text ends on a space.
// The others cover shell commands such as python, tmux, script and push,
// and the prefixes the hub lists in `gate.refuse_raw`.
// The spec's `DenyPublish` and `ReadOnly` add rows, and `AllowRawTmux` and `AllowPush` drop theirs.
// The spec's `ForkTargetDir` adds two rows that refuse only a fork's calls:
// every use of an edit tool, and a shell write outside a `.scratch` directory.
// The session itself and its fresh subagents still write.
// One deny covers an edit tool's call on a file heddle rendered, whose next render would overwrite the edit.
// A shell command that replaces such a file, such as a cp onto it, passes.
// A change of `shuttle.deny_python` reaches running sessions, while a change of `gate.refuse_raw` does not.
//
// The session scope (scope.go, `claude.session_scope`) decides what a session loads besides lym's own text:
// plugins, agent types, auto-memory and the git status block.
// The Agent tool stays in every session, so every agent keeps the same tool set.
//
// # Other launches
//
// A spec that names skills loads them in the session's first turn, ahead of the prompt.
// A spec that names a remote-control session turns remote control on under that name.
// OpenLaunch starts a named interactive session with no prompt, in a hub or outside one.
// It carries `--dangerously-skip-permissions` unless the permission mode is `prompt`,
// and its resume starts fresh under the same id when the session never took a turn.
// In a hub it carries the denies of an interactive run that may push by hand, and outside one it carries none.
//
// # Readings
//
// The package reads from transcripts a session's context and token usage, activity, API errors, usage limit,
// turn progress and interrupts, and prices a message from its model.
// A session's usage reading also gives the Claude Code version its transcript last names, and since when it names it.
// The request that writes a compaction's summary is no message of the transcript, used or not.
// Only the session's `cost-state` line counts it, in a total that covers the forks and subagents too.
// Claude Code writes that line as the process exits.
// The transcript of a live session, or of one killed outright, therefore lacks the cost since its last exit.
// A resumed session's next line carries the total on, and a `/clear` starts a new id with a total of its own.
// A session that goes on under a new id gets a new transcript.
// Claude Code copies earlier turns into it with their message and tool call ids, but not those a compaction dropped,
// and it copies the subagents directory in some versions only.
// A copied subagent transcript can grow under the new id, so its newest copy is the whole one.
// Never take the newest transcript for the whole record of a run that had several session ids.
// A usage limit is judged by Claude Code's own classification only, never by an entry's text or the agent's words.
// The package locates finished sessions across every known config directory, carries a transcript to a resume's account,
// and tells which process holds a session and whether it is alive.
// It also takes the session folders of a moved hub along, since Claude Code finds a session by its working directory.
// Claude Code's own settings files are only read there, so it asks for trust in the moved folder again.
// UserSetupSource gives another provider's session what a Claude session loads from the user's Claude setup.
// Each run directory also gets a launch manifest of the texts and hooks its launch delivered.
//
// A replay corpus of real turn ends lives under testdata/corpus, one directory per case:
// transcript.jsonl, events.jsonl and case.yaml, which gives the reading each turn end must get.
// A new case joins without a code change.
package claudeengine
