# Live anonymous memory of waiting lym processes after the step-loop fold and the object-cache bound

```yaml
date: 2026-12-19
commit: 2cf93d863
by: wait-process-live-after-figures, darn writer on claude-opus-5-5
status: acted-on
outcome: >-
  an idle go-git object store now drops its pack index with its cached objects, `gate test` waiting on a detached run
  releases what its reads loaded before it waits, the dobby and the pusher release the same in their waits,
  and a waiting process writes its heap report on SIGUSR1; no live profile has been taken.
```

## Question

Two changes aimed to cut the memory of lym processes that only wait.
`5b909d441` bounded the go-git object cache to 16 MiB, released it after 30 s without object reads,
and lowered the collector's growth target of waiting commands to 50%.
`2cf93d863` folded a Go driver's step loop into `lym loom drive` and trimmed the start heap.
Both were measured only at a waiting command's start.
This study reads the anonymous memory of live processes on the installed build that holds both,
and compares it with the table taken before `5b909d441`.

## Method

`/home/knatte/go/bin/lym`, built from `2cf93d863`, was installed at 21:12:55 on Neve.
Two snapshots read the `Anonymous:` line of `/proc/<pid>/smaps_rollup` for every process named `lym`,
at 21:15:15 and 21:16:42 (snapshot 1) and at 21:17:38 (snapshot 2).
Each process's build is the `vcs.revision` that `go version -m /proc/<pid>/exe` reads,
and its age is `ps -o etimes`.
No process was restarted for the study, and the machine ran its usual load of runs in flight, with test runs among them.

Figures are in MiB, `smaps_rollup`'s kB divided by 1024.
The before table, from the `5b909d441` commit message, states MB with no unit basis;
the gap between MB and MiB, under 5%, is small against the differences below.

Some processes re-execute themselves when a new binary is installed:
`beam dobby`, `loom checklist`, `orch watch`, `slack relay` and `batten overview` kept their pid and start time and run `2cf93d863`.
`ps` gives no age since that exec.
The dobby still ran the old image at 21:15:15 and the new one at 21:16:42,
so at snapshot 2 it had run the new image for 56 to 143 s.

The ages are short:
at snapshot 2, no process of a kind that works and then waits had run the new image for more than four minutes.
Older processes built from `5b909d441` or later, which hold the cache bound but not the fold, show how a step grows over tens of minutes.

## Results

### Processes the before table names

| Process | Before | Build | Age | After |
|---|---|---|---|---|
| waiting `loom step` | 167–227 MB; one at 43 MB | `2cf93d863` | 69 s / 158 s / 214 s | 111 / 145 / 147 MiB, one process read three times |
| | | `2cf93d863`, child of an unfolded loop | 101–104 s | 33 MiB, two processes |
| | | `5b909d441`–`e22526669`, bound, unfolded | 10–45 min | 149–168 MiB, four processes; one at 30 MiB |
| | | `09fd48822`, `8f03d9513`, before the bound | 98–158 min | 168–242 MiB, six processes |
| `beam dobby` | 264 MB | `2cf93d863` | at most 87 s / 56–143 s since exec | 218 / 211 MiB |
| `loom pusher`, board worktree | 299 MB | `2cf93d863` | 96 s, one process | 219 MiB |
| | | `2cf93d863` | 49 s / 104 s, the next process | 97 / 218 MiB |
| `loom pusher`, one run's worktree | 89–133 MB RSS | `2cf93d863` | 11 s | 48–49 MiB, four processes |
| `loom pusher`, prime and `test-fold-ideengine` | | `2cf93d863` | 22 s and 30 s | 69 and 58 MiB |
| `loom drive` | 12–13 MB | `2cf93d863` | 221 s | 10.5 MiB |
| `loom checklist` | 12–13 MB | `2cf93d863`, re-executed | | 9.4–11.1 MiB, thirteen processes |
| `loom step --until-stop` waiter | 12–15 MB | older builds only | 10–158 min | 11–17 MiB |
| `loom step --until-stop` keeper | 12–15 MB | older builds only | 10–158 min | 9.3–10.1 MiB |
| `creel hook-wait` | 9 MB | `2cf93d863` | 5–176 s | 7.7–10.5 MiB, seven processes |

### One Go-driven run's processes

The run of this study, started on `2cf93d863` at 21:13:59, at snapshot 2:

| Process | Anonymous |
|---|---|
| `loom checklist` | 10.2 MiB |
| `loom drive` | 10.5 MiB |
| `loom step`, waiting on its agent session | 147.2 MiB |
| Together | 168 MiB |

It has no keeper and no loop process.
The run `test-fold-ideengine`, started on `e22526669`, holds the bound but not the fold:
`loom checklist` 10.4, `loom drive` 9.8, keeper 9.3, loop 11.4 and `loom step` 154.4 MiB, 195 MiB together.
The processes that only wait went from 41 MiB to 21 MiB; the step child, 87% of the folded run's total, is unchanged by the fold.
Each agent session's `creel hook-wait`, 8–10 MiB while it waits, comes on top.

### Gate processes, not in the before table

| Process | Build | Age | Anonymous |
|---|---|---|---|
| `gate test --gate card`, waiting on its detached run | `2cf93d863` | 12–119 s | 166–170 MiB, four processes |
| `gate test --wait --gate darn-guards` | `2cf93d863` | 30 s | 235 MiB |
| `gate test --wait --gate webster` | `2cf93d863` | 16 s / 71 s | 248 / 45 MiB |
| `gate run-detached` | `2cf93d863` | 36 s / 91 s, one process | 252 / 39 MiB |
| `gate run-detached`, others | `2cf93d863` | 10–205 s | 32–59 MiB |
| `gate farm listen` | `2cf93d863` | about 2 min | 10–18 MiB, five processes |

## Findings

1. **The fold works as built.**
   A run on the new build has `loom drive` and `loom checklist` beside its step child, at 10–11 MiB each,
   where an unfolded run also has a keeper and a loop at 9–16 MiB each.
2. **A waiting `loom step` still holds about 150 MiB.**
   The one on the new build reached 145 MiB within 158 s and held 147 MiB at 214 s.
   Steps built with the bound held 149–168 MiB after 10 to 45 minutes, against 168–242 MiB for steps built before it.
   The bound took roughly 20–70 MiB off a waiting step, not the hundreds the goal of a few MB asked for.
   The step's heap does not fall back while it waits,
   so most of it is either live or not freed by the 30 s release, and not the object cache the bound empties.
   Asks for a decision: take a heap profile of a waiting `loom step` to find what it keeps live, and cut that.
3. **The dobby and the board pusher grow back to about 210–220 MiB within two minutes.**
   The dobby held 211–218 MiB within 143 s of its exec, against 264 MB before.
   Two board pushers on the new build reached 218–219 MiB within 96 and 104 s, against 299 MB before.
   Both read history and trees as they work, and these reads show what one round of that work costs.
   Asks for a decision: profile the dobby and the board pusher while they work, since their peak, not their idle floor, is what they hold.
4. **The idle release does free memory where the heap is not live.**
   One `gate test --wait --gate webster` fell from 248 MiB at 16 s to 45 MiB at 71 s,
   and one `gate run-detached` from 252 MiB at 36 s to 39 MiB at 91 s.
   A `gate test --gate card` holds 166–170 MiB while it waits on its detached run, at every age seen from 12 to 119 s.
   Asks for a decision: whether `gate test` waiting on a detached run should hold the release too, or drop what it loaded before it waits.
5. **Long-lived figures on the new build are not in this study.**
   No process that works and then waits had run `2cf93d863` for more than four minutes,
   so whether the dobby, the pushers or a waiting step on this build grow past these figures over hours is not measured.
   The older bound steps at 10 to 45 minutes stand in for that in part.
