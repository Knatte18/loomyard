# Retro of 17 landed runs up to 2026-12-23T15:31:09Z

```yaml
date: 2026-12-23
commit: a1be032b1
by: retro-20261223-153109, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; proposal 1 is acted on (`retro-reads-every-account`), as `retro.sh` now reads every account's transcripts and fails when it finds none;
  proposal 2 is done: Code-Review no longer reviews the change description's text,
  and Describe is told the changed tests left unrun (`code-review-skips-description`);
  proposal 3 is done: `lym loom lint-limits` checks help text length and test counts before a commit;
  nothing has yet acted on the other three.
```

## The runs and the window

The runs landed after 2026-12-21T00:00:00Z and up to 2026-12-23T15:31:09Z, all of the darn recipe:

- `model-bench-5-6`, landed 2026-12-22T14:11:25Z
- `decision-rule-at-describe`, landed 2026-12-22T15:09:51Z
- `session-prices-and-spans`, landed 2026-12-22T15:17:43Z
- `board-skill-without-policy`, landed 2026-12-22T15:47:50Z
- `tent-out-2-machine`, landed 2026-12-22T16:42:06Z
- `tent-out-3-code-runs`, landed 2026-12-22T16:50:04Z
- `tent-out-1-exits`, landed 2026-12-22T17:28:57Z
- `tent-out-4-sessions`, landed 2026-12-22T19:19:08Z
- `lym-long-lived-heap-cut`, landed 2026-12-23T06:44:13Z
- `tent-out-5-rest`, landed 2026-12-23T07:24:53Z
- `weaver-takes-added-cards`, landed 2026-12-23T14:34:40Z
- `dobby-pass-wave-c21aa2-decisions`, landed 2026-12-23T14:42:01Z
- `launcher-full-names`, landed 2026-12-23T15:05:14Z
- `scribe-skill-switch`, landed 2026-12-23T15:08:23Z
- `farm-window-says-nothing`, landed 2026-12-23T15:15:19Z
- `session-windows-and-env`, landed 2026-12-23T15:20:07Z
- `merge-in-landing-old-commit`, landed 2026-12-23T15:27:38Z

## How the figures were made

`tokencount.sh` ran once and found every session.
`retro.sh` and `forkaudit.sh` also exited 0, but found no transcript of any run: proposal 1 says why.
Both ran again over a temporary directory that joined the transcripts of the two account directories,
and the figures are from that second run.
Commit `81f3798b9` last held this study's figures and tables, under `docs/research/retro/retro-20261223-153109/`.
The fork audit matches no Webster fork, as no run built with Webster.

Take costs from the token count, not from the retro figures.
Nine of the runs show $0 in the retro figures, and two show a part of their cost,
since their usage records hold no price for the sessions on `claude-opus-5-6` and `claude-sonnet-5-6`.
The cost medians and the outliers the retro figures draw from them are therefore meaningless; their turn figures hold.

A turn is one assistant message of a session, and a session is named by its first eight characters.
A fork is named by `agent-` and its first four.
Twelve moments were read: ten spans of sessions and two stencils.
The run records at the archive tags, such as reviews, fixer replies and halt notes, were read beside them.

## Figures that matter

The runs cost $242.81: writers $119.17 with their forks, Code-Review $93.92, landing $10.76 and the rest $18.96.

| Run | Total | Writer and forks | Writer turns |
| --- | --- | --- | --- |
| tent-out-1-exits | $38.19 | $21.76 | 75 and 14 |
| tent-out-4-sessions | $29.73 | $20.81 | 69 |
| tent-out-5-rest | $23.25 | $14.36 | 42 |
| tent-out-3-code-runs | $19.04 | $9.74 | 28 |
| session-windows-and-env | $18.81 | $9.64 | 39 and 13 |
| average of the 17 | $14.28 | $7.01 | |

| What | Figure | Proposal |
| --- | --- | --- |
| Runs whose transcripts `retro.sh` found | 0 of 17 | 1 |
| Code-Review findings on the change description | 22 of 110, in 15 of the 16 reviewed runs | 2 |
| Runs where a fixer cut a help text over its byte cap | 5 | 3 |
| Runs halted on a test budget alone | 4, with 6 halts | 3 |
| Gate-fixer sessions sent to a gate that had no farm | 11 of 20, $1.41 | none, see below |
| Commands a guard refused | 10 | none, see below |
| Shell calls holding a `cd` | 31 of 2751 in main sessions, 142 of 523 in forks | 6 |

## Proposals, most severe first

### 1. Have the retro scripts read every account's transcripts (high)

- Route: a check, in the scripts.
- Files: `tools/retro/retro.sh`, `tools/retro/figures.jq` and `tools/forkaudit/forkaudit.sh`;
  the transcript path in `contracts/stencils/retro/retro-template-task.md` changes with them.
- Moment: every run; for example `tent-out-1-exits` 1ec6328b, whose transcript is under `~/.claude-account1/projects`.
  The fault shows in the scripts' output, not in a turn.

Both scripts read one transcript root, `~/.claude/projects` by default.
Sessions now run under numbered accounts, and one run's sessions can be split over two of them: 11 of the 17 runs were.
The scripts then write empty tables and exit 0, so a retro that trusts them reports no refusal and no outlier.
`tokencount` already finds sessions under every account the hub lists.

- Read every account's root, and merge the sessions of one run.
- Exit nonzero when no named run has a transcript.
- Leave an unpriced session out of the cost medians, or take its cost from the token counts.
- Print more of a fork's id: every fork's first eight characters are `agent-` and two more, so forks of one run collide.

### 2. Stop reviewing a change description that is about to be replaced (medium)

- Route: a deletion, and a value moved to another prompt.
- Files: `contracts/stencils/loom/loom-rubric-code-review.md`, its bullets "The change description", "Merge danger" and "Changed tests left unrun";
  `contracts/stencils/landing/landing-template-describe.md` and `internal/landingshed/describe.go`, which take the unrun tests instead.
- Moment: `tent-out-1-exits` eaa8d631, turns 4 to 12.

A fifth of all Code-Review findings are about the change description, and the fix round edits it for each.
The Describe row then writes the description anew.
In eaa8d631 the session read the scope and the diff, and wrote the file at turn 12 without having opened the one it replaced.
Its stencil lists what it may read, and the earlier description is not on the list.

What the review added is lost with the text.
In five runs the reviewed description named changed tests that no verify call had run.
The landed description names them in one, `board-skill-without-policy`.
It dropped them in `tent-out-1-exits`, `tent-out-4-sessions`, `tent-out-5-rest` and `session-windows-and-env`;
in `tent-out-4-sessions` they had been run by then.

Give Describe the list of unrun tests that the rubric gets today, and drop the three bullets where a Describe row follows.
Keep the rubric's rule on an unrecorded parent correction, which reads the description as evidence about the code.
Check first that `landing-template-describe-review.md` covers the door and the blast radius, which six of the 22 findings concern; it was not read here.

### 3. Lint the help cap and the test count before the commit (medium)

- Route: a lint, beside `lym loom lint-comments`.
- Files: a new verb in `internal/loomcli`, reusing the count of `internal/gatecli/testcounts.go`;
  item 6 of `contracts/stencils/darn/darn-fragment-docs-and-commits.md` names it where it names `lint-comments`.
- Moment: `launcher-full-names` 310193b7, turns 11 and 12.

The writer runs no gate, so it learns of a static limit only from a fixer or a halt.
At turn 11 of 310193b7 it ran `gofmt`, `go vet` and `lint-comments`; the lint was clean, and it committed at turn 12.
A gate fixer then spent 15 turns and 8 minutes moving one sentence out of a help text over 2000 bytes.

The same cap, held by `TestCLIForm_EveryCommand`, took a fixer in five runs:
`board-skill-without-policy`, `launcher-full-names`, `session-windows-and-env`, `dobby-pass-wave-c21aa2-decisions`
and, first at the landing gate, `decision-rule-at-describe` ($0.54).

The test count is as static.
`session-windows-and-env` halted because two packages each declared one test more than the merge base, 594 against 593 and 440 against 439.
That took a verify run of 11 minutes to find, a second writer session (f28e10cb, 13 turns, $1.26) and a second verify run of 11 minutes.
`tent-out-1-exits` halted on process and git-call cost instead, which only a run can measure.
The halt notes of `tent-out-3-code-runs` and `dobby-pass-wave-c21aa2-decisions`, two halts each at Finalize, do not say which budget rose.

The lint must read the help texts from the source, since the installed binary holds the old ones.
The open entry `card-gate-stale-fixer-reply` covers the test count at a card gate, not in a darn run.

### 4. Merge the parent again before a landing fixer starts on a failure it did not cause (medium)

- Route: a check, in Finalize.
- File: `internal/landingshed`, where a failed landing gate spawns or re-prompts the fixer.
- Moment: `scribe-skill-switch` 32905205, turns 19 to 30.

The landing gate of `scribe-skill-switch` failed because the memory guard killed the `internal/planglyph` test binary.
The fixer was re-prompted at 14:45:02Z, traced it to parallel loads over an empty build cache, and committed `6b41dff1f`.
`dobby-pass-wave-c21aa2-decisions` had landed the same fix, one load ahead of the parallel ones, at 14:42:01Z.
The fixer spent about 12 minutes and 17 of its 35 turns on a fault the parent branch no longer had.
At turn 23 it searched the log of every branch for the memory guard, and did not find the fix.

When the parent has moved since the merge that was gated, merge it and gate again before a fixer is asked.
At the least, when a failing package is outside the task's diff and the parent has new commits on it, name those commits to the fixer.

### 5. Give Describe its diff in pieces (low)

- Route: a check, in how the prompt is staged.
- Files: `internal/landingshed/describe.go`, using what `internal/burlerengine/diffpieces.go` does for a review.
- Moment: `tent-out-1-exits` eaa8d631, turns 5 to 10.

The production diff was 413,675 bytes.
Four `git diff` calls each printed more than a tool result holds, and each was read back from the saved file in a later turn.
The code reviewer has had its diff written out in pieces since the last retro, and Describe reads the same diff.
The tent runs are the large ones here, so the gain on a common run is small.

### 6. Drop the `cd` rule from the subagent brief, or guard it (low)

- Route: a deletion, or a shell guard row if the operator wants the rule kept.
- Files: the subagent passage that `internal/shuttleengine/claudeengine` and `internal/shuttleengine/codexengine` render;
  `internal/shellguard/rows.go` for a row.
- Moment: `tent-out-4-sessions` agent-aca3, turns 4 to 6; `tent-out-1-exits` agent-a22d, turns 44 to 48.

The brief of agent-aca3 opens its rules with "Never `cd`", and at turn 4 six of its seven shell calls hold a `cd`.
Forks broke the rule in 27% of their shell calls and main sessions in 1%.
No such call was refused, and none caused a visible fault in the spans read.
A deletion is the better choice unless the rule guards something these runs did not meet, such as a permission prompt.

## Questions the runs answered

- **Producers that stand out.**
  The writers of the tent runs, by the size of the removal: 1ec6328b (turns 36 to 52) reads and edits dozens of files a turn.
  `tent-out-1-exits` also paid $6.41 for two conflict sessions.
  In 9a52839c six of the seven conflicted files held no conflict marker: the task deletes them, and the session removed them again.
- **Serial lookups.**
  The four sessions with the most, 15 to 28, all ran on `claude-opus-5-5`.
  bf520ead reads one or two files a turn from turn 9 to turn 30 under the same batching rule.
  No writer or reviewer on `claude-opus-5-6` has more than 2, and 310193b7 sends 16 calls in turn 9, nearly all of them reads.
  No instruction needs a change.
- **Refused commands.**
  Six of the ten were read.
  Three wrote a scratch file with a source extension by redirect or heredoc (e3d8424e turn 18, agent-aca3 turn 18, agent-a22d turn 47).
  Two were compile checks over a wildcard (1ec6328b turn 44, c015df6c turn 34), and one an `rm` on a path from a variable (agent-aca3 turn 12).
  Each agent went on within a turn, so no proposal follows.
- **Verify failures.**
  Eleven of the 20 gate-fixer sessions, in `model-bench-5-6`, `decision-rule-at-describe`, `session-prices-and-spans` and `lym-long-lived-heap-cut`,
  were sent to a gate that ran no test because no farm was connected; none had anything to fix.
  The running task `farm-faults-are-infra-faults` covers this, so it is no proposal here.
  Of the rest, proposal 3 covers what a check could have caught earlier.
- **Recurring review findings.**
  By kind, consistency leads with 60 of 110, then design 29, scope 17 and decision 4.
  By subject, the change description leads (proposal 2), then package docs and comments that describe removed or changed code.
- **Instructions with no effect.**
  The `cd` rule in forks (proposal 6), and the rubric's description bullets, whose result is overwritten (proposal 2).

## Questions the runs gave no answer to

- Where an agent searched for a path, a command or a format it should have been told: no span showed one, apart from the parent's fix in proposal 4.
- What led to the other four refusals, in `model-bench-5-6` 8d39ad82 and three sessions of `tent-out-4-sessions`: they were outside the twelve moments.
- Which budget rose at the landing of `tent-out-3-code-runs` and `dobby-pass-wave-c21aa2-decisions`: the logs went with the worktrees.
- Whether a finding recurs across rounds: only two runs had a second round, and no ledger key was open in both.
