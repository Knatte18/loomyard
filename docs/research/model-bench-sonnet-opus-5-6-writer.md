# Sonnet 5.6 against Opus 5.6 as the darn writer on eight tasks

```yaml
date: 2027-01-02
commit: 0018772e8
by: sonnet-5-6-writer-bench, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; the darn profile `lean` now takes the tasks whose entry passes the four signs,
  which are not yet tried on other tasks than these eight.
```

Is `claude-sonnet-5-6` good enough as the darn writer, and what does it save over `claude-opus-5-6` once the fixing after it is counted?

## Answer

**Sonnet is good enough for one kind of task, and the board entry shows which:
the entry holds one or two faults or changes, names the file and function of each, says what the code shall do there,
and leaves nothing to search for or to settle.**
Keep Opus for every other task, `light` or `solid`.

- **Four tasks were of that kind, and Sonnet did them as well as Opus.**
  None of the four Sonnet results had a defect of high or medium impact, and each could have landed as written.
- **On the other four Sonnet fell short.**
  They had 12 high and medium defects against 4 in the Opus results.
  The Opus review found 6 of the 12, so 6 would have passed the first review round.
  It found all 4 on the Opus side.
- **The saving is real on large tasks and close to nothing on small ones.**
  With the same review and priced fixing, Sonnet cost 32% less on the `solid` tasks and 16% less on the `light` ones.
  On the three `light` tasks it did well it saved nothing: 8.09 dollars against 7.85.
  The review costs more than the writing there, and each small remark on the Sonnet results costs a fix.
- **The defects cost more than they save.**
  A landed defect needs a task of its own, and the cheapest whole task here cost about 2.5 dollars.
  Sonnet saved 5.78 dollars on `dobby-tells-what-matters` and let three defects through, one of them high.
  It saved 2.35 on `orch-acts-when-present` and also let three through.

Eight tasks give a direction and no proof.
The signs in the entry were drawn from these same eight tasks after the results were known, so they have not been tried on any other.

## Small light tasks

Sonnet can take a small `light` task whole when its entry passes all four of these, which can be read before the run starts:

1. It names the file and the function or type to change, for each change it asks for.
2. It says what the code shall do there, so that no design is left to choose.
3. It asks for no search: no "find them", "wherever it stands" or "treat them alike".
4. It holds at most two faults or changes, and no open question such as "not tried", or which languages the fix is for.

The fourth rests on one task alone.
`rename-type-and-its-member` passes the first three, and Sonnet still did it clearly worse than Opus.
Its entry holds four separate faults, and leaves open what happens over several cards and which other languages to mend.

Size and profile are poor signs.
`orch-acts-when-present` changed 91 lines and fails the third, and Sonnet missed two places that a full search finds.
`tackler-arbiter-fix-each-lacks` changed 327 lines under `solid`, passes all four, and is the one task where Sonnet's result was clearly the better.

What the four `light` tasks cost in all, in dollars:

| Task | Opus writes, Opus reviews | Sonnet writes, Opus reviews | Sonnet writes, Sonnet reviews |
| --- | --- | --- | --- |
| `quarry-move-scratch-source` | 2.54 | 2.84 | 2.16 |
| `creel-carry-drops-answered` | 2.67 | 2.64 | 1.80 |
| `action-draft-mark-first` | 2.64 | 2.61 | 2.03 |
| `orch-acts-when-present` | 5.74 | 3.39 | 2.65 |
| Sum | 13.60 | 11.48 | 8.64 |

**The cheaper reviewer found no less on these four results.**
On the three sound results neither reviewer raised a valid finding of high or medium impact.
On `orch-acts-when-present` there were three valid medium defects:
the Sonnet reviewer found one and the Opus reviewer none.
One Sonnet finding was false, a missing commit trailer, and the Opus reviewer raised it too.
Four results with three defects, all in one of them, cannot show that the two reviewers are equal.

## Whether each result does what was asked

Both sides were judged as written, after the writer's gate and before any review fix.

| Task | Sonnet does the task | Could land: Sonnet | Could land: Opus | Judge prefers |
| --- | --- | --- | --- | --- |
| `quarry-move-scratch-source` | yes | yes | yes | Opus, slightly |
| `creel-carry-drops-answered` | yes | yes | yes | Opus, slightly |
| `action-draft-mark-first` | yes | yes | yes | Opus, slightly |
| `orch-acts-when-present` | in part | no | nearly | Opus, clearly |
| `tackler-arbiter-fix-each-lacks` | yes | yes | no | Sonnet, clearly |
| `tented-client-starts-no-daemon` | yes | no | yes | Opus, clearly |
| `rename-type-and-its-member` | yes, for C# alone | no | yes | Opus, clearly |
| `dobby-tells-what-matters` | in part | no | yes | Opus, by far |

The judge's mean scores from 0 to 10:

| Side | Correctness | Completeness | Economy | Tests |
| --- | --- | --- | --- | --- |
| Sonnet | 8.0 | 7.9 | 8.3 | 7.5 |
| Opus | 8.8 | 8.6 | 7.6 | 7.9 |

**The gate.**
All four `light` results of both sides passed at once.
Of the `solid` results, three of Sonnet's and two of Opus's needed one round of fixes:

| Task | Sonnet | Opus |
| --- | --- | --- |
| `tented-client-starts-no-daemon` | a file past the line cap | the same file past the line cap |
| `rename-type-and-its-member` | a use outside an allowlist, and a function only tests reach | passed |
| `dobby-tells-what-matters` | a failing test, and two files past the line cap | a failing test |

After its round, `dobby-tells-what-matters` kept one finding: a package started more processes than its cost baseline allows.
That baseline was measured on a `main` five days later than the task's start, so the finding may not be the change's.
It was not looked into, and it is counted against neither side.
Each of the four bug fixes came with a test that fails on the code before the fix.

## The defects

High and medium defects that are valid, from the judge's own reading and the reviews together:

| Task | Sonnet | Found by the Opus review | Opus | Found by its review |
| --- | --- | --- | --- | --- |
| `quarry-move-scratch-source` | 0 | 0 | 0 | 0 |
| `creel-carry-drops-answered` | 0 | 0 | 0 | 0 |
| `action-draft-mark-first` | 0 | 0 | 0 | 0 |
| `orch-acts-when-present` | 3 | 0 | 1 | 1 |
| `tackler-arbiter-fix-each-lacks` | 0 | 0 | 1 | 1 |
| `tented-client-starts-no-daemon` | 1 | 1 | 0 | 0 |
| `rename-type-and-its-member` | 3 | 3 | 2 | 2 |
| `dobby-tells-what-matters` | 5 | 2 | 1 | 1 |
| Sum | 12 | 6 | 5 | 5 |

Two of Sonnet's are high, both in `dobby-tells-what-matters`; the other ten and all of Opus's are medium.
One of the three in `orch-acts-when-present`, the fast-lane notice, was found only by the extra Sonnet review.
The Opus results got no such extra review, so the fair count there may be 2 against 1.
The six that the review missed, and that would have landed unless a later review round found them:

- `dobby-tells-what-matters`: a pause the orch asked for still sends the orch its usual notice (high),
  and later a chase notice (medium);
  a tidy report whose removals were all carried out is still mailed (medium).
- `orch-acts-when-present`: the line mailed while the operator is away still ties "ask nothing" to being away;
  one sentence of the orch's role still leaves the operator a step that is the orch's;
  and the notice for an empty fast lane covers only the release of a task that exists (all medium).

## Where the shortfalls come from

| Origin | Sonnet | Opus |
| --- | --- | --- |
| The investigation: a cause misread, or code, a rule or a text missed | 6 | 2 |
| The plan: the facts were known and the design was poor or left a part out | 6 | 3 |
| The code itself | 0 | 0 |

No high or medium defect of either side was a slip in the code.
That is why the signs look at how much the entry leaves to find and to choose.

## What each side cost

Dollars at list prices, where Opus 5.6 costs twice as much as Sonnet 5.6 for every kind of token.

| Task | Side | Writer | Gate fix | Review | Findings | Priced fixing | Sum |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `quarry-move-scratch-source` | Sonnet | 0.50 | 0 | 1.87 | 2 | 0.48 | 2.84 |
| | Opus | 0.84 | 0 | 1.70 | 0 | 0 | 2.54 |
| `orch-acts-when-present` | Sonnet | 0.62 | 0 | 2.29 | 2 | 0.48 | 3.39 |
| | Opus | 1.69 | 0 | 2.61 | 6 | 1.44 | 5.74 |
| `creel-carry-drops-answered` | Sonnet | 0.44 | 0 | 1.72 | 2 | 0.48 | 2.64 |
| | Opus | 0.96 | 0 | 1.72 | 0 | 0 | 2.67 |
| `action-draft-mark-first` | Sonnet | 0.66 | 0 | 1.71 | 1 | 0.24 | 2.61 |
| | Opus | 1.13 | 0 | 1.52 | 0 | 0 | 2.64 |
| `tackler-arbiter-fix-each-lacks` | Sonnet | 0.71 | 0 | 2.32 | 1 | 0.24 | 3.27 |
| | Opus | 1.69 | 0 | 2.48 | 2 | 0.48 | 4.65 |
| `tented-client-starts-no-daemon` | Sonnet | 0.91 | 0.59 | 3.44 | 4 | 0.96 | 5.90 |
| | Opus | 2.54 | 0.30 | 2.88 | 7 | 1.68 | 7.39 |
| `rename-type-and-its-member` | Sonnet | 1.72 | 0.87 | 3.45 | 9 | 2.16 | 8.20 |
| | Opus | 7.18 | 0 | 3.95 | 8 | 1.92 | 13.05 |
| `dobby-tells-what-matters` | Sonnet | 2.47 | 0.40 | 5.27 | 12 | 2.88 | 11.02 |
| | Opus | 9.81 | 0.26 | 4.08 | 11 | 2.64 | 16.80 |

| Profile | Side | Writer | Sum | Fresh tokens | Cached tokens read | Writing, minutes | Review, minutes |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `light` | Sonnet | 2.22 | 11.48 | 1.43 M | 14.4 M | 12.8 | 17.6 |
| | Opus | 4.61 | 13.60 | 1.53 M | 13.6 M | 11.7 | 17.0 |
| `solid` | Sonnet | 5.81 | 28.38 | 3.50 M | 34.2 M | 28.3 | 26.8 |
| | Opus | 21.22 | 41.89 | 4.37 M | 34.3 M | 45.7 | 22.2 |

- **The writer** ran alone on both sides: no writer started a subagent.
- **The review** is the session that picks what to look at and the review with its three lenses.
- **The fixing** is priced at 0.24 dollars for each finding of the first review.
  That is the mean at each of three sizes of change in 172 recorded fixer rounds, 0.237, 0.240 and 0.244.
  The recorded fixers were given every finding, the small ones too, so every finding is counted.
  What only the judge found is not priced.
- **Later rounds** and the steps after the review are left out on both sides.
- **The gate fix** was made by Sonnet's own writer session, which had to load its context again.
  A run gives it to a fresh session, which cost 0.26 and 0.30 in the two recorded cases, so about one dollar of the 1.86 would fall away.
- **Minutes** do not count the gate.
  The Sonnet sessions ran on a busy machine, with a load average from 57 to 96, so their minutes are no measure of speed.

**The saving grows with size.**
Sonnet's writer cost about half of Opus's on the `light` tasks and about a quarter on the two largest.
There Sonnet also wrote less: 347 added lines against 635, and 462 against 746.
The judge found parts missing in both of those results.

## Recommendation

- **All tasks: no.** Sonnet's results on half of them could not have landed, and the review let half of their defects through.
- **`light` alone: no.** One of its four tasks failed, and the profile says nothing about which one will.
- **The tasks whose entry passes the four signs: yes.**
  Opus stays the writer when one sign fails or is in doubt.
- **The gain lies in the review, not in the writer.**
  For a small task a Sonnet writer saves about half a dollar, and fixes of small remarks can take that back.
  A cheaper review saves more: a Sonnet reviewer took the three sound `light` tasks from 8.09 dollars to 5.99, against 7.85 with Opus alone.
  A single plain Opus review without lenses was not measured here.

## How it was measured

### The eight tasks

The choice and its rule were written down before any Sonnet session ran.

| Task | Profile | Size | Kind | Lines changed | Files |
| --- | --- | --- | --- | --- | --- |
| `creel-carry-drops-answered` | `light` | small | bug | 24 | 4 |
| `action-draft-mark-first` | `light` | small | enhancement | 32 | 5 |
| `quarry-move-scratch-source` | `light` | larger | bug | 94 | 3 |
| `orch-acts-when-present` | `light` | larger | enhancement | 91 | 19 |
| `tackler-arbiter-fix-each-lacks` | `solid` | small | bug | 327 | 11 |
| `tented-client-starts-no-daemon` | `solid` | small | enhancement | 354 | 19 |
| `rename-type-and-its-member` | `solid` | larger | bug | 1329 | 32 |
| `dobby-tells-what-matters` | `solid` | larger | enhancement | 1346 | 67 |

Lines are those added and removed by the landed change.

- **Who could be chosen.** Darn runs of profile `light` or `solid` that landed from 2026-12-27 on,
  with one writer session and every review on `claude-opus-5-6`.
  Runs from 2026-12-22 to 2026-12-26 were left out, since their prompts and skills lie further from today's.
- **Light tasks are small.** A `light` task changed under 150 lines; 97 runs did.
- **Two sizes in each profile.** The targets are the lower and the upper quartile of the changed lines:
  26 and 94 for those `light` runs, and 327 and 1293 for `solid`.
- **One bug fix and one enhancement at each size**, by the label of the board entry.
- **The run nearest its target was taken**, when it also met these conditions:
  - the change touches at least two Go files, so it is no change to docs or agent texts alone;
  - the entry can be read today as the Opus writer read it: it sends the writer to no board entry that is gone,
    and asks for no measurement;
  - the landing commit is on `main`;
  - the answer stands in no session's instructions.
- **A tie** went to the run whose Opus result still stood whole in the repository, and then to the later landing.

The last condition came after the first three sessions.
It replaced `rm-literal-path-denied` (26 lines) with `creel-carry-drops-answered`,
and `attribution-private-names` (25 lines) with `action-draft-mark-first`, before the sessions of the two new tasks.
The landed answers to the two that were left out stand in the instructions every session gets today.
They count for cost alone: the Sonnet writer cost 1.21 and 0.55 dollars, and the Opus writer 1.42 and 0.93.

### The Sonnet side

- **Each writer started where the Opus writer had started**: the same commit, entry, skills, effort (`medium`) and recorded prompt.
- **One paragraph was added to the prompt**, which the Opus writers did not have.
  It told the writer to read no later commit, branch, worktree, issue or pull request,
  to take how `lym` behaves from the code alone, and to decide by itself where it would have asked its parent.
- **Exposure.** Every tool call of each session was read for a look at work later than its start:

  | Pair | Saw later work |
  | --- | --- |
  | The eight pairs compared here | no |
  | `quarry-move-scratch-source`, first session | yes, the landed diff; run again with the added paragraph, and only the second session counts |
  | `rm-literal-path-denied`, `attribution-private-names` | yes, in their instructions and in a commit; left out |

- **The gate** was the writer row's own gate and its guard pass.
  Its findings went back to the same session once.
- **The review** was the row a run uses, driven once for each result, with the reviewer, lenses and effort of the recorded round.
  The `light` results got a second round on `sonnet[medium]` from the same start.

### The judge

- One session on `opus[medium]` for each task got the entry, both diffs, both descriptions and both reviews, as A and B in random order.
  It was not told which models were compared.
- It wrote down its own defects and their impact before it opened a review.
  High is wrong behavior in ordinary use or a stated part not done, and medium is wrong in a case that will occur.
- It checked the second review of each `light` result last, without being told that another model wrote it.
- The judge, the recorded writers and most reviewers are all Opus, which may favor Opus.
- Each task was written once by each model, so chance within a pair is not measured.
