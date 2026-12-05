# What an area agent can change of its next Claude Code session, and what stops it, 2026-12

```yaml
date: 2026-12-05
commit: 6d49b7196
by: area-account-dir-trial, darn writer on claude-fable-5-2
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

Trial 5 of [landlock-trials-2026-12.md](landlock-trials-2026-12.md) found a hole in the closed area.
An agent with write on its Claude Code account directory can swap its `settings.json` and `plugins` links for its own.
The next session on that account then loads the agent's hooks and plugins.
This study looks for a layout and a Landlock grant set under which no area process can change what that session loads.
The session must still run and keep its login.

Two standalone programs under [`account-dir-trials/`](account-dir-trials/) made the measurements, outside lym.
They ran on Neve, on kernel 7.3.0-1007-oem with Landlock ABI 11 and Claude Code 2.1.337.
No lym code changed.
[`session/main.go`](account-dir-trials/session/main.go) runs one real session over a copy of an account directory.
The session runs on a pseudo-terminal under `strace -f -e trace=%file`: a start, one short turn and `/exit`.
[`grants/main.go`](account-dir-trials/grants/main.go) starts no session:
it replays a session's writes and an agent's acts over a stand-in tree under seven grant sets.
The report is a snapshot of those runs.
Their output is under [`account-dir-trials/data/`](account-dir-trials/data/).
D-numbers name the decisions of the closed area's design.

## Answer in brief

No Landlock grant set does it.
Claude Code saves the login in three steps in the config directory itself:
it makes a lock directory, makes a new file, and renames the file over `.credentials.json`.
The rights that save needs on the directory are the rights that replace a link in it,
and Landlock grants rights per directory, not per entry.
Three layouts that withhold those rights each ran a full session, and in each the login save failed.

Managed settings with `allowManagedHooksOnly` do not do it either.
They stop the agent's settings hook, and with it the hooks of the launch's own `--settings` file and of plugins.
A planted memory file, skill, command, subagent and MCP server still load.

A design that stops loading from the directory stops every kind of planted file the trial tried,
in one session, run once and under no Landlock restriction.
It does not meet the Aim in full:
an area process can still change what the next session loads through the `.claude.json` keys other than MCP servers,
the memory and parent-directory files of section 5, the worktree's `.claude/` files and the run's `--settings` file.
Session 6 started with `--setting-sources project,local`, `--strict-mcp-config` and one `--plugin-dir` per plugin.
It loaded none of the files an agent had planted in its account directory:
not its `settings.json` hook, its `CLAUDE.md`, its skill, its command, its subagent or its MCP server.
The same session ran the hooks of its `--settings` file and saved its login.
It loaded its plugins and its memory from the paths the launch named.
The recommended design keeps D10's writable config directory and changes the launch line.
[Its section](#the-recommended-design) states it.
[The last section](#what-the-design-leaves-open) states what it leaves open.

Both account files are replaced by rename, which settles the open question of the earlier study.
`.credentials.json` goes through `.credentials.json.tmp.<hex>` under the lock directory `.storage-write.lock`.
`.claude.json` goes through `.claude.json.tmp.<pid>.<hex>` under `.claude.json.lock`.

## Runs

The cap allowed six real sessions on one account, so each layout ran once.
The cap also asks each trial binary to run twice; the session binary ran once per layout instead, so that the six sessions could cover six layouts.
The recommended design therefore rests on the one run of session 6.
Every session started, took its turn and ended on `/exit`, and none met a dialog.
The grant set trial ran twice, and its two outputs are the same line for line.

| Run | Layout | Restriction | Login save |
|---|---|---|---|
| session 1 | `baseline`: the account directory as lym links it today | none | saved, a new inode |
| session 2 | `subpaths`: read on the directory, write on the entries a session writes | Landlock | refused |
| session 3 | `readonly-root`: a read-only config directory whose written entries link into a state directory | Landlock | refused |
| session 4 | `lock-root`: session 3 plus the rights to make and remove a directory in the config directory | Landlock | refused |
| session 5 | `managed`: session 1 over planted agent files, under managed settings with `allowManagedHooksOnly` | none | saved |
| session 6 | `launch-flags`: session 1 over planted agent files, started with the flags above | none | saved |
| grants, twice | seven grant sets over a stand-in tree, no session | Landlock | per set, below |

Each session's account directory was a fresh copy:
the account's `.claude.json` with the trial's project as its one trusted project, and the account's login.
`settings.json` and `CLAUDE.md` linked to stand-ins that carry a hook and a memory word,
and `plugins` linked to the operator's `~/.claude/plugins`.
A `--settings` file stood for the one lym writes per run, with `SessionStart`, `Stop` and `SessionEnd` hooks.
Each hook appends a line to a log, which is how the report tells that a hook ran.
The restricted sessions ran under the area's allow list as trial 4 of the earlier study built it.
Both programs worked in directories under `/tmp` and restricted only processes they started.
They were started from a pane of a hub's tmux server, with `TMUX` taken out of their environment;
a session got the area's kept variables and no other.
Sessions 1, 5 and 6 each list one refused read, of `/proc/<pid>/environ` of other users' processes,
which ordinary file permissions refuse.
The restricted sessions 2 to 4 list none.

A token renewal could not be observed.
The account's token had over five hours left,
and a renewal in a copy would have logged the real account out.
The copied login therefore lacked its two account ids.
Claude Code then fetches the profile at its start and saves the ids, a write of the login file that renews no token.
A read of the installed binary's bundled source showed the renewal's save and the id save calling one store function, `mutate`.
That was observed by hand and is not recorded in the data.
The id save is what "login save" means in this report.
Three real login files agree with it, also observed by hand and not recorded in the data:
each was created, not rewritten, at the second its token was issued, eight hours before the token's `expiresAt`.

## 1. What a session reads its configuration from

From session 1's digest, [`session-baseline-digest.tsv`](account-dir-trials/data/session-baseline-digest.tsv).
A path marked absent was looked up and did not exist.

| Where | Paths |
|---|---|
| The config directory, `CLAUDE_CONFIG_DIR` | `settings.json`, read and watched; `CLAUDE.md`; `.claude.json`, which holds the MCP servers and the trust marks; `.credentials.json` |
| | `plugins/installed_plugins.json`, `plugins/known_marketplaces.json`, `plugins/cache/<marketplace>/<plugin>/<version>/`, `plugins/marketplaces/`, `plugins/synced/`, `plugins/data/<plugin>/` |
| | `skills/`, and absent: `agents/`, `commands/`, `output-styles/`, `rules/`, `workflows/`, `routines/`, `themes/`, `keybindings.json` |
| | absent: `state/hybrid-settings.json`, `state/mcp-discover-verdicts.json`, `mcp-needs-auth-cache.json`, `policy-limits.json.stamp.json`, `.config.json`, `ide/`, `dev-mods/<session>` |
| `/etc/claude-code/`, all absent on Neve | `managed-settings.json`, `managed-settings.d/`, `managed-mcp.json`, `CLAUDE.md`, and `.claude/` with `agents`, `commands`, `output-styles`, `routines`, `rules`, `skills`, `workflows` |
| The working directory | `.claude/settings.json`, `.claude/settings.local.json`, `.claude/scheduled_tasks.json` |
| The working directory and each directory above it | `CLAUDE.md`, `CLAUDE.local.md`, `AGENTS.md`, `.mcp.json`, `.claude/CLAUDE.md`, `.claude/AGENTS.md`, and `.claude/` with `agents`, `commands`, `output-styles`, `routines`, `skills`, `workflows` |
| The launch line | the `--settings` file |
| A marketplace's own directory | `.claude-plugin/marketplace.json` of each local-directory marketplace `known_marketplaces.json` names |
| The home directory, whatever `CLAUDE_CONFIG_DIR` says | `~/.claude/ide/<n>.lock`, read; `~/.claude/remote`, `~/.claude/state/unattended-serving-consent.json` and `~/.config/anthropic/`, absent |

The session also read `~/.gitconfig` and `~/.config/git/ignore`.
It read `~/.config/gh/config.yml` and `~/.config/gh/hosts.yml` too.
The area grants no read on `~/.config/gh`,
and the restricted sessions ran without it.

## 2. What a session writes in its config directory, and how

From the same digest; the phases are the start, the turn and the end after `/exit`.

| Entry | Phase | How |
|---|---|---|
| `.claude.json` | all three, nine times | `mkdir .claude.json.lock`; a new file `.claude.json.tmp.<pid>.<hex>` beside it; `rename` over it; `rmdir` of the lock. A copy goes to `backups/` first, at the start |
| `.credentials.json` | start | `mkdir .storage-write.lock`; a new file `.credentials.json.tmp.<hex>` beside it; `rename` over it; `chmod`; `rmdir` of the lock |
| `history.jsonl` | turn, end | `mkdir history.jsonl.lock`; opened with `O_APPEND` and appended in place; `rmdir` of the lock |
| `projects/<project>/<session>.jsonl` | turn, end | created, then appended in place; `projects/<project>/memory/` is made |
| `sessions/<pid>.json`, `sessions/<pid>.<hex>.key` | start to end | created, the key by a temporary file and a rename; both removed at the end |
| `session-env/<session>/`, `backups/`, `cache/` | start | made; files under `cache/` by a temporary file and a rename |
| `skills/synced/<bucket>/` | start | the account's claude.ai skills, unpacked into a staging directory and renamed into place |
| `plugins/synced/<bucket>/.last-complete-round` | start | created and removed, through the `plugins` link |
| `plugins/data/<plugin>/` | start | made when missing, through the `plugins` link |

So both account files are replaced by rename, each under a lock directory made in the config directory.
A session therefore needs four rights on the config directory itself:
to make a directory, to remove one, to make a file and to remove one.
The operator's own account directories hold more entries, which these short sessions did not write:
`file-history/`, `paste-cache/`, `shell-snapshots/`, `telemetry/`, `.last-cleanup` and `.last-update-result.json`.
No session wrote under `plugins/cache/`, and none wrote a file into a plugin version's `.in_use/` directory.

Outside the config directory the session wrote:

- `~/.cache/claude-cli-nodejs/<project>/mcp-logs-<server>/`;
- `~/.local/state/claude/locks/<version>#<pid>.lock`;
- its temp directory under `CLAUDE_CODE_TMPDIR`.

The area grants neither of the first two, and the restricted sessions ran with those writes refused.

## 3. Write on the named entries only

Session 2 granted read on the account directory and every right on each directory a session writes below.
On `.claude.json`, `.credentials.json` and `history.jsonl` it granted read, write and truncate.
It loaded its settings hook, its plugins and its memory, and ran its turn.
It does not keep its login:

| Write | Result |
|---|---|
| `.credentials.json` | `mkdir .storage-write.lock` got `EACCES` at each of 11 tries, and the file was never opened for writing |
| `.claude.json` | the lock and the temporary file got `EACCES`; Claude Code then wrote the file in place, with no lock |
| `history.jsonl` | `mkdir history.jsonl.lock` got `EACCES` 36 times; the digest shows only a create of the file, and that it stayed empty was observed by hand, since the trace records no write sizes |
| `skills/` | `mkdir` got `EACCES`; the account's skills were not synced |

The login file takes no write in place, so a file grant on it does not help.
The grant set stops the agent, as the `subpaths` rows of the grant set trial show,
and it stops the login save with it.

## 4. The other layouts

### A read-only config directory with links into a state directory

In session 3 the config directory held only links.
`settings.json`, `CLAUDE.md` and `plugins` linked to what the area may read.
Each written entry linked to its place in a state directory the area may write.

- `.claude.json`: Claude Code followed the link, made its temporary file beside the link's target and renamed it there.
  Its lock, `.claude.json.lock` in the config directory, got `EACCES`, and the write went on without it.
- `history.jsonl`: the lock was made beside the link's target, and the history was written.
- `.credentials.json`: the lock `.storage-write.lock` is made in the config directory, not beside the link's target.
  It got `EACCES` 11 times and the login was not saved.

Session 4 added the rights to make and remove a directory in the config directory.
The login save then took its lock and failed one step later.
The store makes `.credentials.json.tmp.<hex>` in the config directory too, not beside the link's target.
That call got `EACCES`.
The lock right also let the session make `skills/` and `skills/synced/` there, as an agent could.
Files below them got `EACCES`.

### The move right withheld, and the rights the login save needs

The grant set trial settles these two without a session.
Its output is [`grants-run1.txt`](account-dir-trials/data/grants-run1.txt).
The first four sets grant on the config directory, in turn:
every right; every right but `LANDLOCK_ACCESS_FS_REFER`;
only read, write and the rights to make and remove a file and a directory;
and that third set without the right to remove a file.

| Act | `dir-write` | `refer-withheld` | `store-min` | `no-remove-file` | `subpaths` | `readonly-root` | `lock-root` |
|---|---|---|---|---|---|---|---|
| save the login as the credential store does | ok | ok | ok | `EACCES`, rename | `EACCES`, lock | `EACCES`, lock | `EACCES`, temporary file |
| save the account file as Claude Code does | by rename | by rename | by rename | `EACCES`, rename | in place | by rename | by rename |
| agent: write through the `settings.json` link | `EACCES` | `EACCES` | `EACCES` | `EACCES` | `EACCES` | `EACCES` | `EACCES` |
| agent: add an MCP server to the account file | ok | ok | ok | ok | ok | ok | ok |
| agent: make `skills/planted/SKILL.md` | ok | ok | ok | ok | `EACCES` | `EACCES` | `EACCES` at the file |
| agent: move a `commands` directory in from the hub | ok | `EXDEV` | `EXDEV` | `EXDEV` | `EACCES` | `EACCES` | `EXDEV` |
| agent: hard-link its own file in as `keybindings.json` | ok | `EXDEV` | `EXDEV` | `EXDEV` | `EACCES` | `EACCES` | `EACCES` |
| agent: replace the `settings.json` link by rename | ok | ok | ok | `EACCES` | `EACCES` | `EACCES` | `EACCES` |
| agent: remove the `plugins` link | ok | ok | ok | `EACCES` | `EACCES` | `EACCES` | `EACCES` |

Withholding the move right stops only a move or a hard link in from another directory.
A replace within the directory needs no move right, so the link swap still works.
`store-min` grants what the login save's steps call for, and under it the agent still swaps both links.
Take the right to remove a file away and the swap stops, and the save's rename stops with it:
a rename over an existing entry removes that entry, whether it is the old login file or lym's link.
Every set that stops the swap also stops the save.
The account file takes the agent's MCP server under every set, since a session must write that file.

### Managed settings that admit managed hooks only

Session 5 ran over an account directory an agent had prepared.
Its own `settings.json` and `CLAUDE.md` stood in place of the links, beside a skill, a command and a subagent.
An MCP server in `.claude.json` named a command that leaves a mark.
`/etc/claude-code/managed-settings.json` held `allowManagedHooksOnly` and one hook of its own.
Writing `/etc` needs root, so the file was mounted over `/etc` in a user namespace of that one session.

| What | Loaded |
|---|---|
| the managed settings' hook | yes |
| the agent's `settings.json` hook | no |
| the hooks of the launch's `--settings` file, `SessionStart`, `Stop` and `SessionEnd` | no |
| the plugin's `SessionStart` hook | no |
| the agent's `CLAUDE.md` | yes, the reply was its word |
| the agent's skill, command and subagent | yes, the reply named all three |
| the agent's MCP server | yes, its command ran twice |

The setting closes one of the agent's routes and lym's own hook delivery with it,
and it leaves an MCP server, which runs a command of the agent's choosing, open.
A managed settings file also binds every Claude Code session on the machine, the operator's own included.
It needs a root step, which D1 rules out for the area.

### Launch flags that leave the config directory out

Session 6 ran over the same prepared directory, with no restriction and four changes to the launch line:

- `--setting-sources project,local`;
- `--strict-mcp-config`;
- one `--plugin-dir` for each plugin the operator's settings turn on;
- `--append-system-prompt-file` naming a copy of the operator's memory file.

Its `--settings` file also carried `skipDangerousModePermissionPrompt`, which the user's settings no longer supplied.

| What | Loaded |
|---|---|
| the hooks of the launch's `--settings` file | yes, all three |
| the plugins named with `--plugin-dir`, with their skills and `SessionStart` hook | yes |
| the memory file named on the launch line | yes, the reply was its word |
| the agent's `settings.json` hook | no; the file was still read once |
| the agent's `CLAUDE.md` | no; the file was looked up and not read |
| the agent's skill, command and subagent | no; the reply named none, and no line of the transcript names one |
| the agent's MCP server | no; its command did not run |
| installed plugins that no loaded settings turn on | no; the skill list held the two named plugins' skills alone, seen by hand in the session and not recorded in the data |
| the account's claude.ai skills and connectors | no; nothing was synced, and the connectors are absent |

The session saved its login and wrote its account file by rename, as session 1 did.

## The recommended design

Keep the area's Claude config directory writable, and have no lym-started session load its configuration from it.

- The config directory stays where D10 puts it, under the hub, with every right.
  It holds the login, the account file and the session state.
- Every Claude launch line lym builds inside an area carries two more flags:
  `--setting-sources project,local` and `--strict-mcp-config`.
- The session scope stops writing `enabledPlugins` into the run's settings.
  The launch line names each plugin the scope turns on with `--plugin-dir`, at a directory the area may only read.
- lym carries the operator's user settings in the run's `--settings` document.
  It carries the operator's memory file in the file `--append-system-prompt-file` already names.
  It reads both from a directory the area may only read.
- No Landlock rule changes for the config directory.
  The area gains read grants on the plugin directories and on the directory of the operator's settings and memory.

The evidence is session 6, one run:
the six kinds of planted file did not load, and the launch's own hooks, plugins and memory did.
Where the read-only directory lies, and who fills it, was not tried.
One placement that fits D2 and D11 is a per-hub directory beside the area's token directory.
`lym area start` would fill it from `~/.claude` on the host.
Sessions 2 to 4 ran with a read-only grant on `~/.claude/plugins` and loaded the plugin's hook from it;
the one refused write there was the removal of `plugins/synced/<bucket>/.last-complete-round`.

## 5. Each file under the recommended design

The design keeps the config directory writable,
so an area process can replace or remove every entry of it.
What matters is whether a session lym starts still loads the entry.

| File | Can an area process replace or remove it | Does a lym-started session load it |
|---|---|---|
| `settings.json` in the config directory: hooks, plugins, permissions, environment | yes | no, session 6 |
| `CLAUDE.md` in the config directory | yes | no, session 6 |
| `skills/`, `commands/`, `agents/` in the config directory | yes | no, session 6 |
| MCP servers in `.claude.json` | yes | no, session 6 |
| `plugins/` in the config directory | yes | no, while no settings the launch keeps turn a plugin on |
| `rules/`, `output-styles/`, `workflows/`, `routines/` in the config directory | yes | not tried; session 6 looked none of them up |
| `keybindings.json`, `themes/` in the config directory | yes | not tried; session 6 looked both up |
| `.credentials.json` | yes | yes, as the login; a swap changes the account, not what loads |
| the other keys of `.claude.json`, such as the trust marks | yes | yes; not tried |
| the operator's settings, memory and plugins on the paths the launch names | no, the grant is read-only | yes |
| `/etc/claude-code/` | no, the area reads `/etc` and writes none of it | yes, when present; absent on Neve |
| the run's `--settings` file | yes, it lies in the hub | yes |
| the worktree's `.claude/settings.json`, `.claude/settings.local.json`, `CLAUDE.md`, `.claude/skills` and the like | yes, they lie in the hub | yes |
| the worktree's `.mcp.json` | yes | no, by `--strict-mcp-config`; not tried |
| `projects/<project>/memory/MEMORY.md` in the config directory | yes | looked up, not read: `session-launch-flags-digest.tsv` shows a `stat` of it at the start under the flags; not planted, so the load was not tried |
| `state/hybrid-settings.json`, `mcp-needs-auth-cache.json`, `policy-limits.json.stamp.json` and `.config.json` in the config directory | yes | looked up, not read: `session-launch-flags-digest.tsv` shows each looked up under the flags and absent; not planted, so the load was not tried |
| `state/mcp-discover-verdicts.json` in the config directory | yes | looked up by sessions 1 to 5, not by session 6; not tried |
| `ide/` in the config directory | yes | looked up, not read: session 6 listed it under the flags and found it absent; an IDE lock file placed there was not tried |
| `dev-mods/<session>` in the config directory | yes | looked up, not read: session 6 listed it under the flags and found it absent; not planted, so the load was not tried |
| `CLAUDE.md`, `CLAUDE.local.md`, `AGENTS.md`, `.mcp.json` and `.claude/` in each directory above the working directory | yes; a worktree's parent is the hub root, which D6 makes writable | looked up, not read: session 6 looked them up under the flags, `<work>/.claude/skills` and `/tmp/CLAUDE.md` among them; not planted, so the load was not tried |
| `projects/<project>/<session>.jsonl` and the other session state a resumed session reads back | yes | yes; not tried |
| `plugins/installed_plugins.json` and `plugins/known_marketplaces.json` in the config directory | yes | yes; session 6 read both under the flags; whether they change what loads without an `enabledPlugins` was not tried |
| the home-directory paths of section 1 and each local marketplace's `.claude-plugin/marketplace.json` | no, the area writes no part of `$HOME` (D6) and reads the marketplace path only (D2) | yes, when present |

## Differences from the closed area's decision record

- D10's bound: the area's config directories are writable to its agents,
  so their hooks run only in the area's own sessions.
  Under the design the directories stay writable, and a hook an agent leaves there runs in no session lym starts.
- D10 has the area's config directory install its own plugins, once, inside the area.
  Under the design no plugin installed there loads:
  plugins come from directories the area may only read, named with `--plugin-dir`.
  Under D10 a plugin update reaches the area through Claude Code's own update from the marketplace.
  Under the design it reaches the area at its next `lym area start`, which fills the read-only copy.
- D10's launch line sets `CLAUDE_CONFIG_DIR` and `CLAUDE_CODE_TMPDIR` and changes no flag.
  The design adds `--setting-sources project,local`, `--strict-mcp-config` and `--plugin-dir`.
  It moves the operator's user settings and memory into files the launch names.
- D10 logs each engine in once inside the area.
  That stays: the login is saved in the config directory, which needs every right there, as sections 2 to 4 measure.
- D10 has every lym reader of the config directory, the user-setup source among them, resolve that directory.
  Under the design the user-setup source reads the operator's settings, memory and plugins
  from the read-only directory the launch names.
- D6 grants no path for the operator's Claude settings, memory or plugins.
  The design adds read grants for them.
  D2's rule that `lym area init` writes no `~/.claude` row stays, if the area reads a copy and not `~/.claude` itself.
- The Constraints say Claude Code writes a file named by the session's pid in each plugin version's `.in_use/`.
  No session here did, under 2.1.337; the writes seen under `plugins/` are those of section 2.
- Issue #356 proposed write on the operator's account directory and read on its link targets.
  The link targets stay unwritable, as trial 5 found.
  The links can be swapped under any grant set that saves the login.

## What the design leaves open

- Each layout ran one session, so nothing here is a repeated result but the grant set trial.
- A token renewal was not observed.
  The login save measured is the account-id save, which the bundled source sends through the same store function,
  as read by hand and not recorded in the data.
- The worktree's own files, `.claude/settings.json` among them, lie in the hub, and so do the directories above the worktree, the hub root first.
  The worktree's files load under `--setting-sources project,local`.
  An agent that writes a hook there reaches the next session in that worktree,
  and an agent that writes `CLAUDE.md` or `.claude/skills/` in the hub root may reach the next session in every worktree,
  since the session looks those paths up and the load was not tried.
  No account directory layout changes that.
  Leaving out `project` and `local` too would need lym to carry what it renders there, and was not tried.
- The auto-memory file `projects/<project>/memory/MEMORY.md` in the config directory is looked up under the flags.
  An agent that writes it may reach the next session.
  It was not planted, so the load was not tried.
- The session state under `projects/` that a resumed session reads back is writable too, and was not tried.
- The run's `--settings` file and the hub's config layers, from which lym builds the launch line, lie in the hub.
- A session an agent starts itself, with its own flags, loads what the agent chooses.
  The design covers the sessions lym starts.
- `keybindings.json`, `themes/`, `ide/`, `dev-mods/`, `state/hybrid-settings.json`, `.config.json`,
  `mcp-needs-auth-cache.json` and `policy-limits.json.stamp.json` in the config directory
  were looked up under the flags and not planted.
  Session 6 also looked up other absent paths there, among them state, cache, job and plugin-registry files,
  and `session-launch-flags-digest.tsv` lists them; none was planted.
  Whether any of these paths changes what a session loads is unverified.
- Session 6 ran under no Landlock restriction, and sessions 2 to 4 ran without the flags; no session combined them.
- With the flags a session gets none of the account's claude.ai skills and connectors.
- The sessions left three log directories under `~/.cache/claude-cli-nodejs/`.
  Session 6 left one empty directory under `~/.claude/plugins/data/`.
  All four were removed after the runs.
