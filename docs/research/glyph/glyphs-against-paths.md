# Plans with glyphs against plans with plain paths

```yaml
date: 2026-12-27
commit: 968c8c38b
by: glyphs-against-paths-trial, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; one trial is left: the same glyph plans built with a larger and a smaller batch budget,
  to tell whether fewer batches are what made the build cheaper.
```

Ten landed Go tasks were planned and built twice from the commit before they landed:
once with glyphs in the plan, and once with file paths and names in prose.
Opus 5.6 wrote the plans and Sonnet 5.6 built them.
A glyph is quarry's name for a declaration, written `unit#member`.

## Answer

**The numbers do not show that glyphs give better plans or better code.
They show a cheaper build, which may come from how plans are cut into batches and not from the names.**

- **Plans: no difference in names.**
  No wrong name was found in any of the 20 final plans, and no glyph check stopped one.
  The plans left out about as many places the change needed: 15 with glyphs, 13 with paths.
- **Code: no difference.**
  Every arm passed its final tests.
  A blind judge would land the glyph result in 4 tasks, the paths result in 4 and either in 2.
  It found 6 MEDIUM and 39 LOW defects with glyphs, 7 MEDIUM and 37 LOW with paths, and nothing worse.
- **Cost of the plan: glyphs 6% dearer**, 23.57 against 22.18 USD; dearer in 6 tasks, cheaper in 4.
- **Cost of the build: glyphs 29% cheaper**, 13.61 against 19.28 USD; cheaper in 9 tasks, dearer in 1.
- **Cost in all: glyphs 10% cheaper**, 37.18 against 41.47 USD; cheaper in 6 tasks, dearer in 4.
  Task 10 alone makes up 1.77 of the 4.29 USD.
- **Why the build is cheaper is not settled.**
  Glyph plans were cut into 18 batches and paths plans into 28, and each batch is a new session that reads itself in.

**Recommendation: keep glyphs as they are.**
The last section says what that rests on.

## Per task

Each cell is glyphs / paths, with glyphs minus paths in brackets.
The build holds the implementer and every fixer session.
Cost is USD at list price. Minutes run from the first session's start to the last one's end.

| Task | Plan USD | Build USD | Total USD | Minutes | Batches |
|---|---|---|---|---|---|
| 01 | 2.12 / 1.84 (+0.28) | 1.03 / 1.29 (-0.26) | 3.15 / 3.13 (+0.02) | 18 / 17 (+1) | 1 / 3 |
| 02 | 2.87 / 2.31 (+0.57) | 1.93 / 2.42 (-0.49) | 4.81 / 4.73 (+0.08) | 21 / 21 (0) | 2 / 2 |
| 03 | 2.20 / 1.99 (+0.22) | 0.75 / 1.44 (-0.69) | 2.96 / 3.43 (-0.47) | 11 / 16 (-5) | 1 / 3 |
| 04 | 1.40 / 1.39 (0.00) | 0.93 / 1.08 (-0.15) | 2.33 / 2.47 (-0.14) | 26 / 26 (0) | 1 / 2 |
| 05 | 2.22 / 2.02 (+0.21) | 1.37 / 1.18 (+0.19) | 3.59 / 3.20 (+0.40) | 22 / 21 (+1) | 3 / 2 |
| 06 | 1.50 / 1.73 (-0.22) | 0.86 / 1.54 (-0.68) | 2.37 / 3.27 (-0.90) | 13 / 20 (-8) | 1 / 3 |
| 07 | 1.82 / 1.98 (-0.16) | 1.44 / 2.10 (-0.67) | 3.26 / 4.09 (-0.83) | 23 / 28 (-4) | 2 / 3 |
| 08 | 4.75 / 4.00 (+0.75) | 2.64 / 3.11 (-0.48) | 7.38 / 7.11 (+0.27) | 53 / 48 (+5) | 3 / 3 |
| 09 | 2.37 / 2.56 (-0.18) | 1.59 / 2.35 (-0.75) | 3.97 / 4.90 (-0.94) | 31 / 42 (-10) | 2 / 4 |
| 10 | 2.31 / 2.38 (-0.07) | 1.06 / 2.76 (-1.70) | 3.37 / 5.14 (-1.77) | 28 / 70 (-43) | 2 / 3 |
| Sum | 23.57 / 22.18 | 13.61 / 19.28 | 37.18 / 41.47 | 245 / 310 | 18 / 28 |

Minutes say little: most of the building time went to tests and to waiting for a free test slot.
In task 08 that was about 36 of 41 implementer minutes with glyphs and 32 of 39 with paths.

| Task | Needed places left out | Failed test runs | Judge would land | Sure | Judge's score of 40 | Defects, glyphs | Defects, paths |
|---|---|---|---|---|---|---|---|
| 01 | 2 / 2 | 4 / 2 | glyphs | 65% | 32 / 29 | 3 LOW | 2 MEDIUM, 4 LOW |
| 02 | 2 / 2 | 2 / 2 | paths | 60% | 31 / 33 | 1 MEDIUM, 4 LOW | 3 LOW |
| 03 | 1 / 1 | 2 / 2 | glyphs | 62% | 34 / 32 | 4 LOW | 1 MEDIUM, 4 LOW |
| 04 | 1 / 1 | 2 / 2 | glyphs | 68% | 32 / 30 | 2 LOW | 1 MEDIUM, 3 LOW |
| 05 | 0 / 1 | 2 / 2 | paths | 66% | 31 / 32 | 2 MEDIUM, 3 LOW | 4 LOW |
| 06 | 2 / 0 | 2 / 3 | paths | 68% | 34 / 36 | 4 LOW | 2 LOW |
| 07 | 2 / 0 | 4 / 3 | glyphs | 65% | 30 / 26 | 1 MEDIUM, 4 LOW | 2 MEDIUM, 2 LOW |
| 08 | 3 / 3 | 3 / 4 | either | 55% | 31 / 31 | 8 LOW | 6 LOW |
| 09 | 2 / 2 | 3 / 4 | either | 55% | 31 / 30 | 1 MEDIUM, 4 LOW | 1 MEDIUM, 4 LOW |
| 10 | 0 / 1 | 3 / 7 | paths | 60% | 31 / 32 | 1 MEDIUM, 3 LOW | 5 LOW |
| Sum | 15 / 13 | 27 / 31 | 4 / 4, 2 either | | 317 / 311 | 6 MEDIUM, 39 LOW | 7 MEDIUM, 37 LOW |

## Wrong names in the plans

- **In the final plans: none, in either arm.**
  Every existing function, type, method and test a plan places in a file or package was looked up at the base commit,
  and each `Create` was held against what exists there.
  What the plans say in prose about behaviour was only spot-checked.
  That turned up two wrong statements, both with paths: one on how long a test waits, one on a place that "needs nothing".
- **Stopped by the glyph checks: none.**
  18 of the 20 plans passed the plan gate the first time.
  The two others, one per arm, failed on `uses-later-target`, which is about the order of cards and runs in both arms.
- **Stopped before the plan was written: one known.**
  In task 04 the glyph writer guessed a method name, `lym quarry resolve` answered `not_found`,
  and the plan has the right one.
  A wrong guess in the paths arm leaves no such trace, so the arms cannot be compared here.

The tasks' own descriptions, which both arms got, mostly name the functions and files at fault.
That makes wrong names rarer than in work that starts from a bare idea.

## Callers and files left out

A left-out place counts when the landed change edited it and the judge or a failed test showed it was needed.
One place both arms missed in task 04 is counted from the landed change alone.

- No plan left out a caller of a changed function, so the caller check, which only the glyph arm has, found nothing.
- Both arms missed the same 9: eight stale comments or docs, and in task 09 a script that still starts the wrong binary,
  a MEDIUM defect in both.
- Glyphs alone missed 6: a comment in tasks 03 and 06, a help text in 06, a rule file in 09,
  and in 07 a test that then failed and a check that runs a second time, the second a MEDIUM defect.
- Paths alone missed 4: a rule file in tasks 03 and 05, the first a MEDIUM defect,
  a notice in 09 and a branch lookup in 10.

Glyphs in a plan did not lead its writer to more of the places that mention a function.
None of the judge's defects traces to a wrong name in either arm.

## Plan writer

| Task | Turns | Tool calls | Input tokens, millions | Output tokens, thousands | Minutes |
|---|---|---|---|---|---|
| 01 | 15 / 14 (+1) | 44 / 39 (+5) | 2.10 / 1.77 (+0.33) | 18.1 / 20.0 (-1.9) | 2.6 / 2.8 (-0.2) |
| 02 | 15 / 13 (+2) | 40 / 40 (0) | 2.82 / 1.98 (+0.83) | 31.8 / 22.7 (+9.0) | 4.5 / 3.3 (+1.2) |
| 03 | 14 / 13 (+1) | 48 / 47 (+1) | 2.10 / 1.71 (+0.39) | 21.2 / 21.9 (-0.7) | 3.0 / 3.2 (-0.2) |
| 04 | 15 / 13 (+2) | 33 / 28 (+5) | 1.42 / 1.28 (+0.13) | 17.5 / 16.3 (+1.2) | 2.5 / 2.3 (+0.2) |
| 05 | 16 / 16 (0) | 52 / 45 (+7) | 2.38 / 2.21 (+0.17) | 24.3 / 21.1 (+3.2) | 3.4 / 3.1 (+0.4) |
| 06 | 12 / 12 (0) | 37 / 32 (+5) | 1.20 / 1.36 (-0.15) | 19.9 / 23.2 (-3.3) | 2.8 / 3.3 (-0.6) |
| 07 | 15 / 14 (+1) | 39 / 44 (-5) | 1.83 / 1.82 (+0.01) | 20.9 / 23.1 (-2.3) | 3.0 / 3.3 (-0.3) |
| 08 | 18 / 18 (0) | 75 / 77 (-2) | 3.32 / 2.68 (+0.64) | 45.6 / 42.9 (+2.7) | 6.4 / 6.2 (+0.2) |
| 09 | 15 / 17 (-2) | 50 / 55 (-5) | 2.33 / 2.80 (-0.48) | 26.4 / 28.9 (-2.6) | 3.9 / 4.2 (-0.3) |
| 10 | 15 / 14 (+1) | 43 / 42 (+1) | 2.37 / 2.43 (-0.06) | 23.9 / 21.0 (+2.8) | 3.4 / 3.0 (+0.4) |
| Sum | 150 / 144 | 461 / 449 | 21.86 / 20.05 | 249.4 / 241.2 | 35.6 / 34.9 |

Input counts every token sent, cached ones included.
Each plan needed one round to pass the checks, bar 08 with glyphs and 07 with paths, which needed two.
Glyph writers called `lym quarry` two to five times each.
In task 09 the caller check waited 3 min 14 s for a free test slot before it could start;
that wait is not in the minutes above.

## Implementer

Sessions of the implementer alone; the last column counts the fixer sessions, which are not in the others.
"Looks" are reads and searches before a session's first edit, summed over the sessions.

| Task | Turns | Tool calls | Input, millions | Output, thousands | USD | Minutes | Looks | Fixers |
|---|---|---|---|---|---|---|---|---|
| 01 | 25 / 44 (-19) | 59 / 91 (-32) | 2.16 / 3.18 (-1.02) | 17.6 / 22.8 (-5.2) | 0.68 / 1.18 (-0.50) | 14.9 / 13.8 (+1.1) | 13 / 33 (-20) | 3 / 1 |
| 02 | 34 / 35 (-1) | 124 / 124 (0) | 3.68 / 4.63 (-0.95) | 55.6 / 57.9 (-2.3) | 1.63 / 1.91 (-0.28) | 15.8 / 17.7 (-1.9) | 39 / 36 (+3) | 2 / 2 |
| 03 | 14 / 39 (-25) | 67 / 96 (-29) | 1.17 / 2.99 (-1.82) | 15.8 / 22.5 (-6.8) | 0.55 / 1.20 (-0.65) | 7.5 / 12.2 (-4.8) | 25 / 30 (-5) | 2 / 2 |
| 04 | 18 / 29 (-11) | 70 / 82 (-12) | 1.62 / 2.15 (-0.52) | 20.2 / 24.2 (-4.1) | 0.65 / 0.87 (-0.22) | 23.4 / 22.7 (+0.7) | 17 / 29 (-12) | 2 / 2 |
| 05 | 46 / 32 (+14) | 116 / 86 (+30) | 2.88 / 2.61 (+0.27) | 29.8 / 23.1 (+6.7) | 1.13 / 0.98 (+0.16) | 15.7 / 16.9 (-1.1) | 45 / 26 (+19) | 2 / 2 |
| 06 | 17 / 42 (-25) | 57 / 107 (-50) | 1.51 / 2.91 (-1.40) | 17.1 / 26.7 (-9.6) | 0.60 / 1.19 (-0.59) | 9.1 / 15.4 (-6.3) | 14 / 34 (-20) | 2 / 3 |
| 07 | 35 / 42 (-7) | 82 / 132 (-50) | 2.42 / 3.85 (-1.44) | 20.0 / 34.2 (-14.2) | 0.85 / 1.58 (-0.74) | 17.5 / 22.7 (-5.2) | 25 / 37 (-12) | 4 / 4 |
| 08 | 52 / 53 (-1) | 197 / 211 (-14) | 5.10 / 6.43 (-1.33) | 54.1 / 69.2 (-15.1) | 1.97 / 2.44 (-0.47) | 41.4 / 39.2 (+2.1) | 61 / 49 (+12) | 4 / 4 |
| 09 | 41 / 58 (-17) | 115 / 145 (-30) | 3.70 / 4.21 (-0.50) | 30.4 / 34.2 (-3.8) | 1.22 / 1.59 (-0.37) | 23.3 / 35.0 (-11.8) | 19 / 39 (-20) | 3 / 4 |
| 10 | 32 / 61 (-29) | 85 / 129 (-44) | 2.24 / 5.77 (-3.53) | 19.5 / 31.4 (-11.9) | 0.83 / 1.67 (-0.84) | 23.5 / 53.1 (-29.6) | 25 / 28 (-3) | 2 / 5 |
| Sum | 314 / 435 | 972 / 1203 | 26.48 / 38.74 | 280.0 / 346.2 | 10.10 / 14.61 | 192.1 / 249.0 | 283 / 341 | 26 / 29 |

- **No implementer climbed** from Sonnet to a dearer model.
  One fixer session ran on Opus, in task 10 with paths, for 0.56 USD.
- **Per session, glyphs saved no looking.**
  The median session made 14 looks before its first edit with glyphs and 12 with paths.
  The smaller sum comes from fewer sessions.
- Nearly all failed test runs were the comment lint, in both arms alike.

## Why the build was cheaper

Two causes stand together, and this trial cannot part them.

- **Batches.**
  Weaver cuts a plan into batches by an estimate of how much each session will hold.
  `loadCard` in `internal/batcher/estimate.go` adds a file's whole length for a path, and no file for a Go glyph.
  So the same work looks smaller when it is named by glyphs, and fits into fewer sessions.
  Glyphs had fewer batches in 7 tasks, and the build was cheaper in all 7.
  They had more in task 05, the one task where the build was dearer.
  In tasks 03, 06 and 10 the paths plan also had one card more, so the estimate is not the whole of it.
- **The names themselves.**
  Tasks 02 and 08 had as many batches in both arms, and the build was still 0.49 and 0.48 USD cheaper with glyphs.
  Two tasks are too few to build on.

Task 10 shows how one slip can set a figure.
The paths plan asked for longer text in two places that have a size limit, and both limits failed late.
With a check that failed twice on other packages' tests, that made its build cost 2.76 against 1.06 USD.
The glyph plan had named the first limit, which has nothing to do with glyphs.

## Against the earlier studies

| Figure | Earlier | Here | Comparable? |
|---|---|---|---|
| Glyphs of existing members that resolve | 842 of 842, 2026-10-15 | no wrong name in 10 plans | Yes, and they agree |
| Names the checks stopped | 24 names judged in 40 runs, 19 rightly, evaluation, `git show 6cd11ad4d:docs/research/quarry/quarry-glyph-evaluation.md` | none in 10 runs | In part: most of those came from later rounds and reviews, which this trial left out |
| Looks before the first edit | 7 without and 6 with a pack of resolved glyphs, 2026-10-12; 8 to 8.5, then 4, in later layouts | 14 with glyphs and 12 with paths, per session | No: those implementers inherited a session that had read the code, these start with nothing read |
| Implementers' use of quarry | none in three of the audits with a pack; 3 commands in 16 runs in the evaluation | one of 18 glyph sessions, to move code | Yes, and they agree |
| Plan writer's cost | 15.42 USD per run on older models | 2.36 with glyphs, 2.22 with paths | No: other models, prices and tasks |

The audits asked whether resolved glyphs handed to implementers save reading, and found that they do not.
This trial asked about the plan, and finds the same for a single session:
a glyph in the plan does not make its reader look less.

## What ten tasks cannot tell

- **Quality.** A split of 4, 4 and 2 is what no difference looks like, and also what a small one looks like.
  The judge was between 55% and 68% sure, and a second judge could turn several verdicts.
- **Total cost.** 6 tasks against 4 is no evidence of a direction.
- **Build cost.** 9 tasks against 1 would come by chance about once in 50 times if there were no difference.
  It is one of several figures compared, which weakens that.
  It speaks for the glyph route as a whole, not for the names.
- **Rare errors.** With none in 10 plans per arm, a wrong name could still turn up in up to about one plan in four.
- **Other languages.** All tasks are Go, so nothing here holds for C#, Python, TypeScript or Rust.
- **Large tasks.** The landed changes had 205 to 588 changed Go lines.
- **The plan review.** It was off, so what a reviewer would have caught in either arm is unknown.

## Method

**Tasks.**
The pool was the 30 newest landings on `main` as of `968c8c38b` that changed 200 to 800 Go lines in more than one package.
They were ordered by `sha256("glyphs-against-paths:<full landing commit>")` and taken from the top.
One was passed over: `fb272cd4c`, which adds a `lym quarry` verb, since one arm was to use no quarry.

| Task | Landing | Base | What it does | Go lines | Packages |
|---|---|---|---|---|---|
| 01 | `4d84ab45d` | `2199c99bd` | makes a new hub known to the peer service on its first farm call | 255 | 6 |
| 02 | `9c90aafd9` | `2cddf7803` | runs the finalize gate locally when the farm is gone | 333 | 4 |
| 03 | `9453b2598` | `600b648a9` | sends mail to another machine at once | 212 | 5 |
| 04 | `a6d4b3b1f` | `361fe96d6` | confirms a startup gate only on the accepting option | 334 | 4 |
| 05 | `ddad345e4` | `7bb68e751` | hands back a merge conflict whose sides disagree | 369 | 3 |
| 06 | `48dd8c9e4` | `064a30a6f` | takes in a usage drop before the window resets | 224 | 4 |
| 07 | `3079619e5` | `bac3369a3` | halts darn's drift gate on values left for the parent | 329 | 8 |
| 08 | `b2308dc95` | `b0fedf40b` | sends farm runs the right lock file | 588 | 4 |
| 09 | `bfb49c4b0` | `f9f0439ef` | keeps an older lym from overwriting newer stencils | 205 | 7 |
| 10 | `c0dd11f8a` | `8bd8c2e43` | archives a cancelled branch before it is deleted | 206 | 5 |

**Arms.**
Both ran recipe `arras` with the task's stored decision record, less its review findings and rulings.
The plan was by `opus[medium]`.
The build was by Weaver on `weaver.ladder`, `sonnet[medium]` first and `opus[medium]` next.
Fixers started on Sonnet at the same effort.
`arras.plan.lenses` was empty and `arras.plan.max_bounces` 0, drift was off, and each run paused after Weave.
`beam.gate_host` was `local`, so all tests of the trial ran on one machine.
Both arms got one added decision: the base is HEAD, and no session reads a later commit or asks a question.
The paths arm got one more: plan with `language: none`, name files by path and members in prose, and run no `lym quarry`.

**What else `language: none` changes**, read in the code at `968c8c38b`:

- Plan checks that need no glyph are off too, because they ask for Go code in the plan:
  `doc-go-unlisted`, `test-tier-unstated`, `verify-package-missing`, `verify-nested-module`, `rename-leaves-test`
  and the seam-test findings.
- After a batch, nothing verifies that a `Create`, `Delete` or `Rename` was done,
  and a later card that names a member an earlier batch removed draws no finding.
- Batches are cut by another estimate, as told above.
- The list of files changed outside a card's targets is coarser, since a path covers its whole file.
- The prompts do not change: the paths writer reads all the glyph rules, and then the decision that overrides them.
  A prompt written for paths would be shorter and clearer, so the plan's cost with paths may be overstated.

**Counting.**
Turns, calls, tokens and prices come from the session transcripts,
at list prices per million tokens for input, five-minute and one-hour cache writes, cache reads and output:
Opus 5.6 at 4, 5, 8, 0.20 and 20, Sonnet 5.6 at 2, 2.50, 4, 0.10 and 10, and Fable 5.2 at 8, 10, 16, 0.20 and 40 USD.
Names and left-out places were checked by hand against the base commit.

**Tests.**
The final gate ran `tier1`, with vet, over the packages each arm changed, and the guard tests of `tier0` and `tier1`.
It passed in all 20 arms.
In task 10 with paths, one last commit that only shortens a markdown file came after `tier1`, and the guards ran on it.
The tmux tests and the tests against live models ran in no arm.

**Judge.**
One session of `claude-fable-5-2` at effort medium per task read the two diffs as A and B, the task,
and the landed change as one valid solution.
The order was drawn from a hash of the task's name, and the judge was not told what differed.
The diffs hold no plan, so nothing in them names the arm.
A won 5 of the 8 decided verdicts.

**Leaks.**
The research reports were taken off every base, and every transcript was searched for the landed commit, other worktrees,
the board and archived runs.
No session read the landed solution.
One session broke its arm's rule:
the last fixer of task 09 with paths ran `lym quarry move` twice, to split a file by line numbers.

**Load.**
At most two arms ran at once, always both arms of one task.
The machine has 12 threads. Load average over one minute, read once a minute while both arms of a task ran:

| Task | 01 | 02 | 03 | 04 | 05 | 06 | 07 | 08 | 09 | 10 |
|---|---|---|---|---|---|---|---|---|---|---|
| Median | 17 | 35 | 15 | 40 | 31 | 20 | 27 | 51 | 32 | 34 |
| Highest | 59 | 66 | 33 | 77 | 51 | 39 | 62 | 90 | 57 | 70 |

**Builds.**
Tasks 01 to 03 started on lym `3079619e5` and the rest ran on `1e505c34e`.
The change came during task 03, whose paths arm stopped for it once
and went on in a new batch attempt with no session lost.

**Spend.**
78.64 USD for the 20 arms and 24.31 USD for the ten judges, 102.95 USD in all.

## Recommendation

**Keep glyphs as they are**: in Go plans, with their checks, and nowhere new.

It rests on this:

- Nothing got worse with them. Plans were as right, the code was judged alike, and the whole run cost no more.
- Dropping them gains at most the plan's extra 0.14 USD per task,
  and loses the checks that a card's work was done and that a later card still finds its target.
  Neither had anything to stop here, but the evaluation found both at work in real runs.
- The build was cheaper in 9 of 10 tasks, whatever the cause.

It does not rest on better plans or better code: this trial shows neither.
So there is no case for spreading glyphs to more places either.

The next question worth its cost is about batches, not names.
If fewer, larger batches are what made the build cheaper, every plan could have that.
The test is one arm more on these tasks: the same glyph plans, built with a larger batch budget and with a smaller one.
