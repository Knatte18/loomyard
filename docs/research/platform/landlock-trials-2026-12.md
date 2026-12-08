# Landlock in small standalone binaries on Neve, 2026-12

```yaml
date: 2026-12-05
commit: 6c352c9ff
by: landlock-trial-binaries, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; trial 5's account directory finding was measured further in account-dir-trial-2026-12.md
  (area-account-dir-trial), which also settled that Claude Code replaces .credentials.json by rename;
  on trial 7, the area's restriction closed every descriptor its process inherited above standard error
  (area-restrict-hygiene) until it was removed from lym, the confinement moving to the tenter module;
  trial 4's denied telemetry open stays, since Go 1.26 reads its telemetry mode only from its mode file
  and GOTELEMETRY is a report-only go env value, so no area environment value turns it off, and Go goes on without it;
  nothing has yet acted on the other results.
```

How Landlock behaves on Neve's kernel for each assumption the closed area's design rests on.
The trials ran outside lym, before more area code goes into lym.
Seven standalone programs under [`landlock-trials/`](landlock-trials/) each try one question.
[`run.sh`](landlock-trials/run.sh) built them and ran each twice on Neve, from a shell outside every tmux server.
Each run had its own empty directory under `/tmp`.
No lym process and no hub process was restricted, and no lym production code changed.
The report is a snapshot of those runs.
The raw output of each run is under [`landlock-trials/data/`](landlock-trials/data/).
D-numbers name the decisions of the closed area's design,
as in [landlock-abi9-kernel-2026-11-30.md](landlock-abi9-kernel-2026-11-30.md).

## Answer in brief

On kernel 7.3.0-1007-oem, which answers Landlock ABI 11, every assumption the trials reached holds.
Both runs of every trial agree line for line, bar pids, thread counts, temporary paths, commit hashes and times.
The checks marked DIFFERS in the data are faults of the trials, not of Landlock or the design.
They are a pair in `socket-grants` and one line per succeeding order in `threads-seccomp`.
Each trial's section explains its own.
These questions stay open:

- whether a process in a nested domain reaches a socket made in the outer domain without a grant;
- whether a command sent through `detach-client -E` runs in the attach client's domain or the server's;
- whether Claude Code replaces `.credentials.json` by rename, since no token refresh fell between the two runs;
- whether the area's ruleset fails loud on a missing path or skips it, since no trial runs its ruleset builder;
- what shell tools print in a working directory the ruleset leaves out, since the trial's shell never started.

Two results go beyond what the design states and are put to the operator before any area task goes on:

- An agent can replace the `settings.json` link of an account directory it may write with a file of its own.
  It can also remove the `plugins` link, though it cannot write through either link.
- A descriptor opened before the restriction keeps its write and truncate rights after it.

## Runs

| Trial | Run 1 | Run 2 |
|---|---|---|
| `inheritance` | every check holds | same |
| `socket-grants` | two checks differ, a trial fault | same |
| `tmux-domain` | every check holds, tmux 3.6 | same |
| `toolchain` | every command ran as in the baseline | same |
| `account-links` | every check holds | same; the credentials file's inode unchanged |
| `threads-seccomp`, cgo off | one check differs per order, a trial fault | same |
| `threads-seccomp`, cgo on | one check differs per order, a trial fault | same |
| `failure-modes` | every check holds | same |

Every run reported kernel 7.3.0-1007-oem and Landlock ABI 11.

## 1. Inheritance and scope

In [`inheritance/main.go`](landlock-trials/inheritance/main.go) a launcher starts a sibling and a restricted child.
The restricted child starts a grandchild.

- Every thread of the restricted child shows `NoNewPrivs: 1`.
  It writes its granted directory and gets `EACCES` in the denied one, and so does a shell it starts.
- Its signal 0 to the sibling and to its parent gets `EPERM`.
  So does its connect to the sibling's abstract socket: the signal and abstract-socket scopes hold.
- The grandchild inherits the domain: `NoNewPrivs: 1`, and the same writes allowed and denied.
  Its signal 0 to its parent succeeds, since they share a domain.
- The grandchild's second ruleset, which grants the denied directory, applies without error.
  The write still gets `EACCES`: a nested domain cannot widen.
  After nesting, its signal 0 to its parent gets `EPERM`, while the parent's signal to it succeeds.
- The parent shell and the launcher show `NoNewPrivs: 0`.
  The sibling, the launcher and a shell the launcher starts write the denied directory.
  The sibling and the launcher signal the restricted child and connect to its abstract socket.
  The launcher's checks hold while the restricted child lives and after it exits.

The design's assumption that the domain binds the area's tree and nothing beside it (D1, D3) holds.

## 2. Socket grants (D5, D6)

In [`socket-grants/main.go`](landlock-trials/socket-grants/main.go) a restricted child handles every ABI 9 right.
It grants `LANDLOCK_ACCESS_FS_RESOLVE_UNIX` on one directory and one socket file.
Every target connects in the unrestricted baseline.

| Target, from the restricted child | Result |
|---|---|
| a socket in the granted directory, made before the restriction | ok |
| the granted socket file | ok |
| a socket in the granted directory made after the restriction | ok |
| the granted socket file after it was removed and bound again | `EACCES` |
| an ungranted socket | `EACCES` |
| a symlink to the ungranted socket, beside it or inside the granted directory | `EACCES` |
| the ungranted socket through `/proc/self/fd` of an `O_PATH` descriptor | `EACCES` |
| the granted directory's socket by a relative path | ok |
| a datagram addressed to an ungranted socket, and one to a socket in the granted directory | `EACCES`, ok |
| the session bus, `/run/user/1000/systemd/private`, the system bus, the SSH agent | `EACCES` |
| a datagram addressed to the journal | `EACCES` |
| the launcher's abstract socket | `EPERM` |
| a socket the child bound itself, in no grant | ok |

So a directory grant covers sockets made later, and a file grant is lost when the socket is made again, as D5 states.
No path, symlink or magic link reaches an ungranted socket.

The two checks marked DIFFERS are a fault of the trial.
The grandchild meant to nest a domain that handles only `LANDLOCK_ACCESS_FS_RESOLVE_UNIX`.
Its ruleset also carried a rule granting read and execute on `/`, rights that ruleset does not handle.
The kernel refuses such a rule with `EINVAL`, as the `right-not-handled` case of trial 7 shows.
So no nested domain was made.
The grandchild's later connect to its parent's socket then succeeded within the shared domain.
Whether a nested domain reaches a socket made in its outer domain is therefore unmeasured.
The area makes no nested domain: its attach client is a sibling domain, which trial 3 measures.
Dropping the read rule from the grandchild's ruleset would measure it.

## 3. tmux under a domain (D6)

In [`tmux-domain/main.go`](landlock-trials/tmux-domain/main.go) a restricted child starts a tmux 3.6 server.
Every restricted process holds the area's grants on `/dev/null`, `/dev/pts` and `/dev/ptmx`.

- The server starts inside the domain.
  Its pane shows `NoNewPrivs: 1`.
  It gets `EACCES` writing outside the trial's directory and connecting to the session bus.
  It connects to the server's own socket with no grant.
- An unrestricted `list-sessions` reaches the server.
- In a sibling domain with no grant on the socket, tmux fails with `error connecting to <socket> (Permission denied)`.
  It exits 1, and a signal 0 to the server from that domain gets `EPERM`.
- From a sibling domain granted the socket's directory, `list-sessions` succeeds.
  An `attach-session` from that domain on a new terminal shows in `list-clients` as attached.
- `detach-client -E` replaces that client with a command that runs under a Landlock restriction.
  The command shows `NoNewPrivs: 1` and gets `EACCES` outside the trial's directory and at the session bus.
  It reaches the server's socket.
- An unrestricted `kill-server` ends the server.

The attach client's extra grant on the directory holding the server's socket (D6) is both needed and enough.
A command an agent sends through `detach-client -E` stays restricted;
whether it runs in the attach client's domain or the server's is not measured.

## 4. Toolchain under the area's allow list (D6, D10)

[`toolchain/main.go`](landlock-trials/toolchain/main.go) runs the same commands over two copies of a small tree.
One run is unrestricted; the other runs under the area's allow list.
Both get the area's environment and run under `strace -f -Z`.

| Command | Under the ruleset | Calls denied only under the ruleset |
|---|---|---|
| `go version`, `go env`, `go build` | as the baseline | `openat ~/.config/go/telemetry/local/weekends` |
| the built binary | as the baseline | none |
| `git init`, `add`, `commit`, `status`, `log` | as the baseline | none |
| `claude --version` (2.1.337) | as the baseline | none |

Every command succeeded under the ruleset with the same output as the baseline.
The one denied path is Go's telemetry file under `~/.config/go`, which the area does not grant; Go goes on without it.
Setting `GOTELEMETRY=off` in the area's environment, or leaving the denial, are both open choices.
`go` and `git` need no grant beyond the trial's allow list:
the system directories, reads on `/proc`, `/sys`, `/dev` and `/run`, the device grants,
Claude Code's launcher and releases, `~/.gitconfig`, `~/.config/git`, the hub and its caches.

## 5. Linked account directories (D10, issue #356)

[`account-links/main.go`](landlock-trials/account-links/main.go) builds a copy of an account directory's layout.
Its `plugins` and `settings.json` link into a stand-in for `~/.claude`.
A restricted child is granted write on the account directory and read on the two link targets alone.

| Act of the restricted child | Result |
|---|---|
| read `settings.json` and a file under `plugins` through their links | ok |
| open `settings.json` through its link for write | `EACCES` |
| create a file under `plugins` through its link | `EACCES` |
| read through a link to a target with no grant | `EACCES` |
| write the settings target directly | `EACCES` |
| rewrite `.credentials.json` in place, and replace it by rename | ok, ok |
| make a new link to the settings target, then open it for write | ok, `EACCES` |
| replace the `settings.json` link with a file of its own by rename | ok |
| remove the `plugins` link | ok |

After the child ran, both link targets were unchanged.
A write grant on the account directory therefore reaches no link target, as issue #356 assumed.
Both an in-place rewrite and a rename of the credentials file work under that grant.
An agent can, though, swap the account directory's links for files of its own.
The hooks and plugins its next session loads are then its own.
Under D10 the area's account directories are the area's own and their hooks run only in its sessions,
so this stays inside the area.

The real `~/.claude/.credentials.json` showed inode 41078109 and mtime 2026-12-05T09:09:10Z in both runs.
No token refresh fell between them, so whether Claude Code writes the file by rename is still unseen.
The trial's `-watch <duration>` mode, run across a refresh, would show it.

## 6. Threads and seccomp (D3, D4)

[`threads-seccomp/main.go`](landlock-trials/threads-seccomp/main.go) was built with cgo off and on.
In the cgo build `syscall.AllThreadsSyscall` answers `ENOTSUP`, as in lym.
Each variant locks six idle goroutines to their own threads before it restricts itself.

| Variant | Result, cgo off and on |
|---|---|
| `no_new_privs` on one thread, Landlock with TSYNC, then the filter with TSYNC (D3's order) | both succeed |
| `no_new_privs` on one thread, the filter with TSYNC, then Landlock with TSYNC | both succeed |
| Landlock with no `no_new_privs` | `EPERM` |
| the filter with no `no_new_privs` | `EACCES` |

In both succeeding orders, every thread already shows `NoNewPrivs: 1` after the first step.
After both steps, every thread shows `NoNewPrivs 1, Seccomp 2, Seccomp_filters 1`.
Every thread gets `EACCES` on the denied write.
So do a thread started later, a Go child and a shell.
`clone3` and an x32 `getpid` get `ENOSYS`, in the process and in its child.
The shell starts despite `clone3`'s refusal, so its C library falls back to `clone`.
D3's order and the reverse order both work, and either TSYNC carries `no_new_privs` to every thread.

The check marked DIFFERS, `os/exec starts /bin/true: EACCES`, is a fault of the trial's ruleset.
That ruleset grants only read and execute on `/` and write on one directory, and no write on `/dev/null`.
With no `Stdout` or `Stderr` set, `exec.Cmd.Run` opens `/dev/null` for writing.
Landlock refuses that open before any process starts.
The shell started through `exec.Cmd.Output`, which opens `/dev/null` only for reading.
The Go child had its output set, so it ran too.
The area's ruleset grants read and write on `/dev/null` (D6).
This result shows that every Go program of the area needs that grant.

## 7. Failure modes

[`failure-modes/main.go`](landlock-trials/failure-modes/main.go) runs each case in its own child.

| Case | What the caller sees |
|---|---|
| a rule on a missing path | `open <path>: no such file or directory`, from the `O_PATH` open before any Landlock call |
| a rule on a directory removed after its descriptor was opened | the rule and the restriction succeed; a create at the old path gets `ENOENT` |
| `READ_DIR` granted on a regular file | `EINVAL` from `landlock_add_rule` |
| a right the ruleset does not handle | `EINVAL` from `landlock_add_rule` |
| a rule granting no right | `ENOMSG` from `landlock_add_rule` |
| a filesystem right bit from 17 to 23, a scope bit from 2 to 5, or bit 63 | `EINVAL` from `landlock_create_ruleset` |
| `landlock_restrict_self` with no `no_new_privs` | `EPERM` |
| a ruleset that leaves out the working directory | `getwd` still answers it; listing it, reading or creating a file in it by a relative path get `EACCES` |
| a descriptor opened for write before the restriction | a new open gets `EACCES`; a write and a truncate through the old descriptor succeed |
| nested domains | 16 succeed, the 17th gets `E2BIG` |
| `MAKE_SOCK` handled and granted nowhere | `listen unix <path>: bind: permission denied` |

ABI 11 refuses filesystem bits 17 to 23 and 63, and scope bits 2 to 5, the bits the trial tried.
So no filesystem right this kernel accepts among those tried lies outside the ABI 9 set the area handles.
A ruleset leaving out the working directory fails at the first relative access, not at the restriction.
The error there does not name the cause.
The trial's shell commands in that directory did not start: the case's ruleset left out `/dev`.
So `exec.Cmd` could not open `/dev/null`, and what `ls`, `git status` and `go env` print there is unmeasured.
A descriptor keeps the rights it was opened with.
So any writable descriptor a process holds when it restricts itself crosses into the area.

## Where the design holds or differs

| Assumption | Trial | Holds |
|---|---|---|
| One domain binds the process that restricts itself and everything it starts, and nothing beside it (D1, D3) | 1 | yes |
| Signal and abstract-socket scopes refuse across the domain's edge with `EPERM` (D3, Constraints) | 1, 2, 3 | yes |
| A connect or addressed send to an ungranted pathname socket gets `EACCES`, through any path (D5) | 2 | yes |
| A directory grant covers sockets made later; a socket file grant does not survive the socket being made again (D5) | 2 | yes |
| A socket made in the same domain needs no grant (D5) | 2, 3 | yes |
| A socket made in an outer domain needs a grant from a nested one | 2 | unmeasured, a trial fault |
| The attach client needs a grant on the server socket's directory, and `detach-client -E` runs under its restriction (D6) | 3 | the grant: yes; the `-E` command runs restricted, its domain unmeasured |
| `go`, `git` and `claude --version` run under the allow list (D6) | 4 | yes; Go's telemetry file is denied and Go goes on |
| A write grant on an account directory reaches no link target (issue #356) | 5 | yes; the links themselves can be replaced |
| Claude Code writes `.credentials.json` by rename (issue #356) | 5 | unmeasured |
| `no_new_privs` on one thread then Landlock TSYNC and filter TSYNC reach every thread, cgo or not (D3) | 6 | yes, in either order |
| The filter refuses `clone3` and x32 calls with `ENOSYS`, and children fall back and inherit it (D4) | 6 | yes |
| The area needs `/dev/null` writable (D6) | 6, 7 | yes, every Go `exec.Cmd.Run` without output set opens it |
| The area's ruleset fails loud on a missing path at start (D3) | 7 | unmeasured: a rule's `O_PATH` open on a missing path fails with `ENOENT` before any Landlock call, and no trial runs the area's ruleset builder |
| Nothing opened before the restriction carries rights into the area | 7 | not stated by the design; an open descriptor keeps its rights |
