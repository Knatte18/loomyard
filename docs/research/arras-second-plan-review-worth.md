# What a second Plan-Review round catches on arras runs, and what it costs

```yaml
date: 2026-12-15
commit: 3f71fd290
by: arras-second-plan-review-worth, darn writer on claude-opus-5-5
status: acted-on
outcome: >-
  parts filed from a Sketch run light, and only an arras part whose change crosses a trust or process boundary
  (tenting, the broker, release, the farm) keeps solid, the second Plan-Review round it buys.
```

Does the second Plan-Review round that the `solid` profile gives an `arras` run pay for itself?
`light` allows the plan perch one round (`max_bounces` 1, hard cap 2) and `solid` two (`max_bounces` 2, hard cap 3);
the Code-Review perch is the same in both.
The expectation tested here is that the second round costs more than it catches,
since the plan writer's lens forks already cross-check its work, and the gates catch what the code gets wrong.
Every figure comes from archived run records and `lym report cost`; no run, trial or gate call was made.

## Answer

- **The second round changed the build in ways no later step was sure to catch, in 6 of 10 runs.**
  Of its 30 findings, 14 were behaviour defects that no gate test and no routine Code-Review check would have stopped.
  8 of the 14 were high-impact: a fetched release installed without its digest checked,
  a probe of an unaccepted binary committing to the hub's board,
  tent-writable files that let a tent pick what the host pushes or writes through,
  a brokered start that acts on another machine's run, and gate calls that hang on a farm of another build.
- **A gate would have caught 5 findings, and Code-Review the kind of 10 more; 1 changed nothing.**
  The gate-caught ones break a guard test or hang a test.
  The Code-Review ones break a repository rule its reviewers raise routinely,
  or the round's fix did not hold and Code-Review raised the same defect again.
- **It costs $5.27 and 15 minutes a run, 10.6% of the run's dollars.**
  That is $3.76 per defect no later step was sure to catch, and $6.58 per high-impact one.
- **The round seldom converges.**
  In 9 of 10 runs round 2 still carried a BLOCKING finding and was accepted at the budget,
  so its fixes went unreviewed but for the bouncer's verify.
- **No `light` arras run with a plan review has landed**, so the comparison with one-round runs cannot be made.

## Recommendation

**Keep two plan rounds in `solid` for arras.**
The second round is the cheapest catch on record:
$3.76 per uncaught defect against $5.68 per high- or medium-impact defect for the Code-Review perch on plan-reviewed runs
([arras-code-perch-yield](arras-code-perch-yield.md)).
It finds them in a plan card, where the fix is a paragraph, not a rewrite of landed code.

The high-impact catches all came from runs that move a trust or process boundary:
the tent's git and broker paths, release signing and the farm's release swap.
If arras runs move to `light` by default, keep `solid`, or at least its second plan round,
for a run whose change crosses such a boundary.

Neither the plan writer's own lens forks nor round 1's Opus lens fan made the second round redundant:
it runs one Sonnet reviewer with no fan, and still found 14 defects both had missed.

## Sample

| | Value |
| --- | --- |
| Runs | every landed archive run whose `run.json` names `arras`: 12 tags, 11 with a plan review |
| Profiles | all 11 plan-reviewed runs `solid`; the one `light` run, `adopt-build-resplit` (2026-11-16), has no plan review |
| Landed | 2026-12-06 to 2026-12-15 |
| Round 1 reviewer | `opus[medium]` with the `affected-set`, `guard-reach` and `repo-invariants` lens forks |
| Later reviewers | `sonnet[high]`, no lens fan, reviewing the change since the last round |
| `lym report cost --since 2026-12-01` | `arras solid`: 12 runs, $53.42 and 13.18 hours a run; the twelfth run has no archive tag with plan records |

A plan round is one of two kinds.
A **bounce round** follows a round whose bouncer said `CONTINUE`, within the profile's budget:
it is what `solid` adds over `light`.
An **amendment round** reviews a plan changed after it settled, by a parent's decision or a Weave reroute,
under `loom.review.amend_max_bounces`, which no profile in the sample changes, so `light` runs it too.
Of the 11 runs, 10 had a bounce round 2;
`tented-verbs-via-broker`'s round 2 followed a plan rewrite after round 1 and found nothing.
`tent-git-host-runs` also had a bounce round 3, which the parent asked for at the budget.

## Runs and price

A round's dollars are the plan reviewer, fixer, bouncer and fork sessions that started after its review began.
Minutes run from the round's bouncer entry to the plan perch's last bouncer settling,
and for `autonomy-cells-overrides` to its round 2 fix, after which the plan was rewritten.

| Run | Landed | Bounce rounds past 1 | Findings | Gate | Code-Review | No later step | Nothing | Dollars | Minutes | Run dollars |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| autonomy-core | 2026-12-06 | 1 | 1 | | 1 | | | $2.35 | 15 | $45.32 |
| autonomy-cells-overrides | 2026-12-11 | 1 | 1 | 1 | | | | $2.46 | 8 | $55.26 |
| strand-broker-daemon | 2026-12-11 | 1 | 2 | | | 2 | | $2.99 | 8 | $38.58 |
| bolt-squash-daily | 2026-12-13 | 1 | 1 | | 1 | | | $2.67 | 8 | $33.64 |
| tent-git-host-runs | 2026-12-14 | 2 | 12 | 2 | 4 | 5 | 1 | $17.48 | 44 | $91.02 |
| tent-git-shim-broker | 2026-12-14 | 1 | 2 | | | 2 | | $3.64 | 11 | $54.88 |
| release-sign-install | 2026-12-14 | 1 | 4 | | 1 | 3 | | $4.84 | 15 | $38.39 |
| hub-view-frame | 2026-12-14 | 1 | 2 | 1 | | 1 | | $4.25 | 12 | $30.92 |
| hub-view-actions | 2026-12-14 | 1 | 1 | 1 | | | | $5.76 | 11 | $56.28 |
| farm-release-swap | 2026-12-15 | 1 | 4 | | 3 | 1 | | $6.22 | 20 | $52.57 |
| **Total** | | 11 | 30 | 5 | 10 | 14 | 1 | $52.66 | 153 | $496.86 |

`tent-git-host-runs` carries a third of the price: two bounce rounds, the second at $7.85,
and about 4 of its 44 minutes waiting for the parent's word to continue.
Without it the bounce rounds cost $35.18 over 9 runs, $3.91 a run, for 9 defects no later step was sure to catch.

The amendment rounds, which a `light` run would also have run, cost $17.01 over 3 runs:
`farm-release-swap` round 3, `tent-git-shim-broker` rounds 3 and 4 and `tented-verbs-via-broker` rounds 2 and 3.

## The sorted findings

Each finding of a bounce round past the first is sorted by what would have happened had the round not run:

- **Nothing**: it caught nothing the first round missed, or the fixer changed nothing for it.
- **Gate**: a guard test or a test the plan asks for fails, so a card's gate or the plan-level gate catches it.
- **Code-Review**: it breaks a repository rule whose breach Code-Review's reviewers raise routinely,
  such as a stand-in, a rule placed outside `fabriccore` or a decision no card carries,
  or the round's fix did not hold and that run's Code-Review raised the same defect.
- **No later step**: a behaviour defect that no test fails on and that is no routine rule breach.
  Code-Review might still have caught it: see [Limits](#limits).

Impact follows [arras-code-perch-yield](arras-code-perch-yield.md):
`high` is lost or corrupted records, a wrong landing, a hang, a security hole or a fault every run meets;
`medium` a wrong behaviour on a reachable path; `low` a rare edge or a barely visible effect.

### No later step was sure to catch

| Run | Round | Id | Impact | Fixer | Defect |
| --- | --- | --- | --- | --- | --- |
| farm-release-swap | 2 | F18 | high | fixed | a lease relayed to a farm of another build that is sent nothing waits there unanswered instead of running locally |
| release-sign-install | 2 | F15 | high | fixed | no card compares the fetched lym, lymfarm or plugin tar with the signed manifest's digests, so the farm runs arbitrary bytes |
| release-sign-install | 2 | F16 | high | fixed | the probe runs the unaccepted lym from the hub, whose root pre-run commits its stencils and specs to the board even when the probe fails |
| strand-broker-daemon | 2 | F21 | high | fixed | every broker request reads each worktree's `reed.json`, so one tent's corrupt file blocks every caller, and a tent-written one picks the driver |
| strand-broker-daemon | 2 | F22 | high | fixed | brokered loom-driver and loom-resume skip the restart refusals, so they act on a run another machine owns or a cancelled run |
| tent-git-host-runs | 2 | F18 | high | fixed differently | the host merge's records fetch writes `FETCH_HEAD` in a tent-writable git dir, so a planted link has the host write its target |
| tent-git-host-runs | 2 | F20 | high | fixed differently | the records-only push takes its branch from a tent-writable `HEAD`, so a tent can have the host push another task's branch or the board |
| tent-git-host-runs | 3 | F27 | high | fixed differently | the reset's origin fetch runs unconfined with the tent-writable admin dir as git dir, against the decision that bars it |
| tent-git-host-runs | 2 | F23 | medium | fixed | the end-to-end test never reaches the broker, so its assertions pass with every verb run in-process |
| tent-git-host-runs | 3 | F26 | medium | fixed | the host fetch on the common-dir handle cannot take its lock, and the merge logs it and goes on with stale tracking refs |
| tent-git-shim-broker | 2 | F14 | medium | fixed | a tented program that moves `HOME` gets the shim back as the real git, which then execs or spawns itself forever |
| tent-git-shim-broker | 2 | F15 | medium | fixed | the repository lookup fails in a bare repository, so plain git verbs there fail instead of passing through |
| hub-view-frame | 2 | F12 | low | fixed | the re-exec'd view server never reaps inherited children, which PATTERN-child-processes requires |
| release-sign-install | 2 | F18 | low | fixed | a card relies on its commit body reaching the change description, which is written without reading commit messages |

### A gate would have caught

| Run | Round | Id | Finding | What fails |
| --- | --- | --- | --- | --- |
| autonomy-cells-overrides | 2 | F11 | `beamcli/dobbydeps.go` grows past its file-length ratchet entry | `cmd/lym/filelength_test.go` |
| hub-view-actions | 2 | F24 | `hubview` imports `farmwire` | `TestFarmRunRoute` |
| hub-view-frame | 2 | F13 | the serve test's server exits during the second serve's lock wait, and the test hangs | the test times out |
| tent-git-host-runs | 2 | F22 | a tier0 test over a `gitkit` worktree | `cmd/lym/tierpurity_test.go` |
| tent-git-host-runs | 3 | F25 | the reset's leased push takes locks it already holds and never returns | the card's rows hang |

### Code-Review would have caught

| Run | Round | Id | Finding | Why |
| --- | --- | --- | --- | --- |
| autonomy-core | 2 | F12 | a reply to an original that left the pool is retried forever | the fix did not hold: Code-Review's F4 raised a refused reply blocking the mailbox |
| bolt-squash-daily | 2 | F16 | the squash's pulls and push run as memoizing readers, not actions | a PATTERN-fabric-core breach |
| farm-release-swap | 2 | F19 | a pushed release is never offered to the other held listeners | the fix did not hold: Code-Review's F4 raised a second holder refused |
| farm-release-swap | 2 | F20 | `releasekit` hand-writes Claude Code's installed-plugins record | a stand-in |
| farm-release-swap | 2 | F21 | the PATTERN-lym-release background omits the unverified first install | a background that disagrees with the code |
| release-sign-install | 2 | F17 | a tier0 test fakes the probe seam | a stand-in |
| tent-git-host-runs | 2 | F21 | reset rules decided inside `fabricengine` | a PATTERN-fabric-core breach |
| tent-git-host-runs | 3 | F24 | an added decision is in no card | a decision the diff does not carry |
| tent-git-host-runs | 3 | F28 | merge rules decided inside `fabricengine` | a PATTERN-fabric-core breach |
| tent-git-host-runs | 3 | F29 | a `fabricengine` test pins `internal/lock`'s behaviour | a test in the wrong module |

### Nothing

`tent-git-host-runs` round 2 F19, tent-writable files the host reset still reaches, was deferred and changed no card.

### Amendment rounds, for reference

These rounds run under either profile, so they are outside the answer.
Of their 10 findings, 4 would have failed a build or a guard test,
4 name an added decision a card does not carry,
and 2 are behaviour defects no later step was sure to catch:
`farm-release-swap` round 3 F22, the rest of round 2's F18, and `tent-git-shim-broker` round 3 F18,
a ref-moving reset the shim passes to the real git.

## Code-Review on the same runs

Code-Review ran one round on 7 of the 11 runs and two on 4, after the plan rounds had fixed what they found.

| Run | Findings | BLOCKING | MEDIUM |
| --- | --- | --- | --- |
| autonomy-core | 13 | 0 | 8 |
| autonomy-cells-overrides | 9 | 0 | 3 |
| strand-broker-daemon | 13 | 0 | 4 |
| bolt-squash-daily | 13 | 1 | 3 |
| tented-verbs-via-broker | 23 | 7 | 7 |
| tent-git-host-runs | 17 | 9 | 6 |
| tent-git-shim-broker | 10 | 1 | 4 |
| release-sign-install | 13 | 1 | 1 |
| hub-view-frame | 13 | 1 | 1 |
| hub-view-actions | 16 | 3 | 5 |
| farm-release-swap | 12 | 1 | 5 |

Code-Review still found defects of the same families the second plan round found:
a planted link at the records index on `tent-git-host-runs`, one unreadable run record blocking every broker verb on
`strand-broker-daemon`.
The plan rounds and Code-Review overlap in kind, so neither replaces the other.

## Method

- Runs: every archive tag of the records repository, read with `git show` on `refs/tags/archive/<slug>/<sha>`:
  `_lym/usage/run.json` for recipe and profile, `_lym/shed/<slug>/status.json` for the row history,
  `_lym/usage/session-*.json` for each session's role, start, end and dollars,
  and `_lym/reviews/{plan,code}/round-<n>-*` for the rounds.
- A round's kind: its `round-<n>-circling-decision.md`, the bouncer verdicts and the row history,
  where a `Plan-Write` goto or a `Weave` reroute before a round marks an amendment round.
- Findings: the frontmatter of each `round-<n>-review.md`, with the matching section of its body,
  and the disposition from the round's fixer report.
- Sorting: by the author, from each finding's text, the plan card it names and the guard tests in the repository;
  the code was not run.
- Price: `lym report cost --since 2026-12-01` for the recipe cell, and the session records for the rounds.

## Limits

- "No later step" is an upper bound.
  Code-Review reviewed code from which these defects had been removed,
  so whether it would have found them cannot be read;
  its correctness lens does find defects of these families.
- The sort is one reader's judgment from the finding's text;
  the fixers fixed every finding but one, which is no proof each was real.
- Ten runs over ten days, a third of the price in one run,
  and 13 of the 14 uncaught defects on tent, release and farm work:
  a run of another kind may find less in round 2.
- No `light` arras run has a plan review, so what one round leaves to the later steps was not measured.
- The price counts the bouncer session that closes the plan perch in the last round,
  though a `light` run spends one too; each costs $0.10 to $0.35.
