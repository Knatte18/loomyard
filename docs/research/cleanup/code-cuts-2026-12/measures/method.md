# How a code cut is measured, and the baseline

```yaml
date: 2026-12-27
commit: 30636220d
by: cuts-measure-baseline, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

Every cut in `code-cuts` must show a measured effect.
This report settles how that is measured, and gives the figures every cut starts from.

## Answer

- **A cut costs two whole gate runs**, one before and one after, and about two minutes of timed commands.
  A void or doubtful run may be repeated, up to four gate runs in all.
- **Proof that behaviour stayed:** the names of the tests that ran, compared before and after.
  Six runs of one commit gave the same list of names every time.
- **Figures a small cut can move:** tests run, process starts, git calls and the size of the `lym` binary.
  Load on the machine hardly moves them.
- **Figures that only show a large effect:** CPU time of the gate, from 10 %; CPU time of a command, from 10 to 30 %;
  peak memory of a command, from 5 %.
- **Dropped:** wall time, of the gate and of commands.
  The same commit took from 70 to 113 seconds in the gate.
- Most cuts are too small to move a time at all, so expect many rows to rest on tests, binary size or another reason.

## What is measured, and what counts as an effect

A difference below the limit is written down but is no effect.

| Figure | Spread between equal runs | Smallest effect |
|---|---|---|
| Names of the tests that ran | none in six runs | any name |
| Tests run | none in six runs | 1 |
| Processes the tests start | 54,009 and 54,019 | 100 |
| Git calls the tests make | 51,825 and 51,831 | 100 |
| Gate CPU seconds | 765.6 to 803.0, 4.9 % | 10 % |
| Gate wall seconds | 70.3 to 113.1, 61 % | none: context only |
| Size of the `lym` binary | none: two builds were byte for byte the same | 100 KB |
| Processes a command starts | not repeated | 1 |
| Command CPU, `quarry toc` | 4.6 % | 10 % |
| Command CPU, the other commands | 18 to 27 % | 30 % |
| Command peak memory, all but `fabric status` | 2.0 to 3.6 % | 5 % |
| Command wall time | 24 to 116 % | none: context only |

- The spread of a command is what chance alone does to the comparison:
  2,000 times, two sets of 15 runs were drawn from the 29 runs of one build, and their medians compared.
  99 of 100 pairs differed by less than the figure given.
- Processes and git calls were read after two of the six gate runs only.
  Their limit is set about ten times wider than the difference seen.
- `fabric status` has no memory limit: a few of its runs peak a quarter above the rest.
- Minor page faults were tried as a figure for commands, and dropped.
  Those of `board list` moved by 44 % and those of `fabric status` by 32 %,
  and for the other commands peak memory shows the same with one figure less.
- Seconds the tests sleep were dropped too: 58 and 73 in two equal runs.
- Lines removed are no figure here: the project sets no target for them.

## Measuring a cut

### The two sides

- **Before** is the commit the cut's branch starts from, `git merge-base HEAD code-cuts`.
- **After** is the cut's last commit that changes code.
- Measure the before side first, while HEAD still is that commit.
  Then no other checkout is needed.
- When the beam was merged into the cut's branch later, the before side is the beam's commit that came in,
  or the other cuts' effects count as this one's.
  Ask the parent for a separate worktree at that commit, and never detach HEAD in the cut's own.

### The gate

Run this once on each side, in the foreground, with a clean tree and nothing changed until it ends:

```sh
lym gate test --gate adopt --no-carry --host farm
```

- It runs `tier2` over the whole tree, which covers `tier0` and `tier1`.
  `lym gate test --upto 2 --all` has the same tiers but is refused to a run's agent.
- The summary line must read `tier2 all host farm:septim`, with no `farm-throttled` mark.
  Any other line is no figure: repeat the run once, and tell the parent if it differs again.
- Repeat a side once more only when gate CPU differs by 10 % or more.
  The effect holds when both runs of a side lie on the same side of the limit.
- `--gate adopt` leaves out the tests marked for other gate keys, such as the whole-repository guards.
  The first lines of the output name them.
  The landing's own `finalize` gate runs those marked for it, so a cut that breaks one does not land.

Read the figures with:

```sh
lym gate report --slug <slug> > .scratch/report.json
jq -c '.calls[]' .scratch/report.json
jq -c '.tier_runs[] | {start, host, wall_seconds, cpu_seconds}' .scratch/report.json
jq -c '[.package_costs[] | select(.tier == 2 and .latest) | .latest]
  | {processes: map(.processes) | add, git_calls: map(.git_calls) | add}' .scratch/report.json
```

`package_costs` holds only the newest run of each package, so read it right after each gate run, before the next.

### The names of the tests

No verb reports the names, so they come from the `.log` file the summary line names.
It names passing and skipped tests too.

```sh
names() { grep -aE '^ *--- (PASS|SKIP|FAIL): ' "$1" | awk '{print $3}' | LC_ALL=C sort; }
names <before.log> > .scratch/before.txt
names <after.log> > .scratch/after.txt
LC_ALL=C comm -23 .scratch/before.txt .scratch/after.txt   # tests that are gone
LC_ALL=C comm -13 .scratch/before.txt .scratch/after.txt   # tests that are new
```

The cut holds when the gate is green and each name that is gone has a stated reason:
it tested only removed code, or a named test covers it now.

- A renamed test shows as one gone and one new; pair them in the reason.
- The list gives no package, since the log mixes the output of packages that run at the same time.
  141 names stand in it more than once, so the comparison counts how often a name occurs.
- The list is a little longer than the count `calls` gives, 40,386 against 40,352 in the baseline.
  Compare list with list and count with count.

### The commands

Both builds come from `./deploy-dev`, which writes to the git-ignored `.dev-bin` of the worktree and nowhere else.
A build made this way leaves the config, stencils and specs of the hub alone.

```sh
./deploy-dev && mv .dev-bin/lym .dev-bin/lym-before   # on the before commit
./deploy-dev && stat -c '%n %s' .dev-bin/*            # on the after commit
```

Then run both builds in turn, in the same few minutes and from the same worktree, so that load and data are alike:

```sh
bash .scratch/measure.sh 1 15 1 "$PWD/.dev-bin/lym-before" "$PWD/.dev-bin/lym" > .scratch/commands.tsv
```

`measure.sh` is this script:

```bash
#!/usr/bin/env bash
# Usage: measure.sh <first round> <last round> <trace: 0 or 1> <build>...
# A timed run prints: build, command, round, exit code, wall s, user s, system s, peak KB, minor faults, 1-minute load.
# A traced run prints: build, command, "trace", exit code, processes started.
set -u
first=$1 last=$2 trace=$3
shift 3
commands=("version" "--help" "board list" "config gate --resolved" "quarry toc internal/gatecli" "loom peers" "loom lint-limits" "fabric status")

sandbox() {
  env -u LYM_STRAND_NAME -u LYM_TRACE_ID bwrap --ro-bind / / --overlay-src "$HOME" --tmp-overlay "$HOME" \
    --dev /dev --proc /proc --tmpfs /tmp --tmpfs /run/user \
    --unshare-pid --unshare-net --die-with-parent --chdir "$PWD" "$@"
}

for ((round = first; round <= last; round++)); do
  for command in "${commands[@]}"; do
    for build in "$@"; do
      read -r load _ </proc/loadavg
      line=$(sandbox bash -c 'TIMEFORMAT="%3R %3U %3S"
        build=$1; shift
        time /usr/bin/time -o /tmp/t -f "%M %R" "$build" "$@" >/dev/null 2>/dev/null
        code=$?
        echo "$code $(tail -1 /tmp/t)"' _ "$build" $command 2>&1 | tr '\n' ' ')
      read -r wall user system code peak faults <<<"$line"
      printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$build" "$command" "$round" "$code" "$wall" "$user" "$system" "$peak" "$faults" "$load"
    done
  done
done

if [ "$trace" = 1 ]; then
  for command in "${commands[@]}"; do
    for build in "$@"; do
      line=$(sandbox bash -c 'strace -f -qq -e trace=execve -e signal=none -o /tmp/s "$@" >/dev/null 2>/dev/null
        echo "$? $(grep -c "= 0$" /tmp/s)"' _ "$build" $command)
      read -r code starts <<<"$line"
      printf '%s\t%s\ttrace\t%s\t%s\n' "$build" "$command" "$code" "$starts"
    done
  done
fi
```

- Each command sees the real hub, but everything it writes under the home directory goes to memory and is thrown away.
  It has no network, no sight of the user's sockets and no process that outlives it.
- Every exit code must be 0.
- Compare the medians of the 15 runs, CPU being user plus system seconds.
- Leave out a command the cut removes or changes the output of, and say so.

### What needs no new run

- **The before gate run**, when a gate run by this method exists for the same tree:
  the after side of another cut, or the baseline below.
  Compare `git rev-parse <commit>^{tree}`, and name the call it comes from.
- **The baseline** also serves when `git diff --stat 62e2bcac8 <start commit>` names only reports
  under `docs/research`.
- The gate runs a cut's run makes anyway are no figures: they cover only the changed packages.
  The `finalize` gate runs other tests than `adopt`, so its counts do not compare with these either.

## What a cut records

Each cut writes `docs/research/cleanup/code-cuts-2026-12/measures/<slug>.md` in this form:

````markdown
# Measured: <what was cut>

```yaml
date: <YYYY-MM-DD>
commit: <the main commit the beam holds, from git merge-base main code-cuts>
by: <slug>, <role and model>
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:<slug> | <commit>, <commit> | <n> → <n> | <n> → <n> | <n> → <n> | <s> → <s> | <s> → <s> | <n> → <n> | <largest change> | <largest change> | <changes> | <lowest to highest> | <text> |

## Tests that are gone

<each name, with the reason nothing needs it, or "none">

## Spread

<the lowest and highest of each figure that was measured more than once, and the gate call ids>
````

- The three command cells name the command with the largest change and its before and after,
  such as `loom peers 1.02 → 0.70 s`, or say `none over the limit`.
- The last cell says which figures passed their limit.
  When none did, it gives the other reason, such as two copies of one rule becoming one.
- Give 1 KB as 1,024 bytes, and the load as the 1-minute average on the machine that starts the runs.

This prints the rows of all cuts, ready to stand under one header:

```sh
grep -h '^| cut:[a-z]' docs/research/cleanup/code-cuts-2026-12/measures/*.md
```

## The baseline

Measured at `62e2bcac8` on 2026-12-27 between 22:29 and 22:44 CET, with six gate runs.
That commit is the `main` commit in the preamble plus reports, so its code is that of `main`.

- **Machines:** commands ran on Neve, a laptop with 12 CPU threads and 30 GB of memory.
  The gate ran on Septim, the farm machine, but for the tests it lacks a program for, which ran on Neve.
- **Load:** other runs used both machines the whole time.
  The load column is Neve's 1-minute average.
  No load was read on Septim.

### Gate

| Run | Start | Wall s | CPU s | Tests | Load on Neve at the start |
|---|---|---|---|---|---|
| 1 | 22:32:24 | 70.3 | 766.4 | 40,352 | 16.5 |
| 2 | 22:34:00 | 80.2 | 767.3 | 40,352 | 19.7 |
| 3 | 22:35:43 | 88.7 | 765.6 | 40,352 | 20.8 |
| 4 | 22:37:31 | 99.1 | 787.3 | 40,352 | 22.6 |
| 5 | 22:39:44 | 90.2 | 768.6 | 40,352 | 39.9 |
| 6 | 22:41:46 | 113.1 | 803.0 | 40,352 | 27.4 |

- Each run passed 40,294 tests and skipped 58, and failed none.
- Tests count subtests; 5,278 of the names are top-level tests.
- The median CPU time is 768.0 seconds.
- After run 5 the packages had started 54,019 processes and made 51,825 git calls, and after run 6 54,009 and 51,831.

### Commands

29 timed runs and one traced run of each, with the load between 16.5 and 24.7.
Each cell is the median, with the lowest and highest in parentheses.
The binary is 105,884,776 bytes, 103,403 KB.

| Command | CPU s | Peak memory MB | Wall s | Processes |
|---|---|---|---|---|
| `version` | 0.041 (0.030–0.053) | 44 (43–48) | 0.04 (0.02–0.10) | 1 |
| `--help` | 0.039 (0.029–0.053) | 44 (42–45) | 0.04 (0.02–0.08) | 1 |
| `board list` | 1.08 (0.71–1.21) | 53 (51–55) | 1.07 (0.57–1.41) | 1 |
| `config gate --resolved` | 0.063 (0.045–0.086) | 47 (45–49) | 0.06 (0.03–0.13) | 1 |
| `quarry toc internal/gatecli` | 0.93 (0.85–0.99) | 82 (75–88) | 0.27 (0.14–0.43) | 1 |
| `loom peers` | 1.02 (0.74–1.13) | 106 (103–111) | 1.02 (0.69–1.29) | 2 |
| `loom lint-limits` | 0.93 (0.63–1.09) | 208 (202–214) | 0.86 (0.48–1.13) | 6 |
| `fabric status` | 0.65 (0.45–0.90) | 144 (143–181) | 0.67 (0.42–1.00) | 1 |

Processes count `lym` itself.
`board list`, `loom peers` and `fabric status` read the live hub,
so their figures move with what is on the board and in flight.
Compare them only between builds that ran in turn, never with this table.

## The last comparison

After all the cuts, three landed tasks run twice on each version, twelve runs in all.
None of them has run here.

### The versions

- **New** is the head of `code-cuts` when the last cut has landed.
- **Old** is `git merge-base main code-cuts` at that time.
  The beam takes `main` in as a true merge, so this commit holds all that `main` brought in and none of the cuts.

### The tasks

They were picked before any cut, by this rule:

1. The pool is the runs in `lym report landed` that landed on `main` from 2026-12-13 up to `30636220d`.
2. A run is a candidate when its landing changed Go code outside tests and added lines to a Go test.
3. Its size is the added plus deleted lines of the landing: under 200, 200 to 800, or over 800.
   That gave 114, 192 and 165 candidates.
4. Candidates are ordered by `sha256("cuts-measure-baseline:<full landing commit>")`, and the first of each size is taken.
5. A task whose text asks for a step a run in a test hub cannot take is passed over.
   None of the three was.

| Size | Task | Start commit | Landing | Changed lines |
|---|---|---|---|---|
| Small | `darn-live-session-read-dead` | `cef0d227a` | `29fe13af8` | 90 |
| Middle | `tent-policy-lag-claude-notice` | `afbe0439b` | `989001895` | 413 |
| Large | `sandbox-verb-host` | `8c88345d9` | `f42e5fb54` | 1,990 |

The middle task tells its run to ask another hub if the fix needs a change there; its landing needed none.
A run that asks is counted as a stop.

### Driving each version without a deploy

A session's shell puts the directory of the `lym` that started it first in its `PATH`,
so a hub started by a build in `.dev-bin` runs on that build.

1. The beam's orch makes one worktree at the old commit and one at the new, and runs `./deploy-dev` in each.
2. Each run gets a hub of its own, made with that version's `.dev-bin/lym fabric clone`
   from two bare repositories on this machine:
   one whose `main` is the task's start commit and which holds nothing later, and an empty one for the records.
   Nothing reaches GitHub.
3. Before step 2, the hub's orch or the operator adds the shortnames of those hubs to `creel.sandbox_hubs`,
   from the hub's `loomyard` worktree.
   A `./deploy-dev` build starts work only in hubs on that list:

   ```sh
   lym config creel --set 'sandbox_hubs=[sand, mono, <the new shortnames>]' --why 'compare lym before and after the code cuts'
   ```

   A run's agent is refused this write.
4. Every hub gets the same `gate` config, profiles and models as this hub has that day, with `gate.farm.enabled` false,
   so that both versions test on the same machine.
5. The task is filed with the body of its own decision record and run with the `darn` recipe
   and the profile that is the default for it, `light` today.
6. The runs go one at a time, and the order turns:
   small old, small new, middle new, middle old, large old, large new, and then the same list with old and new swapped.
7. In the first run of each version, check in the pane that `lym version` says `"channel":"dev"`,
   and that the `lym gate test` of the run's driver is that build too.
   An earlier trial, [snake-goal-trial](../../../snake-goal-trial.md), saw a driver's gate run the installed `lym`;
   that is since fixed.

No step here needs the operator alone.
`darn` runs with the `light` profile cost $6.86 on average over the week before this report, in 2.3 hours,
and the large task will cost more.
These steps are read from the code and the docs; none of them has been tried as a whole.

### What is compared

- **Time and cost:** `lym report timing` and `lym report cost` in each hub, with the new build for both versions,
  so that one price table and one way of counting serve both.
  `report cost` gives no mean below `report.cost_min_runs` runs, so take each run's cost from the split by role.
- **Stops:** each time a run waited for someone, from `lym report timing`, with its cause.
- **The result:** whether the run landed, and whether the start commit's own tests still pass.

### What twelve runs can show

This rests on an assumption: that equal runs of one task differ by about 25 % in cost and time.
No study here has measured it, so work it out from the pairs of equal runs before reading any difference.

- With 25 %, an average difference between the versions of about 35 % is the smallest that stands out from chance.
  A cut of code that keeps behaviour is not expected to come near that.
- The comparison can show that the new version is not broken and not far slower or dearer.
- It cannot show a gain of 10 or 20 %, prove that the versions are equal,
  or tell a difference for one size of task from chance.
- Stops are too rare to compare as numbers. Read the cause of each instead.

## Limits

- One machine and one farm machine, on one evening, under heavy load from other runs.
- A quiet machine would give narrower spreads.
  The limits stand as they are all the same, since the cuts will be measured under load too.
- The script ran here with one build.
  Its loop over two builds in turn has not run yet, so check the first cut's output for rows of both.
- The limits for commands come from drawing sets out of one series of runs, not from two builds of different commits.
