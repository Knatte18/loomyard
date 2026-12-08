# What a hub's life needs outside its closed area, walked on Neve, 2026-12-07

```yaml
date: 2026-12-07
commit: 83b144d63
by: area-outside-needs-survey, darn writer on claude-fable-5-2
status: open
outcome: >-
  open; `lym claude login` now hands Claude the terminal as its standard output (`area-claude-login-print`);
  questions 1, 2, 3, 5 and 6 are acted on, as entries of the area's grant list `area.grants`:
  the area shell's own rc file, `/dev/tty`, the machine id written by `lym area start`,
  `~/.ssh/config` and the public keys, and a PATH built from the execute rows with LYM_ variables kept by name;
  question 8 is acted on, as a walk up a directory's ancestors for an area hub reads every process's cgroup
  once instead of once per ancestor, and a pass over the hub records once instead of once per hub;
  question 4, Claude Code's state home, waits on its own task, and questions 7 and 9 are not acted on.
```

The trial of the closed area on the sandbox hub stopped at its first step:
a pane's bash was denied `~/.bashrc`, and `lym claude login B` ended with Claude's print-mode error.
This study walks the whole life of a hub inside an area once, under `strace`,
and lists every denial and every need outside the area, so that one design round can settle them together.
It changes no production code.

## Findings in short

- Three denials break something an operator sees: the shell's rc file, the machine record's lock and ssh's files.
  The machine record's lock is the severe one: on a machine with no machine id, no run starts inside the area.
- `lym claude login` fails the same way with the area off.
  Claude's standard input is a terminal; its standard output is a pipe that lym makes.
  The fault is in the login verb, not in the area.
- The darn run, its landing and its push were not observed inside the area, since the run never started.
  No session ever narrowed below the hub's domain, so a writer's verbs in a narrowed session were not observed either.
- Attach, the Slack relay's verbs, the window exit and git over HTTPS all worked.
  So did a gate call to a farm on this machine.
- The supervisor's work outside the area is small and matches its documented verbs.
- One cost surprised: lym inside the area read the cgroup file of every process on the machine, again and again.
  Those reads are four fifths of all traced calls, and the creel daemon alone made over half of them.

## Method

### The walk

The walk is `TestAreaSurveyWalk`, in `internal/areacli/survey_linux_test.go` at the study's commit;
the repository holds it no longer, since the area's confinement moved to tenter.
It builds a hub from the test fixtures, turns its area on, and starts the area under `strace -f`,
which then follows every process the supervisor starts, inside the area and outside it.
It then drives the steps below in the order an operator meets them.
A step that fails is recorded and the walk goes on, so one denial does not hide the next.

| Step | What the walk does |
|---|---|
| `area-start` | `lym area init`, the switch on, `lym area start` under `strace` |
| `beam-start-before-login` | `lym beam start` in the prime from a host shell, with no Claude login |
| `attach` | `lym reed attach` from a terminal outside the area |
| `pane-shell` | lines typed into the prime's shell pane: the shell's flags, `type` of its tools, a nested `bash -i`, `tty` |
| `claude-login` | `lym claude login B` typed into that pane, with the real `claude` binary, interrupted at its first screen |
| `seed-login` | a placeholder login written where the area's sessions read it, in place of the login not completed |
| `beam-start` | `lym beam start` again |
| `git-network` | `git fetch origin`, `git ls-remote` of a public GitHub repository over HTTPS, `ssh -T git@github.com` |
| `darn-run` | a fixture task filed on the board and `lym batten run`, with a stand-in script as every agent session |
| `landing-push` | a wait for the task's landing to reach the hub's bare origin |
| `window-exit` | the supervisor's `window` verb, asked from inside |
| `slack` | `lym slack start`, `status`, `away`, `back`, `stop` |
| `farm-gate` | the hub's farm turned on, a farm server started on this machine, `lym gate test --host farm` |
| `stop` | `lym area stop` |

### What the rig changes

The rig is not a real hub, and five of its differences bear on the results.

- The user's home is a fresh temp directory, `$HOME`.
  The password database still names the real home, `$REALHOME`.
  A fresh home has no machine record.
  ssh takes its home from the password database, so it read `$REALHOME/.ssh` while the area's grant follows `$HOME`.
  After the walks, the test's ssh command was restricted to the key and known hosts under `$HOME/.ssh`,
  and to no config file.
  So a new walk reproduces neither the `$REALHOME/.ssh` rows nor that command's read of `/etc/ssh/ssh_config`.
- The hub's origins are bare repositories on disk, which the area file grants as write rows.
  A real hub's origins are on the network.
- Every agent session is a stand-in shell script.
  Only the login step starts the real Claude Code, version 2.1.337, and it stops at the first screen.
  No login was completed and no model turn ran.
- The Slack relay gets `HTTPS_PROXY` pointing at a proxy of the test, which records each request and refuses it.
  No message reached Slack.
- `konsole` is a script that records its arguments, so no window opened, and the ssh agent's socket is the test's own.

### The runs

Two walks ran, both from one call:
`lym gate test --tier 3 --host local ./internal/areacli -- -run '^TestAreaSurveyWalk$' -timeout 60m`.

- Walk 1 ran every step through `stop`.
- Walk 2 ran through `slack` and was cut off about a minute and a half into `farm-gate`.
  A file of the table builder was edited while the walk ran,
  and the next poll of the call took the changed tree for a new call.
  That replaced the running one.
- That new call began a third walk, which was stopped by hand during its `darn-run` step.
  Its records are not in the tables.
  Its steps up to `git-network` ended as the same steps of walks 1 and 2 did.

Before the walks, the same steps ran over a hub with no area and no trace, `TestAreaSurveyShakedown`, to debug the rig.
Those runs are no walk data.
One fact from them is used below as a control: the outcome of the login step with the area off.

The kernel was 7.3.0-1007-oem, which answers Landlock ABI 11, and strace was 6.19.

### The tables

The table builder is
[`platform/area-outside-needs-survey/tables`](platform/area-outside-needs-survey/tables/main.go).
It builds the tables from a walk's raw directory:
`go run ./docs/research/platform/area-outside-needs-survey/tables <raw directory> <output directory>`.
The raw directory holds the per-thread trace files, the step times and the walk's own directories.
A walk leaves it under `.scratch/area-survey/`; it is not committed, since one walk's trace is about 700 MB.
The tables of both walks are in [`platform/area-outside-needs-survey/data`](platform/area-outside-needs-survey/data/).

| Table | Rows |
|---|---|
| `denials.tsv` | every call that failed with `EACCES` or `EPERM`: step, domain, process, call, the Landlock right it needed, resource |
| `outside-needs.tsv` | every path a process inside the area named that lies under neither the hub nor the area's temp root |
| `sockets.tsv` | every `bind`, `connect` and `sendto` with an address |
| `execs.tsv` | every program started, with the program that started it |
| `ioctls.tsv` | every terminal `ioctl`, and every `ioctl` that failed |
| `summary.tsv` | the trace's size and the processes per domain |

| | Walk 1 | Walk 2 |
|---|---|---|
| Trace files | 4818 | 4116 |
| Trace lines | 4,072,389 | 3,314,116 |
| Lines the builder could not read | 1 | 6 |
| Lines split by strace and skipped | 21 | 16 |
| Processes inside the area | 3876 | 3184 |
| Processes outside it | 122 | 152 |
| Processes in a narrowed session | 0 | 0 |

Five limits of the tables matter when reading them.

- A row's step is the last step that had started when the call was made.
  A call after the last listed step carries that step's name.
  So walk 2's `slack` rows hold the cut `farm-gate` call too,
  and the window placement, which runs on after the `window-exit` step ends, is counted under the steps that follow it.
- A denial is read from the error code, since strace does not say which check refused.
  The `readlinkat` rows of `area-start` are such a case:
  they are the kernel refusing another user's `/proc` links to a host process.
- Landlock governs no `stat`.
  A `lookup` row that succeeded says the path was named, not that a right was granted.
- A `write` row counts an open with `O_CREAT`.
  Such an open of a file that exists succeeds with the read right alone.
  The lock files under `~/.local/state/lym/hubs` show it.
- A line that strace split in two adds no row.
  In both walks these are `waitid` calls that never returned and the end of one `execve` made by a second thread;
  walk 1 also has unnamed `???` calls.
  That `execve` is the traced attach client starting `tmux`, so the client's later rows carry the name `lym`.
  No fork and no denied call was split.

## Step outcomes

| Step | Walk 1 | Walk 2 | What happened |
|---|---|---|---|
| `area-start` | ok, 3 s | ok, 5 s | The area started under the trace. |
| `beam-start-before-login` | failed, 7 s | failed, 23 s | Refused, as designed: no account holds a login. Its warnings name the machine record's lock. |
| `attach` | ok | ok | The traced attach client got its session. |
| `pane-shell` | failed | failed | `bash: $HOME/.bashrc: Permission denied`, at the pane's shell and at the nested one. |
| `claude-login` | failed, 10 s | failed, 10 s | `Error: Input must be provided either through stdin or as a prompt argument when using --print` |
| `beam-start` | ok, 11 s | ok, 11 s | Started, with the warnings that the prime was not claimed and the dobby not started. |
| `git-network` | ok | ok | Fetch and HTTPS passed. ssh ended `Host key verification failed`, exit 255. |
| `darn-run` | failed, 908 s | failed, 923 s | `lym batten run` refused at once; the step then waited out its limit. |
| `landing-push` | failed | failed | Nothing landed, since no run started. |
| `window-exit` | ok | ok | The supervisor started `konsole` and `lym area place-window`. |
| `slack` | ok, 39 s | ok, 22 s | Every verb answered; the relay asked the proxy for `slack.com:443`. |
| `farm-gate` | ok, 456 s | cut off | The listener started inside, the farm dialled it, and the tier ran on `farm:neve`. |
| `stop` | ok, 5 s | not reached | |

## Denials

Each row gives the choice this study recommends:
**grant**, the area's ruleset should grant it;
**supervisor**, the supervisor or another host-side step should do the work for the area;
**stop needing**, lym should stop needing it.
Counts are walk 1, then walk 2.
The two walks agree on every row they both reached.

| Step | Denied | Right | Process | Count | What it broke | Choice |
|---|---|---|---|---|---|---|
| `area-start` | `~/.local/state/lym/area/<hub key>/logs/trace-*.log`, created | make a file | `lym area exec`, the launcher | 1, 1 | The launcher's log file is never written. Nothing an operator sees. | **Stop needing**: the launcher logs under the hub's area directory, which it may write. |
| `beam-start-before-login`, `pane-shell` | `~/.bashrc`, read | read a file | `bash` | 3, 3 | The error line at every shell start; none of the operator's aliases, prompt or `PATH` additions. `/etc/bash.bashrc` was read. | **Stop needing**: an area shell starts with an rc file of the area's own. A grant would run host setup inside, with whatever it exports. |
| `stop`, at shell exit | `~/.bash_history`, created | make a file | `bash` | 3, not reached | The pane's history is lost, silently. | **Stop needing**: the area's rc sets `HISTFILE` under the hub's area directory. |
| every step that starts a pane | `/dev/tty`, opened for writing | write a file | `bash` | 19, 18 | Nothing seen: bash went on with the pane's own terminal. A program that prompts on `/dev/tty`, as ssh and git do for a passphrase, would fail. | **Grant** read, write and ioctl on the one file `/dev/tty`. It names the caller's own terminal, a pts the area may already write. |
| `beam-start-before-login`, `beam-start`, `darn-run` | `~/.config/lym/machine.lock`, created | make a file | `lym` | 5, 5 | The prime is not claimed, the dobby is not started, and `lym batten run` refuses: **no run starts**. | **Supervisor**: `lym area start` writes the machine id on the host before it starts the area, and lym inside only reads the record. |
| `claude-login` | `~/.local/state/claude`, made | make a directory | `claude` | 1, 1 | Nothing seen at the login screen. Claude Code keeps its version locks there. | **Stop needing**, pending a trial: give an area session a state home under the hub's area directory. See question 4. |
| `git-network` | `$REALHOME/.ssh/known_hosts`, read | read a file | `ssh` | 3, 3 | `Host key verification failed`; ssh exit 255. | A rig effect: the grant on `~/.ssh/known_hosts` follows `$HOME`, and ssh ignores `$HOME`. On a real hub the two are one file. **Keep** the grant. |
| `git-network` | `$REALHOME/.ssh/id_ed25519`, read | read a file | `ssh` | 2, 2 | Nothing by design: the area signs through the agent's socket. | **Keep** denied. |
| `git-network` | `$REALHOME/.ssh/id_ed25519.pub`, read | read a file | `ssh` | 1, 1 | ssh cannot tell which agent key to offer first. | See question 5. |
| `farm-gate` | `~/.config/go/telemetry/mode` read, `~/.config/go/telemetry/local` made | read a file, make a directory | `go` | 15, 5 | Nothing: Go goes on without telemetry. | **Keep** denied, as [landlock-trials-2026-12.md](platform/landlock-trials-2026-12.md) settled. |

The `area-start` rows for `/proc/<n>/cwd`, 268 and 272 of them, are no area denial.
They are the host-side start reading the working directory of every process,
and the kernel refusing those of other users.

### The login failure is not the area's

The trace shows what Claude got at the login step.
Its standard input and standard error were the pane's terminal, `/dev/pts/18` in walk 1.
Its standard output was a pipe, and its terminal `ioctl` on that pipe failed with `ENOTTY`.
Claude Code takes an output that is no terminal for print mode, and then asks for a prompt it was not given.

lym makes that pipe.
`loginCmd` in `internal/claudecli/machine.go` carries the operator audience.
On a terminal, `UseReadableOutput` in `internal/clihelp/readable.go` replaces such a command's output:
it becomes a summary writer.
`startOperatorSession` then hands that writer to the child as its standard output.
The writer is no file, so `os/exec` puts a pipe between Claude and it.

The control agrees.
With the area off, the last two rig runs started the real `claude` the same way and showed the same error line.
The task `area-claude-login-print` therefore names the wrong cause, and its fix is outside the area's code.

## Outside needs with no denial

These needs were met, by a rule the area already has or because the supervisor already does the work.
Each row says whether that should stay.

### Every step: programs, system files and devices

| Need | Seen | Choice |
|---|---|---|
| Programs under `/usr/bin`, `/usr/lib/git-core` and the Go root: `bash`, `sh`, `git`, `tmux`, `ssh`, `go` and small tools | every step | **Keep** the area file's execute rows, which `lym area init` derives. |
| The `lym` binary's own directory, granted for execute | every step | **Keep**. On a real machine this is all of `~/go/bin`. |
| Claude Code in the home: the link `~/.local/bin/claude` and `~/.local/share/claude/versions` | `claude-login` | **Keep** the execute rows. Claude cannot update itself inside; see question 4. |
| `PATH`, kept from the host shell | every step | Each program lookup walks every host directory first, most of them not granted. A program found in such a directory fails at exec. See question 6. |
| `/etc`: the loader cache, `passwd`, `group`, `nsswitch.conf`, `resolv.conf`, `hosts`, `localtime`, the certificate stores, `bash.bashrc`, `inputrc`, `terminfo`, `ssh/ssh_config`, `machine-id`, `os-release` | every step | **Keep** the row on `/etc`. It grants execute as well as read, and no walk executed a file under it. |
| `/proc`, `/sys`, `/dev` and `/run`, read | every step | **Keep**. |
| `/dev/null`, `/dev/ptmx` and `/dev/pts/<n>`, read and written | every pane | **Keep**. |
| The name service socket `/var/run/nscd/socket` | 30 and 26 connects, all `ENOENT` | Not present on Neve. Where a machine runs such a daemon the connect is denied and lookups fall back to files. See question 9. |

### Every step: the home and lym's state

Counts are walk 1, then walk 2.

| Need | Seen | Choice |
|---|---|---|
| `~/.gitconfig`, read by every git | 885 and 799 reads | **Keep** the grant. `~/.config/git` did not exist; its grant covers it where it does. |
| `~/.config/lym/machine.json`, read | 1831 and 1456 reads, all `ENOENT` | The record did not exist, so no rule was made for it. See the denial of its lock. |
| `~/.config/lym/area-<hub key>.yaml` of this hub and of every directory above the hub | lookups only | **Keep**: a `stat` needs no right. lym inside probes the area file of each parent directory. |
| `~/.local/state/lym/hubs`, read, its lock files opened with `O_CREAT` | 191 and 155 opens of each lock | **Keep**. The locks exist because the host-side start made them first; lym inside could not create them. |
| `~/.local/state/lym/claude-accounts`: the registry, the ledger and the usage files, read and written | 822 and 650 writes | **Keep** the write grant, which every session launch needs. |
| `~/.claude` and `~/.claude-account<n>`, the host's account directories | lookups only, 6216 and 4932 | **Keep** ungranted. lym inside only names them. |
| Every `LYM_*` variable of the shell that started the area | the pane's environment | The area's environment keeps the whole prefix. See question 6. |

### Sockets and the network

| Need | Seen | Choice |
|---|---|---|
| The area's tmux socket under the area's temp root | bound by tmux inside; 3352 and 2702 connects | **Keep**. |
| The hub's creel socket under the host's lym temp root | bound by the creel daemon inside; 475 and 378 connects | **Keep** the grant on the hub's creel directory. |
| The supervisor's socket in the area's state directory | 21 connects from lym inside in each walk | **Keep**: this is the area's one door to the host. |
| The farm listener: a unix socket under the hub, and a TCP port on every interface | `farm-gate` | **Keep**. The area handles no network right, so the listener binds freely and the farm dials in. |
| DNS at `127.0.0.53:53` | `claude`, `git-remote-https`, `ssh` | Open with the network. |
| `api.anthropic.com`'s address on port 443 | `claude` at the login screen | Open with the network. |
| GitHub on ports 443 and 22 | `git-remote-https`, `ssh` | Open with the network. |
| `slack.com:443` | the relay, outside the area, through the proxy | Already the **supervisor**'s: the relay is its child. |

### What the supervisor starts outside the area

The trace followed the supervisor too, so this list is what the host side ran, by step.

| Step | Program outside | Why |
|---|---|---|
| `area-start` | `go env`, 3 times per walk | The host-side start reads the Go root and caches for the area's rows. |
| `area-start` | `busctl --user call … StartTransientUnit` | The supervisor's own scope on the user bus. |
| `area-start` | `lym area supervise`, then `lym area exec --supervisor` | The supervisor and the one launcher, which restricts itself. |
| `attach`, each new pane | `busctl … StartTransientUnit`, `StopUnit` | One scope per pane and per attach client, through the bus the area cannot reach. |
| `window-exit` | `konsole`, then `lym area place-window` | The window verb. Placement runs `qdbus6` against KWin, `journalctl --user -u plasma-kwin_wayland` and `kscreen-doctor -j`. |
| `slack` | `lym slack relay --area-supervised` | The relay, which reads the Slack login in `~/.config/lym` and dials out. |

All of it is work the supervisor's documented verbs name.
**Keep** it there.
For its one window, the placement ran 20 `journalctl` and 80 `qdbus6` processes in walk 1, and 26 and 104 in walk 2.
The rig's `konsole` opens no window, so the placement looked for one until it gave up;
how many it runs for a real window was not measured.

### lym inside reads every process's cgroup

lym processes inside the area opened `/proc/<n>/cgroup` 3.28 million times in walk 1 and 2.70 million times in walk 2.
That is four fifths of all traced calls.
`lym creel daemon` alone made 1.86 million and 1.48 million of them.
That share was counted from the raw trace, as the opens in the files of every thread of each such process.
The committed tables name a reader only by its executable, so they cannot give it.
The reads succeed, since the area may read `/proc`.
The trace slows each call, so the count per hour on an untraced hub was not measured.
See question 8.

## Not observed

- **The darn run, its landing and its push inside the area.**
  The rig's user is fresh, so the machine has no id.
  lym inside could not create the lock beside the machine record,
  so the prime was never claimed and `lym batten run` refused.
- **A writer's verbs in a narrowed session.**
  No session narrowed: both walks hold no process in a session's domain.
- **A completed Claude login**, and whether a login made inside lands where the area's sessions read it.
- **ssh to an origin with the user's own home and agent.**
  The rig's home differs from the password database's, and its agent socket is a bare listener.
- **The git credential helper.**
  The HTTPS read was of a public repository and asked for no credential.
- **Slack past the proxy**, and a message's way back to a session.
- **Walk 2's farm call and stop**, and the `hibernate` and `deploy` exits in both walks.

A later trial reaches the darn run with one change of setup:
run `lym beam start` and stop the hub once from a host shell before the area is turned on.
That writes the machine id and claims the prime while lym may still write the record.

## Design questions for the operator

1. **The area shell's rc.**
   Should an area shell start from an rc file of the area's own?
   And what goes in it: a prompt that says the shell is inside, `HISTFILE`, `PATH`?
   The alternative, a read grant on the host's dot files, runs host setup inside the area.
2. **`/dev/tty`.**
   May the ruleset grant the one file `/dev/tty`?
   Without it bash starts, but a passphrase prompt cannot.
3. **The machine id on a machine that has none.**
   Should `lym area start` write it on the host, or refuse to start until `lym beam start` has run once outside?
   Either way lym inside stops asking for the record's lock.
4. **Claude Code's own files outside its config directory.**
   It makes `~/.local/state/claude` for its version locks and is denied.
   Its installed versions are granted for execute only, so it cannot update itself inside.
   Who updates Claude for an area hub: the operator on the host, or the supervisor?
   And does an area session get its own state home, or a grant on that one directory?
5. **ssh's own files.**
   The area reads `known_hosts` and reaches the agent.
   `~/.ssh/config` is not granted.
   Where an operator's origin depends on it, for a host alias or a jump host, ssh inside will not see it.
   The public keys are not granted either, so ssh offers the agent's keys in the agent's order.
   Grant read on the config and the `.pub` files, or keep ssh inside to plain origins?
6. **The environment.**
   The area keeps `PATH` and every `LYM_*` variable of the shell that started it.
   In the walks that carried the test runner's own variables inside.
   One of them is the path of a lym binary outside the area's rows.
   Should the area build `PATH` from its execute rows, and keep `LYM_*` by a list of names?
7. **The login verb.**
   `lym claude login` hands Claude a pipe on any terminal, and `lym claude run` starts Claude through the same code.
   The fix is in the operator verbs' output wrapper, not in the area.
   Should `area-claude-login-print` be re-scoped to it?
8. **lym's `/proc` reads.**
   Is a read of every process's cgroup file per check intended inside an area, and how often does it run with no trace?
9. **Machines with a name service daemon.**
   Neve runs none.
   On a machine with `nscd` or `sssd`, should the area get a connect row for its socket?
   Or should it rely on the fallback to files?

Tasks `area-shell-bashrc` and `area-claude-login-print` wait for the answers to questions 1 and 7.
