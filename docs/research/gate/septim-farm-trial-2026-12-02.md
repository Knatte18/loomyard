# Septim farm trial, 2026-12-02

```yaml
date: 2026-12-02
commit: 561dfce7e
by: septim-farm-trial, darn writer on claude-sonnet-5-5
status: acted-on
outcome: >-
  tmux tests were fixed (`ee7f5e353`, `farm-tier2-green`),
  and a host switch (`93abe2e0a`, `gate-host-choice`) and SSH setup (`1021f40a8`, `septim-ssh-shortcut`) added;
  parity, peak memory and `/mnt/wslg` are still open.
```

The first trial of the gate farm on Septim: Windows with WSL2 (Ubuntu 26.04, kernel 6.6.87.2-microsoft-standard-WSL2, 16 threads, 31 GB RAM, `/srv/lf` tmpfs of 16 GB).
Neve is the caller (`192.168.1.167`).

Septim was reached over `ssh -p 2222 root@septim.lan` only.
No step ran in a Windows console, so four planned items were dropped: the pasted PowerShell command, the desktop shortcut, the "Press a key to close this window." wait and the Windows listener lock probe.
Sleep and wake were out of the trial.

## Result in short

| Item | Result |
|---|---|
| Pairing and fetch by digest | Done by hand over SSH; the farm connected and served. |
| `sha256sum` in the base distro | Present (`/usr/bin/sha256sum`). |
| Start probes | Passed once swap was off; Septim was not set up as the setup doc says. |
| Two concurrent farm runs, peak memory | Not measured. |
| Verdict parity with Neve | Not measured. |
| Disk listing across a run | Done. |
| `/mnt/wslg` with `guiApplications=false` | Not testable without Windows; mounted without the setting. |
| `apt-get` as root against its recordings | Done; the answers agree. |
| Name resolution of the caller | Done; resolves. |
| tmux-tier tests on the farm | They fail in bulk; see the tmux section. |

## Pairing

`lym gate farm pair` printed its PowerShell command.
The part that matters inside WSL2 is a here-document that writes `/var/lib/lymfarm/start-ly`.
It was applied by piping that body into `ssh -p 2222 root@septim.lan 'bash -s'`, which created `/var/lib/lymfarm` and the script (mode 0700).
`start-ly` reads `/dev/tty` to wait for a key, so it ran inside a tmux session on Septim (`tmux new-session -d -s lymfarm "bash /var/lib/lymfarm/start-ly"`).

Within 15 seconds:

- `/var/lib/lymfarm/lymfarm` (11 406 476 bytes) existed, fetched by its SHA-256 over the LAN from the caller's listener on `0.0.0.0:45027`;
- `lymfarm serve` ran;
- `lym gate status` showed one farm, machine `septim`, 2 slots, up.

What the shortcut and the "Press a key" wait do was not run.

What lym would need to do this itself, with no Windows console:

- a way to run the start script's installation over SSH, such as printing the script alone or taking an SSH target;
- a start path that works with no terminal, since the script's failure wait reads `/dev/tty`;
- a way to turn swap off from inside WSL2, since `swap=0` lives in Windows' `.wslconfig`.

## Septim's setup

Septim was not set up as the setup doc says:

- `/etc/wsl.conf` held `[automount] enabled=false` and `[interop] enabled=false` (plus `appendWindowsPath=false`), as required;
- 8 GB of swap was on (`/dev/sdc`), and no `memory=24GB` or `guiApplications=false` was set;
- `.wslconfig` is a Windows file this trial could not reach.

Swap was turned off with `swapoff -a` for the start.
The server started and has served since, so its probes passed with swap off.
Starting with swap on was not tried, so the swap refusal is not exercised on the real machine here.
The only 9p mount is `drivers /usr/lib/wsl/drivers`, no Windows drive.

## `/mnt/wslg`

`/mnt/wslg` is mounted (tmpfs, with the distro, `versions.txt`, `doc` and a `run/user/0` tmpfs under it) while `guiApplications=false` is unset.
Whether it goes away once the setting is on stays open; it needs the setting in `.wslconfig` and a `wsl --shutdown`.

## Name resolution

From inside WSL2, `getent hosts neve`, `neve.lan` and `Neve` each returned `192.168.1.167` (name servers `10.255.255.254`, search domain `lan`).
The farm dials the listener on `192.168.1.167:45027` and its connection showed as established from `172.24.61.67`.

## `apt-get` as root against its recordings

The recording script in `internal/farmserve/testdata/apt-get/SOURCES.md` was run again as root on Septim: jq, libjq1 and libonig5 purged, then update, update while the lists lock was held, install while the dpkg frontend lock was held, and the install.

| Answer | Exit code | Stdout | Stderr |
|---|---|---|---|
| `update` | same (0) | differs: 22 lines of fetched indexes against 4 cached `Hit` lines | same |
| `held-update` | same (100) | same | differs only in the holder's pid |
| `held-install` | same (100) | same | differs only in the holder's pid |
| `install` | same (0) | differs: `3 not upgraded` against `10`, and no `Get:` lines because the packages were cached | same |

The exit codes and the lock-refusal wording the installer reads (`E: Could not get lock /var/lib/apt/lists/lock` and `/var/lib/dpkg/lock-frontend`) agree with the recordings.
The differences are the machine's package state and pids, none a behavior change.

## What changed on WSL2's disk

A marker file was placed before the runs; `find / -xdev -newer` listed what changed afterwards, leaving out the apt trial's own paths.

- Only `/var/lib/lymfarm` changed from the farm itself: `lymfarm`, `lymfarm.pid`, `update.json` and its lock, `handoff.sock`.
- The remaining changes were man-db and package caches under `/var/cache` and `/usr/share/info`, from the apt trial's installs.
- Root filesystem use did not grow (21 644 MB used after, 22 GB before at the shell's rounding).
- Run files, the Go build cache, the module cache and the checked-out tree live under `/srv/lf` (tmpfs): while another run was active it held about 4 GB, of which `gocache` 3 079 MB, `prebuilt` 371 MB and `gomodcache` 333 MB.

## Concurrent runs, peak memory, parity

Not measured.
A call from the trial's session chooses its machine by the expected finish time, with no setting that forces the farm or Neve.
Two `lym gate test --wait --upto 1 --all --no-carry` calls both went to Neve, one after the other, since Neve's slots were free:

| Call | Wall | Result |
|---|---|---|
| first | 201 s | exit 0, 38 965 passed, 0 failed, 177 skipped |
| second | 278 s | exit 0, same counts |

Their run records carry no farm host.
The missing switch is a host choice (`auto`, `local` or `farm`) on `lym gate test`; with it the pair and the parity run need no stopping of the farm server.
A call with `--upto 2` was refused: tier2 is the tmux tier and the call names no package.
The concurrent pair and the parity run therefore used `--upto 1`, and tier2 was left out.

One datum on memory: while one other run's tier2 was on the farm, Septim showed 5 000 MB used, 4 010 MB of it shared (the tmpfs), 25 GB free, with `/srv/lf` at 4 007 MB.
That is one run, not the peak of two.

## tmux-tier tests on the farm

A tier2 run for another tree held a farm slot from 18:33:49 with an expected time of 241 s.
It was not stale: its `reedengine.test` process stayed alive on Septim for over 16 minutes.

Seen on Septim while it ran:

- the test process was in `futex_wait_queue` with one thread in `do_epoll_wait`, load average 0.02, RSS 31 MB;
- its environment held `HOME=/srv/lf/aisz/home`, `TMPDIR=/srv/lf/aisz/tmp/lym-999/<run>` and no `TERM` and no `TMUX`;
- it ran as `lymfarm-run` (uid 999) with the working directory `/srv/lf/aisz/tree/internal/reedengine`;
- it held `reed.lock` of a `TestBoot_TmuxConf...` test while new test directories still appeared at 18:49;
- no tmux server of the tests was alive: the only tmux process was the farm's own session, with its socket `/tmp/tmux-0/default`;
- the kernel log at about that start held `potentially unexpected fatal signal 6` and `11` for `sh` and for `lymfarm`.

That run ended at 1 241.7 s (the tier's timeout is 20 minutes; the record says it did not time out) with 341 failed of 39 282, host `septim`.
An earlier run of another tree on the farm ended at 458.3 s with 253 failed of 39 041.
344 failure lines in the first run, grouped by test, are real-tmux tests: `TestStrandWindowTarget_RealTmux` (12), `TestSmokeStatusStrandAcrossDriverSeeds` (12), `TestRunnerMode` (11), `TestRepairNames_OnRealPanes` (11), `TestEnsureShellWindow_RealTmux` (9) and more.
The messages are of three kinds:

- `no server running on /srv/lf/aisz/tmp/lym-999/<run>/tmux-999/<socket>`;
- `error connecting to <that socket> (No such file or directory)`;
- `server exited unexpectedly`.

The tmux sockets lie under the run's `TMPDIR` on the RAM root and the servers vanish or never start.
The cause is not isolated; a `tier2` call of `./internal/reedengine` on the farm and on Neve was not made.
The trial shows that tier2 does not pass on the farm as set up, and that a failing tmux run can hold a slot for its whole timeout.

## Other findings

- A run on a changed lym build makes the farm swap its server (`update.json` `swapped`, server arguments gained `-swapped`).
  The farm left the status for under a minute (`no farm is connected`) and came back with a new build id.
- Refusals met by a session that is not the prime: `lym config gate --set farm.enabled=true` and `lym gate farm pair` both need the prime, so pairing from another worktree is not possible.
