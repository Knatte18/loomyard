# One-shot agent against LoomYard on three landed tasks

```yaml
date: 2026-12-03
commit: b7b1c294e
by: one-shot-comparison, darn writer on claude-sonnet-5-5
status: declined
outcome: >-
  declined; it proposed nothing to build.
  It takes up point 1 of [outside-review-2026-12-03](outside-review-2026-12-03.md)
  with three tasks of this repository against an agent with no review,
  where the review proposed 20 to 30 in another against one review,
  and [cherny-workflow-study](cherny-workflow-study.md) (`d9d6573c3`) cites its result.
```

Measured 2026-12-03.
Many Claude users work one-shot: one agent, one prompt, no review, no iteration and no mechanical gates.
This study sets that against what LoomYard landed for the same three tasks.

## Answer

- **LoomYard's result was ranked better by the blind review on all three tasks**, by one HIGH defect on the small task,
  two MEDIUM on the middle one, and "not by much" on the large one.
- **One-shot was as good on the existing tests of the small and middle tasks**: every touched package passed.
  On the large task each side broke one package.
- **The landed run's own tests all passed on the one-shot result only on the small task.**
  On the other two they did not compile against it,
  mostly because they name functions and fields the one-shot named otherwise.
- **One-shot cost 4.7 times less and finished 13.5 times sooner** over the three tasks:
  $11.65 and 31 minutes, against $54.62 and 418 minutes up to LoomYard's finished description, before landing.
  The gap grew with task size.

| | Small | Middle | Large |
|---|---|---|---|
| Hidden test functions passing on one-shot | 4 of 4 | 0 of 1 | 0 of 27 |
| Touched packages failing, one-shot / landed | 0 / 0 | 0 / 0 | 1 / 1 |
| Review defects B/H/M/L, one-shot | 0/1/1/1 | 0/0/4/4 | 1/2/4/2 |
| Review defects B/H/M/L, landed | 0/0/1/2 | 0/0/2/4 | 1/1/7/4 |
| Changed lines, one-shot / landed | 162 / 135 | 342 / 424 | 1567 / 3118 |
| Of which test lines, one-shot / landed | 62 / 29 | 109 / 117 | 521 / 1707 |
| Wall minutes, one-shot / LoomYard to description | 8.9 / 32.1 | 6.2 / 48.1 | 15.8 / 337.6 |
| USD, one-shot / LoomYard | 3.97 / 12.39 | 2.03 / 10.53 | 5.65 / 31.70 |

B/H/M/L is BLOCKING, HIGH, MEDIUM and LOW.

## The tasks and why they were picked

The pool was the 113 runs with a landing commit from 2026-11-20 on in `lym report landed`.
A run was a candidate when its landing diff changed non-test Go and added test lines.
Size is added plus deleted lines of the landing commit against its first parent.
Candidates were ordered by `sha256("one-shot-comparison:<full landing commit>")`,
and the first in each size class was taken, passing over a task whose text asks for a step a one-shot agent cannot take.

| Class | Task | Landing (parent) | Changed lines | Files | Recipe, profile |
|---|---|---|---|---|---|
| under 200 | `status-line-row-kind`: the status line records the row name as its kind | `65cc549bf` (`92472cf3f`) | 135 (+112 −23) | 46 | darn, solid |
| 200 to 800 | `finalize-tier2-no-cache`: a covering tier reuses a covered tier's test cache | `d20ff8e9b` (`fae477c70`) | 424 (+351 −73) | 6 | darn, light |
| over 800 | `area-creel-identity`: creel's socket move, peer check, area registry and hub directory | `12d67a1ed` (`d18cbab21`) | 3118 (+2822 −296) | 71 | darn, solid |

Two small tasks were passed over:
`gatecli-tests-memory-farm` (`e088819e9`), which asks for a change to the hub's config outside the repository,
and `farm-run-shell-locale` (`ff14cb361`), which asks for a run on a second machine.
A first draw covered only the runs with an index row, which start on 2026-12-02;
it was dropped for the wider pool after its picks had been seen.

## Method

- **One-shot.** One subagent per task, `claude-opus-5-5` at effort medium,
  the effort the machine's settings give that model.
  Its prompt was the task's board body at release, verbatim, plus the worktree path,
  how to run tests (`lym gate test` at tier 0 to 2, at most 15 calls)
  and an order to read no history beyond the checked-out commit and no other directory.
  Each worked in a plain `git worktree` at the landing's parent, with no follow-up.
  Its transcript showed no read of the landed result and none outside its worktree but its own saved tool output.
- **Packages.** `lym gate test --tier 2 --host local` over the packages either diff touches, on each result.
- **Hidden tests.** The landing's test files and test-support packages were copied over the one-shot result.
  Counted are the top-level test functions the landing added or changed; all of them pass on the landed result.
- **Blind review.** One fresh `claude-opus-5-5` subagent per task at effort high,
  given the task body and both diffs as X and Y, with 20 lines of context and no repository.
  The drawn order was: small X = one-shot, middle X = one-shot, large X = landed.
- **Spend.** LoomYard's is the sum of the run's session usage records:
  writer, review rounds, description, Finalize fixers and friction reflection.
  The one-shot's is its transcript's usage at the prices in `internal/shuttleengine/claudeengine/pricing.go`.
- **Measurement calls.** 10 test calls in all: three per task,
  and one more on the large task's one-shot result without `internal/reedcli`,
  whose compile error had stopped the first call before most packages ran.

The small task had two one-shot attempts.
The first could run no tests, since its worktree lacked a gate config, and only ran `go vet`.
A second, with the config in place, is the one measured everywhere here;
the first took 6.2 minutes and $3.47 and changed 151 lines (+127 −24) in 36 files, and was neither tested nor reviewed.

## Small task: `status-line-row-kind`

| | One-shot | LoomYard |
|---|---|---|
| Changed lines | 162 (+146 −16), 36 files | 135 (+112 −23), 46 files |
| Packages at tier 2 (16) | all pass; 12258 tests passed, 20 skipped | all pass; 12252 passed, 20 skipped |
| Hidden test functions | 4 of 4 pass (46 tests with subtests) | |
| Review defects B/H/M/L | 0/1/1/1 | 0/0/1/2 |

The packages: `burlerengine`, `frictionengine`, `gatefixer`, `landingshed`, `loomcli`, `loomshed`,
`mergeresolve`, `seatengine`, `shedadapters`, `sheddriver`, `shedrecipe`, `shuttlecli`, `shuttleengine`,
`shuttleengine/claudeengine`, `weaverengine` and `websterengine`.

The one-shot's HIGH defect: the merge-conflict session and the Friction-Reflect row record no row name,
so the task is met only in part there.
Its own closing report named both as left alone.
The reviewer found the one-shot's unit tests the better ones.
The landed result's defects were thin tests, an unrelated rewrite of a help text, and attach probes without the row name.

**Verdict.** As good on every test; worse by one HIGH in coverage of the spawn sites.

## Middle task: `finalize-tier2-no-cache`

| | One-shot | LoomYard |
|---|---|---|
| Changed lines | 342 (+285 −57), 5 files | 424 (+351 −73), 6 files |
| `gatecli`, `gateslot` at tier 2 | both pass; 1316 tests passed, 1 skipped | both pass; 1309 passed, 1 skipped |
| Hidden test functions | 0 of 1: `gatecli` does not compile with it | |
| Review defects B/H/M/L | 0/0/4/4 | 0/0/2/4 |

The hidden test, `TestRunInvocationsCoveredTierShares` (6 tests with subtests),
builds a `tierRun` with a `coveredTiers` field;
the one-shot named that field otherwise.
The figure says nothing about how the one-shot behaves under the test's cases.

Both took the same approach.
The one-shot's MEDIUM defects: a covered command must hold `{test_targets}`,
the covered part lacks the prebuilt `lym` variable,
covered tiers are read past the planner's accessor, and no test checks the environment the covered command gets.
The landed result's: the prebuilt `lym` variable reaches the covered part, and its test misses some exclusions.
Several of these are unconfirmed from the diffs alone.
The one-shot also reported that a run sent to the farm is not split.

**Verdict.** As good on existing tests; worse by two MEDIUM, "slightly".

## Large task: `area-creel-identity`

| | One-shot | LoomYard |
|---|---|---|
| Changed lines | 1567 (+1461 −106), 40 files | 3118 (+2822 −296), 71 files |
| Hidden test functions | 0 of 27 ran | |
| Review defects B/H/M/L | 1/2/4/2 | 1/1/7/4 |

| Package at tier 2 | One-shot | LoomYard |
|---|---|---|
| `cmd/lym` | pass | **fail**: the test-only-code guard flags `areaengine.Scope` |
| `reedcli` | **fail**: its test package no longer compiles | pass |
| `areaengine`, `battencli`, `beamcli`, `creelcli`, `creelengine`, `hubgeom`, `hubregistry` | pass | pass |
| `loomcli`, `lymtemp`, `machinecli`, `orchcli`, `slackcli` | pass | pass |
| `lymdirs`, `testkit/creelfake` | no tests | no tests |
| `testkit/prockit` | not in the result | no tests |

The one-shot changed the signature of `hubregistry.Record` and left the call in `internal/reedcli/retile_test.go`.
It had run the tier 2 tests of the packages it touched, with `cmd/lym` and a few others, but not `reedcli`.
The landed failure was fixed on the next day's landing `c00595e27`.

All 27 hidden test functions sit in packages that do not compile against the one-shot:
they use names such as `areaengine.SupervisorScope`, `hubregistry.Records`, `hubgeom.MakeCreelSocketDir`,
`lymtemp.MkdirPrivate` and `creelengine.Options.OtherArea`.
The three overlaid packages that compiled, `cmd/lym`, `testkit/creelfake` and `testkit/prockit`,
hold none of the 27 and passed.

Review, one-shot: BLOCKING, on a kernel without `SO_PEERPIDFD` (before Linux 6.5)
every creel verb but `deliver` and `confirm` is refused.
HIGH, `reedcli`'s retile still reads the machine record from its old location,
and `slackcli` still builds an area hub's geometry from its Bolt shortname file.
MEDIUM, `lym creel hubs` fails whole on one old entry, `docs/overview.md` is stale, and a refusal lacks a test.
Review, LoomYard: BLOCKING, test-only functions miss the guard's allowlist.
HIGH, no read-only shared lock inside an area.
MEDIUM, seven, among them one unreadable process failing every lookup across hubs and a spawn check that fails open.

Checked after the review: the two one-shot HIGH defects are in its code;
the landed BLOCKING one is the `cmd/lym` failure above,
which names `areaengine.Scope` and not the second function the reviewer listed.
The one-shot's BLOCKING one could not be run: the machine's kernel is 7.0.

**Verdict.** Worse, though the reviewer said not by much.
The one-shot broke an existing test package,
missed two readers the task's "every binary reads the record only there" covers,
and refuses working users on older kernels; LoomYard shipped a failing guard test.
Half the changed lines and a third of the test lines.

## Time and spend

| | Small | Middle | Large |
|---|---|---|---|
| One-shot wall minutes | 8.9 | 6.2 | 15.8 |
| One-shot test calls | 3 | 2 | 4 |
| LoomYard writer row, minutes | 12.3 | 17.9 | 183.0 |
| LoomYard start to description done | 32.1 | 48.1 | 337.6 |
| LoomYard start to landed | 630 | 60.1 | 367.5 |
| LoomYard review rounds | 2 | 1 | 3 |

The small task's run waited overnight in Finalize.

| Tokens and USD | Cache write | Cache read | Output | USD |
|---|---|---|---|---|
| One-shot, small | 200,467 | 7,525,778 | 42,984 | 3.97 |
| LoomYard, small | 1,325,640 | 18,605,021 | 179,494 | 12.39 |
| of which its writer | 184,106 | 5,825,162 | 39,391 | 2.87 |
| One-shot, middle | 117,369 | 2,438,229 | 29,991 | 2.03 |
| LoomYard, middle | 1,100,646 | 13,210,124 | 160,487 | 10.53 |
| of which its writer | 360,563 | 4,670,028 | 51,073 | 3.76 |
| One-shot, large | 257,399 | 7,662,418 | 103,105 | 5.65 |
| LoomYard, large | 3,570,895 | 45,045,513 | 505,615 | 31.70 |
| of which its writer and gate fixer | 1,139,865 | 15,487,018 | 177,161 | 11.08 |

Uncached input was under 1,000 tokens in every row.
The one-shot's cache writes were all at the one-hour rate;
at the five-minute rate, which LoomYard's writer rows are priced at, it comes to $3.37, $1.67 and $4.88.

The blind reviews, a cost of the study and of neither side, were $1.25, $0.77 and $4.98.

## Limits

- Three tasks, one measured one-shot attempt each, and one reviewer per task.
- The large task's reviewer spawned three helper agents to read slices of the larger diff,
  beyond the study's cap of one review agent per task; their spend is in that review's figure.
- The reviewer saw diffs and no repository, so some findings are unconfirmed, and its counts are one model's judgement.
- The hidden tests were written against the landed design.
  Where they do not compile, they measure agreement on names as much as behaviour.
- The board bodies are not a typical user's prompt:
  they were written inside LoomYard's process, with file and symbol names.
  The large task's body came from a design split,
  and its landed run also had a 15.8 kB decision record against the one-shot's 3.3 kB body.
- The one-shot ran inside a LoomYard session:
  it got the machine's and the writing session's agent instructions and shell guards,
  its only test route was `lym gate test`, and the repository it read holds `PATTERN.md`.
  A one-shot user without these may do worse or better.
- Wall times were taken on a shared machine under other runs' load, and include waits for test slots.
  LoomYard's spend leaves out the sessions that supervise a hub, which no run record holds.
- Today's gate config ran the tests at the older parent commits.
- No result was merged onto a moved parent, which a landing does.
