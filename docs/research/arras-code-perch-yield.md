# What the Code-Review perch finds on plan-reviewed arras runs and on darn runs

```yaml
date: 2026-12-10
commit: c096833ec
by: arras-code-perch-yield, darn writer on claude-opus-5-5
status: acted-on
outcome: >-
  the code-tests lens left the review-code fans (`492ad0530`), and every starting profile
  runs the Code-Review perch for one round (`324ef1cda`); the reviewer models are unchanged.
```

Can the Code-Review perch be dropped, or made cheaper, on arras runs whose plan was reviewed,
and how much of it pays on darn runs, which have no plan review?
This study reads the Code-Review rounds of 35 landed plan-reviewed runs and 40 landed darn runs of the same five weeks.
Every figure comes from archived run records; no run, trial or gate call was made.

## Answer

- **On plan-reviewed runs the perch finds defects that the plan review and the implementer's gates did not.**
  In 21 of 35 runs it raised at least one high- or medium-impact defect, and in 4 runs a high-impact one:
  a batch that lands a fixer change never let through, a teardown that spins forever, landings that halt for good.
  That is 1.46 high- or medium-impact defects per run, for $8.28 a run, 13% of the run's cost: $5.68 per such defect.
- **On darn runs it finds them at about the same rate and the same price, but it is half the run's cost.**
  22 of 40 runs had a high- or medium-impact defect, 4 a high one; 1.05 per run, $5.10 per defect.
  The perch costs $5.35 of a $10.82 mean darn run.
- **The code-tests lens found no defect in 209 findings.**
  Every one asked for a test, a stronger assertion or another test shape.
  Its findings are 38% of what the fixer fixed on plan-reviewed runs and 33% on darn runs.
- **The code-correctness lens finds most of the defects that matter**: 58 of the 93 high- or medium-impact defects.
  The code-scope lens finds few, but 9 of its 33 findings were high- or medium-impact defects, two of them high.
- **A second round found almost nothing.**
  Two plan-reviewed runs and eight darn runs had one; it found no new defect on a plan-reviewed run,
  and on darn runs one high-impact defect that round 1 had already raised and its fixer had deferred.
  It cost 5% of the plan-reviewed perch and 10% of the darn perch.
- **The reviewer's severity tracks impact.**
  Every defect at reviewer severity LOW or NIT but one was of low impact.

## Recommendation

**arras and tapestry, plan-reviewed: keep the perch, narrowed.**
Run one round, and drop the code-tests lens.
On these 35 runs that would have lost no defect and saved about $2.30 of the $8.28 a run, a little over a quarter:
$0.43 for later rounds, about $0.21 for the lens's fork and at most $1.69 of fixer work on its findings.
The reviewer already runs on Sonnet.

**darn: keep the perch, narrowed the same way.**
Run one round and drop the code-tests lens.
On these 40 runs that would have lost one high-impact defect, which round 1 had raised and its fixer deferred,
and saved about $1.43 of the $5.35 a run, again about a quarter:
$0.54 for later rounds, $0.17 for the fork and at most $0.72 of fixer work.
Keep the Opus reviewer until a matched comparison is run:
the Sonnet-reviewed darn runs here found fewer defects per run, at a similar price per defect,
but they are earlier runs under an older rubric, so the model cannot be told apart from the week.

Applied to the week of the 2026-12-02 spend study, where Code-Review reviewers and fixers cost about $2,260,
a quarter is roughly $570 a week.

Dropping the code-tests lens gives up its coverage requests, whose worth this study cannot measure:
they guard against later regressions, not against a defect in the diff at hand.
Findings that a test breaks a PATTERN rule, such as a hand-written stand-in, mostly come from elsewhere:
the other lenses and the reviewer itself raised 14 of the 17 BLOCKING test findings.

## Sample

| | Plan-reviewed | darn |
| --- | --- | --- |
| Runs | 35: 34 `tapestry`, 1 `arras`, all `solid` | 40: 30 `light`, 10 `solid` |
| Selection | every landed archive run of either recipe with a Plan-Burler-Review and a Code-Burler-Review row | 8 a week, evenly spaced by landing time, among landed runs with a Code-Burler-Review row |
| Landed | 2026-11-05 to 2026-12-06, ISO weeks 45 to 49 | the same weeks |
| Plan review | 2 rounds in 16 runs, 3 in 19; 17.7 plan findings a run | none |
| Code reviewer | `sonnet[medium]` in every round | `sonnet[medium]` in 17 rounds (weeks 45 and 46), `opus[medium]` in 30, `opus[high]` in 1 |
| Lenses | correctness, affected-set, tests and scope in 27 rounds; without scope in 8 | the four in 23 rounds; without scope in 17 |

A round 2 records no lens set: 2 rounds of plan-reviewed runs and 8 of darn runs.
The `arras` recipe holds only one landed plan-reviewed run in the archive;
the tapestry runs run the same rows as their Arras block.

## Cost and time

Dollars are the sessions' own usage records;
minutes are the code review phase of `lym report timing`, with sleep left out.

| | Plan-reviewed | darn |
| --- | --- | --- |
| Code perch, mean | $8.28 | $5.35 |
| Code perch, median | $5.22 | $3.62 |
| Whole run, mean | $62.64 | $10.82 |
| Code perch share of all dollars | 13.2% | 49.5% |
| Code perch minutes, quartiles | 15.8 / 20.3 / 37.6 | 8.6 / 15.3 / 30.4 |
| Run active hours, median | 4.69 | 0.73 |

One plan-reviewed run, `async-run-pusher`, sat 59 hours in the phase, so means of time are not given.

Code perch dollars by role over the sample:

| Group | Role | Model | Total | Per run |
| --- | --- | --- | --- | --- |
| Plan-reviewed | fixer | Sonnet 5.5 | $154.28 | $4.41 |
| Plan-reviewed | reviewer | Sonnet 5.5 | $120.79 | $3.45 |
| Plan-reviewed | bouncer seed, judge and verify | Sonnet 5.5 | $14.08 | $0.40 |
| darn | reviewer | Opus 5.5 | $101.82 | $2.55 |
| darn | reviewer | Sonnet 5.5 | $13.39 | $0.33 |
| darn | fixer | Sonnet 5.5 | $87.12 | $2.18 |
| darn | bouncer seed, judge and verify | Sonnet 5.5 | $11.45 | $0.29 |

The Codex assistant reviewer ran in some darn rounds and has no priced usage, so it is in no figure.

## What the rounds find

A finding is an entry of a round's consolidated review.
Gating means the bouncer's rule counts it: BLOCKING, or class `design` at MEDIUM.

| Group | Round | Findings | BLOCKING | MEDIUM | LOW | NIT | Gating | Per run | Fixed |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Plan-reviewed | 1 | 343 | 29 | 112 | 172 | 30 | 115 | 9.8 | 326 |
| Plan-reviewed | 2 | 6 | 6 | 0 | 0 | 0 | 6 | 0.2 | 5 |
| darn | 1 | 237 | 23 | 83 | 117 | 14 | 81 | 5.9 | 229 |
| darn | 2 | 8 | 3 | 2 | 3 | 0 | 5 | 0.2 | 7 |

The round 1 bouncer said `CONTINUE` in 27 plan-reviewed runs and 29 darn runs.
Most of those went on to the fix and the bouncer's verify, not to a second review.
In 2 plan-reviewed and 8 darn runs every gating finding of round 1 was a test finding.

## Real defects against test, docs, convention and scope

Each finding was put in one class from its own text, and each defect given an impact:

- **defect**: the shipped behaviour is wrong or misses what was asked.
  Wrong prompt or stencil text that agents act on counts.
  `high` is lost or corrupted records, a wrong landing, a run that hangs, a security hole or a fault every run meets;
  `medium` a wrong behaviour on a reachable path; `low` a rare edge or a barely visible effect.
- **test**: a request about tests only, where the behaviour is not shown to be wrong.
- **docs**: prose a person reads, such as docs, comments and help text.
- **convention**: structure or repository rules with no runtime effect.
- **scope**: more or less than asked, or a question of what to include.

| Group | Set | Findings | Defect | high | medium | low | Test | Docs | Convention | Scope |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Plan-reviewed | all | 349 | 111 | 6 | 45 | 60 | 159 | 36 | 26 | 17 |
| Plan-reviewed | gating | 121 | 44 | 6 | 36 | 2 | 59 | 2 | 12 | 4 |
| Plan-reviewed | round 2 | 6 | 0 | 0 | 0 | 0 | 3 | 1 | 1 | 1 |
| darn | all | 245 | 85 | 6 | 36 | 43 | 98 | 43 | 8 | 11 |
| darn | gating | 86 | 37 | 6 | 29 | 2 | 39 | 2 | 5 | 3 |
| darn | round 2 | 8 | 2 | 1 | 0 | 1 | 3 | 1 | 0 | 2 |

| | Plan-reviewed | darn |
| --- | --- | --- |
| Runs with a defect | 32 of 35 | 27 of 40 |
| Runs with a high- or medium-impact defect | 21 of 35 | 22 of 40 |
| Runs with a high-impact defect | 4 of 35 | 4 of 40 |
| High- or medium-impact defects per run | 1.46 | 1.05 |
| Code perch dollars per high- or medium-impact defect | $5.68 | $5.10 |

Defects by the reviewer's severity:

| Group | Severity | Defects | high | medium | low |
| --- | --- | --- | --- | --- | --- |
| Plan-reviewed | BLOCKING | 6 | 4 | 1 | 1 |
| Plan-reviewed | MEDIUM | 46 | 2 | 43 | 1 |
| Plan-reviewed | LOW | 55 | 0 | 1 | 54 |
| Plan-reviewed | NIT | 4 | 0 | 0 | 4 |
| darn | BLOCKING | 13 | 6 | 5 | 2 |
| darn | MEDIUM | 32 | 0 | 31 | 1 |
| darn | LOW | 37 | 0 | 0 | 37 |
| darn | NIT | 3 | 0 | 0 | 3 |

Of the 17 BLOCKING findings classed `test`, most name a breach of `PATTERN-test-stand-ins`,
often where a plan card asked for the stand-in the rule forbids;
the plan review had not caught the conflict.

### High- and medium-impact defects on plan-reviewed runs

Every one was in round 1.

| Run | Id | Severity | Impact | Origin | Fixer | Defect |
| --- | --- | --- | --- | --- | --- | --- |
| adopt-foreground | F1 | MEDIUM | medium | correctness | fixed | the way forward names only the failing subject and is refused |
| adopt-worker-record | F1 | MEDIUM | medium | correctness | fixed | a resume at reconcile clears earlier steps; the envelope under-reports |
| adopt-worker-record | F2 | MEDIUM | medium | correctness | fixed | the named way forward is refused by the same-subjects rule |
| async-run-pusher | F1 | MEDIUM | high | correctness | fixed | teardown spins forever when pushes are off |
| autonomy-core | F1 | MEDIUM | medium | correctness | fixed | forwarded strand posts carry no run tag and cannot be dropped |
| autonomy-core | F2 | MEDIUM | medium | reviewer | fixed | a dobby line loses its topic; stale notices are not superseded |
| autonomy-core | F3 | MEDIUM | medium | correctness | fixed | a failed first listing settles every forwarded question wrongly |
| autonomy-core | F4 | MEDIUM | medium | correctness | fixed | one failing message blocks the mailbox and the tick record |
| autonomy-core | F5 | MEDIUM | medium | reviewer | fixed | a stencil tells the orch a level the quote no longer carries |
| autonomy-core | F6 | MEDIUM | medium | affected-set | fixed differently | a kind fragment contradicts the operator and held frames |
| board-viewer-server | F1 | BLOCKING | medium | reviewer | fixed | the watch loop lacks the required one-second floor |
| board-viewer-server | F2 | MEDIUM | medium | correctness | fixed | the page busy-loops when `board.json` is absent |
| board-viewer-server | F3 | MEDIUM | medium | reviewer | fixed | a CRLF checkout breaks the CSP hashes and blocks the script |
| claude-accounts-per-worktree | F1 | MEDIUM | medium | correctness | fixed | a missing sessions directory reads as unreadable, and the switch ends the run |
| codex-standing-instructions | F1 | MEDIUM | medium | correctness | fixed | an unresolved work directory lists the wrong skills under a symlinked anchor |
| fabric-core-teardown | F2 | MEDIUM | medium | correctness | fixed | the transport error chain is lost, so a transient failure is classed hard |
| hardener-campaign | F1 | MEDIUM | medium | correctness | fixed | the archive is written outside the anchor on a non-root anchor hub |
| kde-window-placement-build | F5 | MEDIUM | medium | correctness | fixed | a stale worktree list deletes live place entries |
| kde-window-placement-build | F6 | MEDIUM | medium | correctness | fixed | an older child overwrites a newer window entry |
| kde-window-placement-build | F7 | MEDIUM | medium | correctness | fixed | a dead home desktop is never replaced |
| kde-window-placement-build | F8 | MEDIUM | medium | correctness | fixed differently | a relative directory makes the child work on the wrong hub |
| kde-window-placement-build | F9 | MEDIUM | medium | correctness | fixed differently | a checkout outside the hub gets a `_bolt` tree created |
| kde-window-placement-build | F10 | MEDIUM | medium | correctness | fixed | the window command in its own process group survives Ctrl-C |
| landing-queue-batch | F1 | BLOCKING | high | correctness | fixed | a batch lands a fixer change that was never let through |
| landing-queue-batch | F3 | MEDIUM | medium | correctness | fixed differently | a run is batchable while its own fixer works, so an old head may land |
| landing-queue-batch | F4 | MEDIUM | medium | reviewer | fixed | the backstop marks a rejoined entry landed with its work unlanded |
| landing-queue-batch | F5 | MEDIUM | medium | affected-set | fixed | the orch role file describes a removed flow that agents act on |
| landing-queue-batch | F10 | LOW | medium | reviewer | fixed | a pruned commit makes `ParentHolds` fail for every lock taker |
| launch-manifest-parity | F3 | MEDIUM | medium | correctness | fixed | Codex skips an omitted hook and the verdict misses the omission |
| orch-autonomy-mode | F1 | MEDIUM | medium | correctness | fixed | a re-entered review never sends its first ask and stalls |
| orch-autonomy-mode | F2 | MEDIUM | medium | scope | fixed | dobby notices lack the required autonomy line |
| push-retry-not-halt | F1 | BLOCKING | high | scope | fixed | a refused record outlives its settled landing, and landings halt |
| push-retry-not-halt | F2 | BLOCKING | high | correctness | fixed differently | a landing is dropped before reset; a failed reset is lost and the run later stuck |
| push-retry-not-halt | F3 | BLOCKING | high | correctness | fixed | the beam parent pusher is never restarted, so landings never settle |
| push-retry-not-halt | F5 | MEDIUM | medium | reviewer | fixed differently | a protected-branch refusal records a misleading retry |
| push-retry-not-halt | F6 | MEDIUM | medium | correctness | fixed | a rebased-away commit is still pushed to origin |
| push-retry-not-halt | F7 | MEDIUM | medium | correctness | fixed | a resume releases an earlier held records commit to origin early |
| push-retry-not-halt | F8 | MEDIUM | medium | affected-set | fixed | a hub lift pushes nothing the pause held back |
| push-retry-not-halt | F9 | MEDIUM | medium | scope | fixed | a Webster reset's records push writes no owed record |
| push-retry-not-halt | F10 | MEDIUM | medium | correctness | fixed | a diverged prime pulls as level, and Land deploys code missing origin commits |
| single-repo-fabric-mode | F2 | MEDIUM | medium | correctness | fixed differently | an anchor add does not move forked records |
| single-repo-namespace-layout | F1 | MEDIUM | medium | affected-set | fixed | a refusal names a delete command that cannot reach the ref |
| single-repo-namespace-layout | F2 | MEDIUM | medium | affected-set | fixed | a manual tag push writes into the code origin's tags |
| slack-machine-bridge-build | F2 | MEDIUM | medium | correctness | fixed | approve does not deliver a held message in the same pass |
| slack-relay | F1 | MEDIUM | medium | correctness | fixed | the stale-mail summary line is lost on the failure path |
| testmap-reach-triage-mutate | F1 | MEDIUM | medium | correctness | fixed | listed functions are overwritten, so a function brings a second turn |
| transition-push-takeover | F1 | MEDIUM | high | correctness | disputed | an owed code tip is not pushed when origin lacks the branch |
| transition-push-takeover | F2 | MEDIUM | medium | affected-set | fixed | `PushBeam` omits the takeover read, so a rejected push replays |
| transition-push-takeover | F3 | MEDIUM | medium | correctness | fixed | the recorded landing commit is off the branch after an archive reset |
| weaver-implementer | F1 | MEDIUM | medium | correctness | fixed | a failed strand stop turns a needs-parent stop into a batch stop |
| weaver-implementer | F2 | MEDIUM | medium | correctness | deferred | the reset check order refuses a live attempt with the wrong advice |

The high-impact defects on darn runs: a secret-recovery route that keeps the secret in the branch,
and a net diff that misses a secret added then deleted (`sensitive-path-commit-guard`);
a session that never fits even an empty window waits forever (`spawn-fits-window`);
a guard that refuses the real sandbox hub through a symlink,
found by the Codex assistant (`harden-sandbox-fabric-verbs`);
and a review pair's records branch named after the author's and pushed to origin (`pr-review-pair-verb`),
raised in round 1, deferred, raised again and fixed in round 2.

## Lenses

The origin is the lens a finding came from;
`reviewer` is the review session's own reading and `assistant` the Codex reviewer.
A finding two lenses raised appears once, under the origin the review kept,
so dropping a lens loses at most what this table credits to it.

| Group | Origin | Findings | Defects | High or medium | High | Test | Docs | Convention | Scope |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Plan-reviewed | code-tests | 130 | 0 | 0 | 0 | 130 | 0 | 0 | 0 |
| Plan-reviewed | code-correctness | 88 | 84 | 35 | 5 | 0 | 4 | 0 | 0 |
| Plan-reviewed | code-affected-set | 53 | 8 | 6 | 0 | 2 | 27 | 13 | 3 |
| Plan-reviewed | reviewer | 51 | 13 | 7 | 0 | 22 | 3 | 12 | 1 |
| Plan-reviewed | code-scope | 21 | 6 | 3 | 1 | 2 | 1 | 0 | 12 |
| Plan-reviewed | round 2, no origin | 6 | 0 | 0 | 0 | 3 | 1 | 1 | 1 |
| darn | code-tests | 79 | 0 | 0 | 0 | 78 | 0 | 1 | 0 |
| darn | code-correctness | 64 | 54 | 23 | 3 | 8 | 2 | 0 | 0 |
| darn | code-affected-set | 45 | 9 | 5 | 0 | 2 | 30 | 4 | 0 |
| darn | reviewer | 27 | 9 | 5 | 0 | 4 | 9 | 1 | 4 |
| darn | assistant | 13 | 6 | 2 | 1 | 4 | 1 | 2 | 0 |
| darn | code-scope | 12 | 6 | 6 | 1 | 0 | 0 | 0 | 6 |
| darn | round 2, no origin | 5 | 1 | 1 | 1 | 2 | 1 | 0 | 1 |

- **code-correctness** is the perch's core;
  in 14 plan-reviewed and 7 darn runs it alone found every high- or medium-impact defect.
- **code-affected-set** finds most of the stale docs, 57 of 79,
  and 11 high- or medium-impact defects, mostly stencil or role text agents act on.
- **code-scope** is small and sharp: half of its darn findings were high- or medium-impact defects.
- **code-tests** raised 130 plan-reviewed and 79 darn findings, 1 and 3 of them BLOCKING, and no defect.

## What a narrower perch would have lost

The fixer saving assumes fixer dollars split evenly over the findings it fixed, so it is an upper bound.
The forks take about a quarter of the review's fresh tokens, shared over the lenses:
about $0.21 a lens and run on plan-reviewed runs, and $0.17 on darn runs.

| Narrower perch | Plan-reviewed: lost | Plan-reviewed: saved per run | darn: lost | darn: saved per run |
| --- | --- | --- | --- | --- |
| One round | no defect; 6 test, docs, convention and scope findings | $0.43, 5.2% | 1 high defect round 1 had raised and deferred, 1 low | $0.54, 10.2% |
| No code-tests lens | no defect; 127 fixed test findings | $0.21 fork, up to $1.69 fixer | no defect; 78 fixed test findings | $0.17 fork, up to $0.72 fixer |
| Fixer leaves LOW and NIT | 58 low and 1 medium defect, and the LOW docs fixes | up to $2.58 fixer | 40 low defects, and the LOW docs fixes | up to $1.19 fixer |
| No code-affected-set lens | 8 defects, 6 of them high or medium; 27 docs fixes | about $0.21 | 9 defects, 5 high or medium; 30 docs fixes | about $0.17 |
| No code-scope lens | 6 defects, 3 high or medium, 1 high | about $0.21 | 6 defects, all high or medium, 1 high | about $0.17 |
| No perch | 111 defects, 51 high or medium, 6 high | $8.28 | 85 defects, 42 high or medium, 6 high | $5.35 |

A cheaper reviewer model has no clean test in these records.
The plan-reviewed perch already reviews on Sonnet.
On darn runs:

| Round 1 reviewer | Runs | Weeks | Findings per run | High or medium per run | Code perch, mean | Per high- or medium-impact defect |
| --- | --- | --- | --- | --- | --- | --- |
| Sonnet | 15 | 45 and 46 | 3.9 | 0.53 | $2.17 | $4.07 |
| Opus | 25 | 46 to 49 | 7.5 | 1.36 | $7.26 | $5.34 |

The Opus runs are later, larger and under a newer rubric, so this does not price the model alone.
A replay of the Opus-reviewed rounds on Sonnet over the same diffs would.

## Method

- Runs: every archive tag of the records repository, read with `git show` on `refs/tags/archive/<slug>/<sha>`:
  `_lym/usage/run.json` for recipe and profile, `_lym/shed/<slug>/status.json` for the rows,
  `_lym/usage/session-*.json` for each session's row, role, model and dollars,
  and `_lym/reviews/{plan,code}/round-<n>-*` for the rounds.
  A slug's run is its latest tag whose Finalize row is done.
- Findings: the frontmatter of each `round-<n>-review.md`, with its severity, class, origin and summary,
  and the matching section of its body.
  A fixer report's frontmatter gives the disposition; an older report without one counts a finding it names as fixed,
  unless it names it under Disputed or Deferred.
- Classes: Claude Sonnet 5.5 classed each finding from its summary, issue and proposed fix, without opening the code.
  The class says what the finding claims, not whether the claim was true;
  the fixers fixed 95% of the findings, as raised or differently.
- Time: `lym report timing --since 2026-11-01`, code review phase and active seconds per run.
- `lym report cost --since 2026-11-01` gives a mean `arras solid` run, tapestry runs included, of $59.85 over 34 runs,
  against this sample's $62.64.

## Limits

- The study counts what the perch raised before landing, not what escaped it;
  [review-catch-count](review-catch-count.md) traces later bug fixes to landed lines.
- A defect the perch found would not all have shipped had it not run:
  some would have failed a later Finalize gate, and the gate fixer might have cleared it.
- The darn sample is 8 runs a week, not every run; the plan-reviewed sample is every qualifying run.
- The Codex assistant's cost is unknown, as `codexengine` prices no usage.
