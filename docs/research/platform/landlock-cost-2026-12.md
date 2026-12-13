# What the closed area's restriction costs per process start and file access on Neve, 2026-12

```yaml
date: 2026-12-05
commit: d6e8432b9
by: machinecost-landlock-cost, darn writer on claude-opus-5-5
status: declined
outcome: >-
  declined; the restriction it measured was removed from lym with the closed area,
  for confining each session through the tenter module (`remove-closed-area`).
```

Whether the closed area's restriction makes a test run's process starts, file operations and git steps slower on Neve.
The restriction is the area's Landlock ruleset and its seccomp filter, applied the way an area's launcher applies them.
`tools/machinecost probe -landlock` applies both to the probe's own process before its first measurement,
so every process it times starts restricted.
The unrestricted figures come from the same probe without the flag.
OSL-1046 pays about 3 ms per process start that Neve does not, by that machine's `machinecost probe` figure;
[gate-test-xdr.md](../../benchmarks/gate-test-xdr.md) holds that machine's gate test timings;
its kernel cannot run Landlock ABI 9 yet, so this report holds Neve's half only.

## Machine

```yaml
host: Neve
cpu: AMD Ryzen AI 7 445 w/ Radeon 840M, 12 cores
kernel: 7.3.0-1007-oem
landlock_abi: 11
governor: powersave
go: go1.26.8
git: 2.53.0
endpoint_agent: none (/opt/traps absent)
```

## Method

The probe was built with `go build -o` from this repository at the commit above, with the `-landlock` mode added,
and run from the worktree root, where the hub's worktrees live.
Each run measured in one `-dir` folder inside that worktree and timed the `lym` on PATH, with the probe's default counts:
200 starts per command, 200 repetitions of each file operation, 3 freshly linked binaries and 20 git rounds.
Six runs went one after another, alternating unrestricted and restricted, starting with an unrestricted one.

The hub has no area file, so the restricted runs took the ruleset of the file `lym area init` would write on this machine:
read and execute on `/usr`, `/bin`, `/lib`, `/lib64`, `/etc`, `/opt`, the Go toolchain, the engines' programs and lym's folder,
write on the hub root, the area's temp root and the area's Go caches, and the area's derived read and socket rules.
31 rules of that ruleset name a path that exists here, and those 31 were applied; a rule on a missing path covers no access.
The seccomp filter is applied with the ruleset in one step, so the figures are of the two together.
The process ran under one Landlock domain; a nested role domain is not measured.

The machine was busy throughout: the 1-minute load average read between 26.8 and 34.4 on 12 cores,
and the CPU pressure `some` avg10 between 29 and 73.
Every wall figure below carries that contention; the children's user and system times carry less of it.
An earlier restricted attempt stopped before its first measurement, on the plugin marketplace that lies inside this hub;
the probe was changed to skip that start check, and the attempt is not counted.

## Results

Each cell is one run's figure, the median over that run's repetitions unless the name says otherwise.
Starts are in microseconds per start; `cpu` is the started children's user plus system time per start.

| Measurement | Plain 1 | Plain 2 | Plain 3 | Restricted 1 | Restricted 2 | Restricted 3 |
|---|---|---|---|---|---|---|
| `/bin/true` start, wall µs | 668.6 | 612.1 | 1585.8 | 3048.2 | 2463.5 | 524.9 |
| `/bin/true` start, cpu µs | 507.7 | 501.2 | 699.0 | 771.4 | 783.1 | 414.0 |
| `git --version` start, wall µs | 1867.3 | 1373.7 | 2425.8 | 2873.3 | 4105.6 | 1357.0 |
| `git --version` start, cpu µs | 1297.6 | 1183.7 | 1319.9 | 1347.6 | 1416.3 | 1145.5 |
| `lym --help` start, wall µs | 11457.2 | 24749.8 | 13551.9 | 14058.5 | 35535.8 | 14707.9 |
| `lym --help` start, cpu µs | 12750.9 | 15913.9 | 14123.6 | 13889.0 | 16910.6 | 14270.0 |
| new binary, first run ms | 1.1 | 1.8 | 1.3 | 8.3 | 8.4 | 2.2 |
| new binary, second run ms | 1.5 | 3.8 | 1.6 | 5.1 | 6.7 | 1.4 |
| create, write, close, delete µs | 12.8 | 17.1 | 13.4 | 16.6 | 17.4 | 18.5 |
| stat µs | 0.7 | 0.9 | 0.7 | 1.1 | 1.0 | 1.1 |
| mkdir and rmdir µs | 17.3 | 19.1 | 15.8 | 28.2 | 20.1 | 19.9 |
| 4 KiB write µs | 1.3 | 1.0 | 0.8 | 1.1 | 1.0 | 1.4 |
| 4 KiB write and fsync µs | 1213.8 | 1657.9 | 1196.1 | 2046.1 | 1972.2 | 1203.0 |
| git init, wall ms | 1.7 | 3.2 | 2.1 | 3.8 | 4.3 | 2.3 |
| git clone, wall ms | 4.6 | 9.9 | 5.4 | 10.4 | 10.5 | 5.2 |
| git add, wall ms | 1.4 | 3.6 | 2.0 | 2.8 | 3.5 | 1.8 |
| git commit, wall ms | 1.9 | 3.9 | 2.5 | 4.4 | 4.7 | 2.0 |
| git push, wall ms | 10.4 | 23.9 | 13.0 | 28.0 | 31.0 | 11.6 |

Each git step started the same number of git processes in both modes: init 1, clone 2, add 1, commit 1, push 6.

## Findings

1. **A path lookup costs a little more under the restriction, and a write on an open file costs nothing more.**
   Every restricted `stat` (1.0 to 1.1 µs) is slower than every unrestricted one (0.7 to 0.9 µs),
   and every restricted mkdir and rmdir pair (19.9 to 28.2 µs) is slower than every unrestricted one (15.8 to 19.1 µs).
   A 4 KiB write on an open file reads the same in both modes, 0.8 to 1.4 µs:
   Landlock checks a file when it is opened, not on each write.
   The rise is about 0.1 to 0.4 µs per `stat` and about 1 to 12 µs per mkdir and rmdir pair;
   3000 `stat` calls at 0.4 µs come to 1.2 ms.
2. **No fixed per-start cost shows on Neve.**
   The first two restricted runs started `/bin/true` at 3.0 and 2.5 ms, four times the plain runs,
   but the third restricted run started it at 0.52 ms, faster than every plain run.
   A restriction that added a millisecond to each start could not produce that run,
   so the spread of the first two is the machine's load, not the restriction.
   The children's CPU per start overlaps between the modes for all three commands.
3. **The first run of a new binary separates; the git workload matches the plain runs only in the quiet third run.**
   The first run of a freshly linked binary read 8.3, 8.4 and 2.2 ms restricted against 1.1, 1.8 and 1.3 ms plain:
   every restricted run is slower than every plain run, the third by 0.4 ms over the slowest plain one.
   It is the one start-side measurement where the restricted runs separate from the plain ones.
   Three runs of each mode cannot tell whether the restriction or the load caused the third run's 0.4 ms.
   On git, the first two restricted runs are slower than the slowest plain run on init (3.8 and 4.3 against 3.2 ms),
   clone (10.4 and 10.5 against 9.9), commit (4.4 and 4.7 against 3.9) and push (28.0 and 31.0 against 23.9),
   and within the plain spread on add.
   The third restricted run matches the plain runs on every git step.
4. **The figures cannot rank Neve against OSL-1046's 3 ms per start yet.**
   Under this load, a cost per start below about 1 ms cannot be told from noise.
   A repeat on a quiet Neve would narrow it, and OSL-1046's half needs a kernel with Landlock ABI 9 or later.
