# lym inside a tent of tenter v1.1.0

```yaml
date: 2026-12-29
commit: c058bad93
by: lym-in-tent-trial, darn writer on claude-sonnet-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

A plain shell program in a tent sends creel mail with the right sender under a small policy,
and `git add` and `git commit` work there.
Everything that writes to the hub does not: `lym board upsert` and `lym gate test` need the hub's `_bolt` writable,
and even then the board write cannot commit, since tenter's git door refuses the `-c core.hooksPath` that lym passes.
No Claude or Codex ran in a tent, and no tent held a login.

## Setup

tenter v1.1.0 with bubblewrap 0.11.1 on Linux 7.3.0-1007-oem, and the installed lym of the commit above.
The hub was the sandbox hub `sand`, with a trial pair `tent-trial` made for the study.
Each program was a shell script started with `lym reed add` in a pane of `sand`, run as `tenter run bash <script>`.
The same script run in a pane without `tenter run` gave the comparison where a row names one.

The policy that carried the most, in `_tenter` in the hub's folder:

```yaml
path:     ..
write:    [./tent-trial, ./tent-trial-weft]
read:     [.]
exclude:  [.env]
sockets:  [/tmp/lym-1000/creel/sand-df3fddcc]
commands: [lym]
env:      [LYM_STRAND_NAME, LYM_BIN, LYM_PARENT, LYM_TRACE_ID]
packs:    [git, go]
```

Mail needs only `write` on the pair, `read` on the hub, the socket folder and `commands: [lym]`.
The `env` line brings lym's variables in; mail had the right sender without it too.

## Mail and identity

| What | Result |
| --- | --- |
| `lym creel post sand:orch` | Arrived, sender `sand:tent-trial:<role>`, read by `sand:orch` |
| `lym creel post --parent` | Arrived at `sand:RELAY`, the run relay, which forwarded it to `sand:orch`; same sender |
| A false `LYM_STRAND_NAME` in the tent | Refused: the name does not match the caller's pane |
| No `LYM_STRAND_NAME` | Right sender |
| A process whose parent in the tent had ended | Right sender |
| A wrapper script in the pane that runs `tenter run` | Right sender, and the pane counted as live in the first seconds; not checked past the 30 s in which lym counts any new pane as live |
| `sockets: []` | The client started a creel daemon inside the tent, failed after 23 s and left nothing; the hub's daemon went on |

The socket folder is read-only in the tent, and a connect works.

## Commands

| Command in the tent | Result | What it needed outside the worktree |
| --- | --- | --- |
| `lym version` | Works; reports that the machine holds no release | Nothing; lym's state folder is not in the tent |
| `lym creel read`, `inbox` | Works | The socket folder, and the daemon outside |
| `lym board get`, `list` | Works | Read of `_bolt` |
| `lym board upsert`, hub read-only | Refused, nothing left. Without the `git` pack it stops at listing git tags, with it at its temporary file | Write of `_bolt` |
| `lym board upsert`, `_bolt` writable | Fails half way: answers `ok`, saves the board files, commits nothing and leaves them modified in `_bolt`; the next board write outside committed them | A `git commit` in `_bolt` that accepts `-c core.hooksPath` |
| `lym gate test`, hub read-only, no `git` | Refused at the gate slot's holder record | `_bolt/.lym/gate` |
| `lym gate test`, hub read-only | Answered exit 0 from an earlier pass without running a test, and could not write the run record | `_bolt/.lym/gate` |
| `lym gate test --host local --no-carry --wait`, `_bolt` writable | Ran: 170 passed, 5 failed for lack of `dbus-run-session`. The farm listener exited, so no run could go to the farm | `_bolt/.lym/gate`, `_bolt/.lym/farm`, the `go` pack's caches, `dbus-run-session` for these tests |
| `lym loom output-paths` | Refused as outside, since no run was in progress; the success case is untried | Not known |
| `lym quarry toc`, `resolve`, `move` | Works; `resolve` was asked for a symbol that does not exist and answered `not_found` | Nothing |
| `lym quarry reencode` of a file under `.scratch` | Refused, as outside: the file lies behind a link that leaves the worktree. As the verb's help says, and not caused by the tent. The verb was not tried on an ordinary file of the worktree | Not reached |
| `lym shuttle hook-edit` | Works, and writes its record in the run folder | Nothing |
| `lym shuttle hook-batching` | Exit 0, wrote nothing for the one call tried | Nothing |
| `lym shuttle hook-web` | Exit 0, but the event is lost: the web log is read-only | Write of `_bolt/_lym/events` |
| `lym shuttle hook-ask-end` | Reported that the run has no events file, as none had been made | Untried with one |
| `lym creel hook-read` | Works: printed the waiting mail | The socket, and read of `_bolt/.lym/creel/flags` |
| `lym creel hook-wait` | Connects and waits. No mail woke it, neither inside nor outside, on a pane not launched as an agent | The socket |

The same gate tests run outside with `--host local --no-carry --wait` passed, 175 of 175.
Each gate call ran `tier0` over all three Go modules of `sand`.
A call outside without `--host local` ran on the farm.
The hooks that are plain shell lines in an agent's settings were not run; they write in the run folder.
These lym commands, which an agent's settings can also name, were not run:
`lym shuttle hook-python-allowed`, which the Python guard runs on a matching call,
`lym shuttle hook-fork-target`, which runs before a subagent spawn in a run with a fork target,
and the status line command.

## Git

| In the tent | Result |
| --- | --- |
| `git status`, `log`, `rev-parse`, `merge-base` | Works |
| Resolve a conflict left by a merge made outside, then `git add` and `git commit -m` | Works |
| `mv`, then `git add -A` and `git commit` | Works, recorded as a rename |
| `git -C _lym add -A` and `commit` in the records worktree | Works |
| `git mv`, `switch`, `merge`, `stash`, `restore --staged`, `fetch` | Refused: `.git` is locked, and the message names what to do instead |
| `git commit` in another worktree of the hub | Refused: not open for writing |

## What lym sees from outside

- The pane runs `tenter-tent`, under the process number `tenter list` shows.
  Below it come two `bwrap`, tenter's first program and the program.
- Those looked at, down to the outer `bwrap`, were in the pane's memory scope, with a limit of 8 GiB.
  The limit was not provoked.
- From outside, a tented process shows its environment and its folder, and has another process number inside.
- `TERM` to `tenter run` gave exit 143 and `KILL` 137, and nothing inside survived either.
  `lym reed remove` ended the tent too.
- The program's exit code comes through, such as 7, and 128 and the signal's number.
- 125 is both tenter's refusal and a program's own exit, and a program can print `tenter: error:` itself.
- What a tent started, also in the background, ended with it.
- lym in the tent names the machine `localhost`:
  the hub event of the tented board write says `localhost`, and the events written outside say `neve`.
  lym uses the machine name to tell which machine owns a run; the effect on that was not tried.

## Links

`_lym`, `.lym` and `.scratch` in the code worktree lead into the records worktree, and work when both are open.

- `--write` on the code worktree alone leaves all three read-only. With `--write` on both, they work.
- A policy line whose path goes through `.lym` stops the start, since the link lies in a folder open for writing.
  The line must name the records worktree.
- A `read` line on `tent-trial-weft/work/.lym/shuttle` closes writing there through both names,
  also for new files, and the folder cannot be moved.
- A `write` line on one existing file inside it opens that file: `hook-edit` appended to it.
  It could not be renamed, and no other file in the folder could be made.
- A file made after the start under such a line was not tried.

## Time

Means measured with `date` around a loop, on a machine with 12 processors and a load near 30.

| Start of `tenter run true` | Per start |
| --- | --- |
| Packs `git` | 134 ms, over 5 |
| Packs `git` and `go`, over 5 | 1291 ms in one run, 2419 ms in another |
| Packs `git` and `go`, over 30 | 2402 ms |

| One command, over 30 | Outside | Inside a running tent |
| --- | --- | --- |
| `lym version` | 42 ms | 59 ms |
| `lym board get` | 66 ms | 79 ms |
| `lym creel inbox` | 96 ms | 94 ms |

## What must move out of the tent, and what can stay

Must run outside, behind a socket:

- `lym gate test`: its records, slots, farm listener and state lie outside the worktree.
  A detached run would also end with the agent's tent; that was not tried.
- Board writes, and every other write to `_bolt`, the web log included.
- Starting the creel daemon: a client in a tent should only wait and try again.
- Pushes, fetches, merges and branch switches.

Can stay inside: `git add` and `commit`, `mv`, `lym quarry toc`, `resolve` and `move`, `hook-edit`, `hook-batching`,
and creel mail through the socket.
Board reads work with the hub readable.

What lym would have to change or set, none of it tried:

- Run its own commits outside, or start git without `-c` in a tent: the door takes no `core.hooksPath`.
  Commits through the door skip a repository's git hooks,
  which is also what lym sets `core.hooksPath` for, since lym installs no hook in that directory.
- Start a tent with a `PATH` free of a session's `rm` stand-in; see the second point below.
- Write policy lines with the records worktree's path, never through `.lym`.
- Narrow each agent with `--write <task>` and `--write <task>-weft`.

## Faults and gaps in tenter

- **The `go` pack makes a start 10 to 18 times slower.**
  134 ms without it, 1.3 to 2.4 s with it, against a module cache of 2.5 GB and a build cache of 44 GB.
  Which step takes the time was not looked into.
- **A stand-in first on `PATH` replaces the real program.**
  The pane's `PATH` began with a session's `rm` guard, a script that calls the next `rm`.
  The tent held only the guard, so `rm` answered `rm: command not found`.
- **The git door refuses `-c core.hooksPath`**, as documented.
  lym starts every git child that commits with it, so none of lym's own commits works in a tent.
- **The camp daemon stays in the memory scope of whatever ran `tenter up`.**
  It outlives the command and has its own session,
  but its cgroup was the scope of the pane that ran `tenter up`, with that pane's 8 GiB limit.
  Stopping that scope, or reaching its limit, would likely end the daemon under every tent; that was not tried.
  `tenter down` ended it.
- **125 cannot be told from a program's own 125**, as documented.
- **There is no `tenter --version`.**
- **Every start warns that `.env` under `exclude` matches nothing**, for the line `tenter init` writes.

## The earlier answers from lym's side

The three were `tenter-v3-lym-needs.md`, `tenter-v3-lym-answer.md` and `tenter-v3-lym-socket-answer.md`.
These held: mail through the socket folder with a read-only mount, the caller found through `tenter run`,
the two worktrees sharing the links, concluding a conflict with a plain `git commit`,
and that a creel client in a tent starts a daemon.

This one proved wrong or out of date for v1.1.0, in part:

- That `git` allows too little.
  `git rev-parse` and `git merge-base`, which it listed as not allowed, work.
  `git mv`, `git restore --staged` and `git fetch`, which it also listed, are refused, so that part held;
  plain `mv` with `git add -A` does the work of `git mv`.
  `git worktree` and `git push`, also in that answer, were not tried.

One is not settled: that a shell script starting the program in the pane makes creel skip it.
The wrapper panes were checked a few seconds after their start,
and lym counts a pane that shows only its start shell as live for the first 30 s
(`launchGrace` in `internal/reedengine/apply.go`).
By that code, a pane whose foreground process is `bash`, its start shell, reads as ended after that.

Asked for then and now there: `--write` per start, and `tenter camps --json`.
Still missing: a refusal a program can tell from a failed command, and `tenter list --json`.

## Not tried

A detached gate run, a memory limit being reached, a daemon restart under a live tent, a sleep,
a worktree made while a tent ran, `lym loom` checks, Claude and Codex,
a wrapper script in the pane for longer than 30 s,
`lym shuttle hook-python-allowed`, `lym shuttle hook-fork-target` and the status line command.

## What the trial left

The trial's camp, policy, panes and test note are removed, and `sand`'s config was not changed.
The board's content is as before.
Removing the note also committed what the tented write had left, and those two commits, a board write and a hub event,
stay in the history of `_bolt` and were pushed.
One more hub event commit, `9fb00e8`, records that `sand:RELAY` forwarded the trial's `lym creel post --parent`
to `sand:orch`.
It is in the history of `_bolt` too.
The hub's event log and digest keep their lines, and creel's journal the test mail.
The pair `tent-trial`, its local branches `tent-trial` and `tent-trial-side`, and `tent-trial` on the code origin,
are removed by the hub's orch after the change's review.
`tent-trial-weft` on the records origin goes with the pair.
The `go` pack let the tents write in the machine's own Go caches.
