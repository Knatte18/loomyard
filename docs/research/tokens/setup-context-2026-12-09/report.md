# What a run session's setup context holds, by source and role, and what can go (2026-12-09)

```yaml
date: 2026-12-09
commit: 65a5c6b00
by: setup-context-cut-study, darn writer on claude-opus-5-5
status: acted-on
outcome: >-
  ranks 2, 4, 6 to 8, 10 and 12 were made (setup-context-cuts): the Code-Bouncer reads a brief
  rubric, the judge and the gate fixer point at PATTERN.md, the Bouncer passes preload no
  skill, review and hand-back roles get shorter parent passages, and the writer's bug and drift
  passages render only where they apply. Ranks 1 and 5 were left out to keep one tool set, and
  rank 13 is scribe's own. Ranks 3 and 9 were made once a launch showed that a denied agent type
  leaves the listing and that includeGitInstructions false drops the git status block: every
  session but the orch's denies the agent types of claude.session_scope.agents_off and sets
  includeGitInstructions false. Rank 11 was left out, since the nicknames entry is hub config that
  a board session also reads.
```

A run session's setup context is what it holds when its own work starts:
the launch request, the preloaded skill bodies and the role's prompt file.
This study splits it by source for every run role of the loomyard hub,
says what each role uses of each source, and ranks the cuts by tokens saved per run.
No code or config changed, and no session was started.

- **A run's sessions hold about 280k tokens of setup between them, 9.6 sessions of 19k to 51k each.**
  The launch is 15.1k in every role, about 144k per run;
  skills add 2.3k to 10.7k and the prompt file 2.3k to 25.6k.
- **The Code-Review bouncer judge holds the most setup per run, 42k, more than the writer's 41k.**
  Its prompt file is 17.8k tokens for a 6-turn session that writes three short files:
  6.9k of it is the full Code-Review rubric and 5.7k the repository's PATTERN index.
  The bouncer seed carries the same rubric, 6.4k of its 9.1k.
- **The five largest cuts by tokens per run are prompt-file and Claude Code listing text, not skills.**
  Dropping the Agent tool from the eleven roles that never call it would save 19.5k per run, if its listing goes with it;
  the rubric's reviewer detail out of the two bouncer passes 12.8k;
  five unused agent types out of the listing 7.1k;
  the PATTERN index out of the judge 6.8k;
  the `ListAgents` tool, which no run role calls, 6.4k.
- **Skills a role does not use are few.**
  The bouncer passes load `scribe:prose` and write YAML and ledger files, 4.9k per run;
  every other preloaded skill governs text or code its role writes or reviews.
- **The ranked cuts without the Agent drop come to about 54k tokens per run, a fifth of the setup,
  and about $104 a week at this week's run count, 1.9% of the $5,595 week.**
  Setup tokens are cheap once cached, so a token cut saves far less than its share of the setup suggests.

## Method

[`setup.py`](setup.py) beside this report produces every table but the prompt-section table in section 4:
`python3 -I setup.py`, with `--from`, `--to`, `--per-role` and `--hub` to change the sample.
It reads the main session transcripts of the loomyard hub's worktrees
under `~/.claude`, `~/.claude-account1` and `~/.claude-account2`
whose first request falls from 2026-12-02 to 2026-12-09, local time,
and whose name is a run session's, `<prefix>:<slug>:<role>`.
That is 3,926 sessions in 407 runs, on Claude Code 2.1.334 to 2.1.340.

For each role it measures the newest two sessions that read their prompt file, the most the study allows per role.
A session's setup has up to three steps, each ending at a request whose reply reports its input tokens:
the launch request, the request after the skill load turn, and the request after the prompt file's Read result.
A step's tokens are that request's input tokens less the step before's, so the step totals are measured.
Within a step the script sorts every character the step added into the source that put it there:
the request-shape record gives the system prompt and tools, the request's message blobs the launch messages,
and the transcript's own records the later steps, whose blobs Claude Code does not always record.
A source's share of the step's tokens follows its share of the characters,
so a source figure is an estimate within about a tenth;
the step totals are exact.
What the session itself wrote and read in the same turns, such as other files read with the prompt file,
is left out of the setup.

The tallies of turns, tool calls and extra skill loads in sections 1, 3 and 5 count every session of the window,
not only the measured ones.
The prompt-file sections in section 4 come from the measured sessions' Read results and this run's own prompt file,
each section's tokens its characters times its file's tokens per character.

Dollar figures price the cut tokens at the API list price of the role's model, as the spend study did.
A token of the session's own launch messages, skills or prompt is written to the cache once,
then read on each later turn;
a token of the system prompt or tool schemas sits in the prefix that sessions share, and is read on every turn.
The weekly figure multiplies the per-run figure by the window's 407 runs.

## 1. Setup per role

Means of the two sessions measured per role, in tokens, for the roles with 0.03 or more sessions per run.

| role | sessions per run | mean turns | launch | skills | prompt file | setup | setup per run |
|---|---:|---:|---:|---:|---:|---:|---:|
| `code-bouncer-judge` | 1.20 | 6.0 | 15,076 | 2,287 | 17,825 | 35,036 | 42,043 |
| `darn` | 0.98 | 46.9 | 15,384 | 10,467 | 16,212 | 41,827 | 40,990 |
| `code-burler-review` | 1.20 | 21.1 | 15,263 | 10,691 | 2,762 | 28,440 | 34,128 |
| `code-burler-fix` | 1.02 | 29.6 | 15,124 | 10,467 | 3,177 | 28,530 | 29,101 |
| `gate-fixer` | 0.66 | 11.6 | 15,273 | 10,666 | 10,781 | 36,449 | 24,056 |
| `code-bouncer-seed` | 0.89 | 7.0 | 15,051 | 2,353 | 9,109 | 26,321 | 23,426 |
| `describe` | 0.90 | 12.0 | 15,076 | 2,287 | 4,625 | 21,832 | 19,649 |
| `describe-review` | 0.90 | 9.7 | 15,076 | 2,287 | 2,283 | 19,495 | 17,546 |
| `fixer` | 0.30 | 18.8 | 15,302 | 10,701 | 3,706 | 29,434 | 8,830 |
| `arbiter` | 0.37 | 9.1 | 14,498 | none | 8,161 | 22,647 | 8,379 |
| `weaver` | 0.13 | 26.4 | 14,942 | 10,533 | 25,612 | 50,819 | 6,606 |
| `code-bouncer-verify` | 0.27 | 7.9 | 15,101 | 2,353 | 3,936 | 21,207 | 5,726 |
| `fix-reviewer` | 0.16 | 8.7 | 15,297 | 10,766 | 3,019 | 28,776 | 4,604 |
| `conflict` | 0.12 | 10.2 | 16,229 | 10,693 | 3,297 | 29,908 | 3,589 |
| `friction` | 0.11 | 7.9 | 15,036 | 2,287 | 4,137 | 21,309 | 2,344 |
| `discussion-bouncer-judge` | 0.06 | 6.0 | 14,976 | 2,287 | 14,645 | 31,759 | 1,906 |
| `discussion-burler-review` | 0.07 | 22.9 | 15,134 | 6,644 | 2,699 | 24,306 | 1,701 |
| `discussion-burler-fix` | 0.06 | 20.1 | 15,134 | 6,631 | 3,116 | 24,678 | 1,481 |
| `discussion` | 0.03 | 31.6 | 15,250 | 3,484 | 19,003 | 37,589 | 1,128 |
| `plan-bouncer-judge` | 0.03 | 6.0 | 14,936 | 2,353 | 19,183 | 36,284 | 1,089 |
| `plan-burler-fix` | 0.03 | 21.1 | 15,093 | 6,718 | 3,082 | 24,687 | 741 |
| `raddle` | 0.03 | 24.7 | 15,094 | 3,616 | 6,157 | 24,646 | 739 |
| `plan-burler-review` | 0.03 | 39.5 | 15,031 | 6,621 | 2,694 | 24,153 | 725 |
| `discussion-bouncer-seed` | 0.03 | 6.1 | 14,946 | 2,353 | 5,723 | 22,832 | 685 |
| `discussion-bouncer-verify` | 0.03 | 9.2 | 14,946 | 2,287 | 4,088 | 21,171 | 635 |
| **all of the above** | **9.61** | | | | | | **281,847** |

The setup column adds the launch's lym messages and leaves out the session's own work in the same turns,
so it differs from the three columns' sum by a few hundred tokens.
The roles below 0.03 sessions per run add about 1k per run.
`setup.py` prints the measured sessions, their dates, versions and models.

The launch request of most measured sessions reads 6.8k to 11.6k tokens from the cache and writes the rest:
the system prompt and tool schemas, about 9.8k, are a prefix that sessions share,
and everything after them is written again by each session.

## 2. The launch, by source

Every role's launch holds the same sources.
The figures are a code role's, `code-burler-review`, and differ by under a hundred tokens between roles unless noted.

| source | tokens | what a run role uses of it |
|---|---:|---|
| tool schemas: `Agent` 1,690, `Bash` 1,182, `ListAgents` 695, `Read` 680, `Skill` 636, `ToolSearch` 510, `Edit` 351, `Write` 235, two deferred stubs 106 | 6,085 | see section 5: no run role called `ListAgents`; eleven roles never called `Agent` |
| Claude Code system prompt | 2,213 | yes |
| Claude Code agent types listing | 1,618 | runs spawn `fork`, `general-purpose` and `web-fetch` agents; `claude`, `claude-code-guide`, `Explore`, `Plan` and `statusline-setup`, about 770 tokens, no run used |
| lym appended prompt: deny notices 1,123, creel trust 235, subagent passage 197 | 1,555 | yes; the deny notices name every guard, most of which a judge never meets: the judges made three Bash calls in 487 sessions |
| `CLAUDE.local.md` | 1,089 | the batching and edit-round rules yes; its nicknames section, about 180, is for talk with the operator, which no run role has |
| Claude Code environment block | 835 | partly: its scratchpad paragraph tells the session to keep scratch files where lym's prompts forbid them |
| skill listing: scribe 527, other 94, header 22 | 643 | the listed C#, Python, build and handoff skills, about half the scribe lines, no Go hub role uses |
| session context: git status | 305 | marginal; `conflict` carries 1,058, its merge state |
| bypass-permissions note, in the roles launched in that mode | 168 | no: it permits shell edits that lym's edit directive then forbids |
| deferred tool names | 196 | only through `ToolSearch`, see section 5 |
| user's global `CLAUDE.md`, the instruction-file preamble, email, date | 367 | the global file's git rule yes |
| scribe's `SessionStart` hook | 87 | no: it asks for `scribe:conversation`, which 48 run sessions of the week then loaded unasked, 1.2k each |
| lym's skill load request and prompt pointer | 216 | yes |
| **launch request, measured** | **15,263** | |

The arbiter and the tackler preload no skill, so the scribe plugin is off for them:
no skill listing, no hook, 14.5k.
The skill listing names every skill of a plugin that is on,
since Claude Code hides a plugin's single skill only through its claude.ai skill sync.

## 3. Skills per role

| skills | tokens | roles |
|---|---:|---|
| `scribe:prose`, `scribe:code-quality`, `scribe:testing`, `scribe:golang-comments`, `scribe:golang-testing` | 10,331 | `darn`, `weaver`, `code-burler-review`, `code-burler-fix`, `gate-fixer`, `fixer`, `fix-reviewer`, `conflict` |
| `scribe:prose`, `scribe:code-quality`, `scribe:testing` | 6,401 | the Discussion and Plan review and fix seats |
| `scribe:prose`, `scribe:testing` | 3,853 | `plan` |
| `scribe:prose`, `scribe:conversation` | 3,301 | `discussion`, `raddle` |
| `scribe:prose` | 2,073 | the bouncer seed, judge and verify passes, `describe`, `describe-review`, `friction` |
| none | 0 | `arbiter`, `tackler` |

Per skill: `scribe:code-quality` 2,757, `scribe:golang-comments` 2,661, `scribe:prose` 2,106,
`scribe:testing` 1,766, `scribe:conversation` 1,220, `scribe:golang-testing` 1,011.

What each role uses:

- The code roles write, fix or review Go code, its comments and its tests, which the five skills govern.
  The gate fixer's prompt has a section on comment-lint findings,
  which `scribe:golang-comments` and `scribe:prose` govern.
- `describe` writes the change description and `describe-review` checks its prose;
  `friction` writes a note: `scribe:prose` governs all three.
- The bouncer passes write a YAML verdict, a ledger and a focus file whose fields their prompt defines;
  `scribe:prose` governs little of that.
- The Discussion and Plan seats review a decision record or a plan, not code;
  `scribe:code-quality` and `scribe:testing` govern the plan's test and code intent there, so they are partly used.
- Skill text restating a stencil is small.
  `scribe:golang-comments` defers to `scribe:code-quality` by reference rather than restating it.
  `scribe:testing`'s one-test-per-behaviour and prose-assertion rules recur in the Code-Review rubric's test bullets,
  a few hundred tokens, and both are needed: the skill governs what the fixer writes, the rubric what the reviewer flags.

## 4. The prompt files

Sections over 1,000 characters of the largest prompt files, in tokens.
The `Your parent` and `Editing files` sections are shared passages rendered into most roles.

| role | section | tokens | used by the role |
|---|---|---:|---|
| `code-bouncer-judge` | the Code-Review rubric, whole | 6,882 | the prompt states it is there to write the focus file and to read the finding classes; its 4.4k `Also flag` list tells a reviewer what to raise, and the judge reviews nothing |
| `code-bouncer-judge` | the PATTERN index | 5,652 | to weigh a finding that cites a constraint; the judge reads the review files, not the code |
| `code-bouncer-judge` | its own reading order, decision rule and three output files | 3,007 | yes |
| `code-bouncer-judge` | `Your parent` | 1,463 | no judge posted to its parent in the week |
| `code-bouncer-seed` | the Code-Review rubric, whole | 6,393 | to pick the first round's focus dimensions |
| `code-bouncer-seed` | `Your parent` | 1,370 | no seed posted |
| `gate-fixer` | the PATTERN index | 5,641 | partly: a cold fixer of a failing test or lint finding rarely meets a constraint the checks it fixes do not already hold |
| `gate-fixer` | `Your parent` | 1,470 | one of 270 gate fixers posted |
| `gate-fixer` | its own rules, stale-allowlist and loosened-check sections | 1,470 | yes |
| `darn` | Step 4 and its gate-run and measurement rules | 2,968 | yes; the measurement rules only on a task that measures |
| `darn` | the PATTERN index | 5,358 | yes |
| `darn` | `A bug entry` and `The sealed expectation` | 820 | only on a task labelled `bug`, and only when the run seals a drift expectation; both render on every task |
| `darn` | `Your parent` | 1,397 | yes: 120 of 399 writers posted to their parent |
| `arbiter` | `When you hand on`, `What you may change`, `Your rulings` | 3,764 | yes |

`Your parent` renders in full, 3,849 characters, into the judge, seed, verify, gate fixer, writer,
both Burler seats, `describe`, `fixer`, `fix-reviewer` and `conflict` prompts.
Its last 1,485 characters, about 535 tokens, tell a session how to keep a run's decision record when it parents a run;
in the week only writers and arbiters recorded such decisions.
`describe-review` gets the 102-character form for a run with no parent,
and the arbiter the 127-character hand-back form.

Sessions that posted to their parent with `lym creel post` in the week, of all sessions of the role:
`darn` 120 of 399, `fixer` 5 of 124, `weaver` 4 of 51, `code-burler-fix` 3 of 418,
`code-burler-review` 2 of 491, `describe` 2 of 366,
and none of the 487 judges, 362 seeds, 111 verify passes, 66 fix reviewers, 49 conflict sessions and 270 gate fixers.

## 5. Tools each role calls

Calls over the window's sessions, as calls (sessions that called).

| role | sessions | `Agent` | `Bash` | `Edit` | `Read` | `Skill` | `ToolSearch` | `Write` |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| `code-burler-review` | 490 | 1,405 (352) | 6,076 (490) | 216 (105) | 6,100 (490) | 2,452 (490) | 7 (6) | 1,907 (489) |
| `code-bouncer-judge` | 487 | 0 | 3 (3) | 0 | 1,580 (486) | 487 (486) | 0 | 1,458 (486) |
| `code-burler-fix` | 416 | 1,663 (415) | 6,484 (416) | 10,827 (412) | 6,704 (416) | 2,089 (416) | 0 | 2,184 (416) |
| `darn` | 398 | 206 (55) | 13,307 (397) | 12,813 (384) | 4,713 (397) | 2,011 (398) | 22 (19) | 1,188 (393) |
| `describe` | 366 | 0 | 2,286 (366) | 859 (308) | 1,418 (366) | 370 (366) | 0 | 381 (366) |
| `describe-review` | 366 | 0 | 1,888 (366) | 9 (6) | 1,408 (366) | 366 (366) | 0 | 365 (365) |
| `code-bouncer-seed` | 362 | 0 | 696 (362) | 1 (1) | 786 (362) | 364 (362) | 0 | 362 (362) |
| `gate-fixer` | 269 | 0 | 1,418 (269) | 2,067 (265) | 2,100 (269) | 1,354 (269) | 0 | 267 (265) |
| `arbiter` | 149 | 0 | 935 (149) | 2 (2) | 179 (149) | 0 | 0 | 150 (149) |
| `fixer` | 124 | 0 | 1,373 (124) | 389 (116) | 537 (124) | 620 (124) | 0 | 168 (124) |
| `code-bouncer-verify` | 111 | 0 | 348 (111) | 0 | 172 (111) | 113 (111) | 0 | 111 (111) |
| `fix-reviewer` | 66 | 0 | 242 (66) | 0 | 102 (66) | 330 (66) | 1 (1) | 67 (66) |
| `weaver` | 51 | 4 (1) | 908 (51) | 1,640 (50) | 1,118 (51) | 263 (51) | 0 | 250 (51) |
| `conflict` | 49 | 0 | 150 (49) | 125 (49) | 143 (49) | 245 (49) | 0 | 50 (49) |
| `friction` | 44 | 0 | 121 (44) | 2 (2) | 79 (44) | 44 (44) | 0 | 74 (44) |

No run session called `ListAgents`.
`ToolSearch` loaded `Monitor`, `SendMessage`, `TaskStop` and `WebSearch` for a few writers and reviewers.
The eleven roles with no `Agent` call hold 5.9 sessions per run.

Every session carries the same tools:
the per-role `ListAgents` deny was dropped so that every agent keeps the same tool set (`e25dcf344`).
The tool schemas sit in the cached prefix that sessions share,
so a second tool set costs one more cache write of about 9.8k tokens per five minutes it is in use,
and the schema cut itself saves only cache reads.

## 6. The cuts, ranked by tokens saved per run

Tokens per run are the cut's tokens per session times the role's sessions per run, summed over the roles it applies to.
Dollars follow the method's pricing; a week is 407 runs.

| rank | cut | roles | tokens per run | $ per week | what a role could lose |
|---|---|---|---:|---:|---|
| 1 | Deny the `Agent` tool, and with it, untested, its agent listing | the eleven roles of section 5 with no `Agent` call | 19,463 | $26 | a subagent a future prompt asks for; it breaks the one-tool-set rule, so it needs that rule changed |
| 2 | Replace the whole Code-Review rubric with its finding classes and a one-line list of its dimensions | `code-bouncer-seed`, `code-bouncer-judge` | 12,788 | $19 | focus files that name a dimension by its full rubric wording; a judge that reads a finding's class wrongly |
| 3 | Drop the agent types no run uses from the listing: `claude`, `claude-code-guide`, `Explore`, `Plan`, `statusline-setup` | every run role | 7,092 | $19 | nothing a run used this week; a `permissions.deny` entry per type, which Claude Code names for turning off a subagent, may not drop it from the listing, untested |
| 4 | Drop the PATTERN index from the judge | `code-bouncer-judge` | 6,782 | $10 | a judge that accepts a finding a constraint contradicts; the reviewer and fixer still carry the constraints |
| 5 | Deny `ListAgents` in run sessions | every run role | 6,401 | $9 | nothing a run used; the orch keeps it, so run sessions and the orch carry two tool sets |
| 6 | Drop `scribe:prose` from the bouncer passes | seed, judge, verify | 4,885 | $7 | prose rules in a ledger's or focus file's free text |
| 7 | Render the short hand-back form of `Your parent` | judge, seed, verify, gate fixer, `fix-reviewer`, `conflict` | 4,558 | $8 | the ask-and-wait route, which none of these sessions used in the week; incoming mail's trust rule stays in the appended prompt |
| 8 | Drop the PATTERN index from the gate fixer | `gate-fixer` | 3,723 | $7 | a fix that breaks an untested constraint, which the gate would not catch |
| 9 | Leave the git status block out | every run role | 2,809 | $8 | the branch and recent commits, which a session can read with `git`; whether `includeGitInstructions: false` drops the block is untested |
| 10 | Drop the run-parent block from `Your parent` | `code-burler-review`, `code-burler-fix`, `describe`, `fixer`, `weaver` | 1,899 | $6 | nothing: none of them parents a run |
| 11 | Leave the nicknames section out of run worktrees' `CLAUDE.local.md` | every run role | 1,658 | $4 | a nickname an operator's mail uses; the formal names stay |
| 12 | Render `A bug entry` and `The sealed expectation` only when they apply | `darn` | 804 | $5 | nothing on a task they do not apply to |
| 13 | Stop scribe's `SessionStart` hook in run sessions | every run role | 801 | $2 | nothing; the hook is scribe's own, so the change is in scribe, not lym |

Rank 1 includes rank 3 for its eleven roles:
taken together, rank 3 applies only to the other roles, about 2.6k per run.
Ranks 2 to 13 overlap nowhere and sum to about 54k tokens per run, a fifth of the 280k setup, and $104 a week.
The cuts that keep the one-tool-set rule, all but 1 and 5, sum to 48k and $95.

Not ranked, as smaller or not in lym's hands:

- The Discussion and Plan review and fix seats load `scribe:code-quality` and `scribe:testing` for a document review,
  4.4k a session, 0.2 sessions per run.
- A darn run on the `docs` or `research` profile loads the four code skills, 8.0k, for no code;
  such runs were 31 of the 374 darn runs `lym report cost` listed for the spend study's week.
- Claude Code's environment block, bypass-permissions note and deferred tool names, about 1.2k,
  have no setting that removes them.
- The skill load and the prompt pointer are two turns;
  one message carrying both would save a request per session, not context.

## Not covered

- Each role's setup comes from two sessions.
  The launch ranges from 14.5k to 16.2k across all measured sessions, and the prompt file varies with the run's content.
- The Code-Review reviewer reads its two instruction files, the rubric and its lens, after its prompt file;
  those reads are its work here, not its setup.
- No cut was tried in a launch.
  Whether denying `Agent` drops the agent listing, whether a denied agent type leaves the listing,
  and whether `includeGitInstructions: false` drops the git status block are all untested.
- No bench measured output quality with a cut, as the study's scope set.
