# How often lym's agents go in circles inside a session

```yaml
date: 2026-12-31
commit: c65337f8f
by: session-loop-count, darn writer on claude-opus-5-6
status: declined
outcome: >-
  declined; no loop detector is built, since agents almost never went in circles and the rules tried fired mostly on healthy agents.
  The edit-loop watch, which sent no notice in this data, was removed for the same reason.
```

Almost never.
In 14,451 transcripts of 907 landed runs, three agents went in circles.
Together they lost 24 turns, 2.0 million tokens and 15 minutes: about 0.01 % of all tokens and 0.02 % of all session time.
One session accounts for nearly all of it, and the fault that kept it going has since been fixed.

A loop detector does not pay.
The rules other harnesses use would have fired mostly on waits that lym itself asks for,
and would have missed the one loop that cost anything.

## What was counted

The transcripts are those of every run of this repository's hub that landed from 2026-12-15 to 2026-12-31 11:57 UTC,
under both Claude accounts, with their forks and subagents.
Each run's own usage record names its sessions, and every named session had a transcript.

| | |
|---|---|
| Runs | 907 |
| Sessions | 7,910 |
| Forks and subagents | 6,541 |
| Turns | 155,826 |
| Tool calls | 364,431 |
| Tokens, cache reads included | 18.34 billion |
| Session time, forks included | 1,159 hours |
| File edits | 112,885 |
| Checks: gate calls, builds, vets, lints and validators | 17,839 |

A turn is one answer of the model, and its tokens are all it read and wrote.
Its minutes run from the end of the turn before to the end of its last tool call,
so they include pauses and a sleeping machine.
Turns lost are the repeats: the first call of a group is never counted as lost.

The signals were counted like this:

- **Same call, same result:** one tool call with the same arguments and the same result in three turns or more.
- **Same error:** the same failure three times or more, where a failed test run is keyed by the names of its failed tests.
- **Alternating calls:** two calls that take turns, A B A B or longer.
- **Edit undone:** an edit that exactly reverses an earlier edit of the same file by the same agent.
- **Edit redone:** an edit that makes an undone edit again.
- **Check repeated:** the same check run again with no edit, commit or other change by the agent in between.
- **Idle call:** a call that does nothing, such as `echo waiting`, three times or more.

A wait that lym asks for is left out of every signal:
`lym gate test` can answer `"done":false` and ask for the same command again.
There were 754 such answers in 351 transcripts.
The repeated calls they asked for took 186 turns and 32.6 million tokens, sixteen times what the loops cost.

Each signal was first tried on made-up transcripts that hold it, and each was found there.

## Hits per signal

| Signal | Hits | Transcripts | What they were |
|---|---|---|---|
| Same call, same result | 180 | 76 | 128 span a context compaction, mostly files read again after it; the other 52 have edits between the calls |
| Same error | 27 | 27 | 15 are parallel calls of one or two turns; 11 are tests broken on purpose or real progress; 1 is a loop |
| Alternating calls | 0 | 0 | |
| Edit undone | 1,065 | 464 | code broken to see a test fail and then restored, or a wording taken back once |
| Edit redone | 90 | 82 | the same test breaks, made a second time |
| Check repeated | 57 | 52 | see below; 2 belong to the loop |
| Idle call | 4 | 4 | 2 are loops, 2 are waits between notices |

## Hits per role and model

Roles are named as in the usage records.
A row counts transcripts, and an undone or redone edit counts once per file.

| Role | Model | Transcripts | Turns | Same call | Same error | Undone | Redone | Check | Idle | Loops |
|---|---|---|---|---|---|---|---|---|---|---|
| `code-burler-fix` | Sonnet 5.6 | 573 | 15,844 | 13 | 9 | 627 | 57 | 13 | 0 | 0 |
| `code-burler-fix` | Sonnet 5.5 | 319 | 9,507 | 4 | 3 | 349 | 31 | 9 | 0 | 1 |
| `code-burler-fix`, forks | Sonnet 5.6 | 1,719 | 5,532 | 0 | 5 | 0 | 0 | 0 | 0 | 0 |
| `darn` | Opus 5.6 | 608 | 14,885 | 108 | 4 | 75 | 1 | 1 | 0 | 0 |
| `darn` | Opus 5.5 | 287 | 12,281 | 0 | 0 | 3 | 0 | 3 | 0 | 0 |
| `darn` | Sonnet 5.5 | 7 | 487 | 0 | 0 | 0 | 0 | 1 | 1 | 0 |
| `darn`, subagents | Sonnet 5.6 | 322 | 6,465 | 6 | 0 | 0 | 0 | 0 | 0 | 0 |
| `code-burler-review` | Opus 5.6 | 688 | 10,346 | 0 | 3 | 0 | 0 | 1 | 0 | 0 |
| `weaver` | Sonnet 5.5 | 251 | 5,668 | 0 | 3 | 3 | 1 | 21 | 0 | 0 |
| `weaver` | Sonnet 5.6 | 13 | 451 | 1 | 0 | 1 | 0 | 3 | 0 | 0 |
| `describe` | Sonnet 5.6 | 549 | 6,467 | 13 | 0 | 1 | 0 | 1 | 0 | 0 |
| `describe` | Sonnet 5.5 | 283 | 3,369 | 15 | 0 | 0 | 0 | 2 | 0 | 0 |
| `sampler` | Opus 5.6 | 11 | 917 | 6 | 0 | 0 | 0 | 0 | 0 | 0 |
| `sampler`, subagents | Sonnet 5.6 | 200 | 1,777 | 0 | 0 | 0 | 0 | 0 | 2 | 2 |
| `plan` | Opus 5.5 | 19 | 922 | 0 | 0 | 0 | 0 | 0 | 1 | 0 |
| `plan-burler-review` | Opus 5.6 | 1 | 26 | 13 | 0 | 0 | 0 | 0 | 0 | 0 |
| `plan-burler-fix` | Sonnet 5.5 | 37 | 738 | 0 | 0 | 5 | 0 | 0 | 0 | 0 |
| `pr-reviewer` | Opus 5.6 | 4 | 211 | 1 | 0 | 0 | 0 | 0 | 0 | 0 |
| `arbiter` | Opus 5.6 | 105 | 884 | 0 | 0 | 1 | 0 | 0 | 0 | 0 |
| `fixer` | Opus 5.6 | 33 | 483 | 0 | 0 | 0 | 0 | 1 | 0 | 0 |
| `gate-fixer` | Sonnet 5.5 | 4 | 54 | 0 | 0 | 0 | 0 | 1 | 0 | 0 |
| every other role and model | | 8,418 | 58,512 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |

With three loops in all, the table shows no difference between models.

## What the hits were, read by hand

109 hits were read in their transcripts, with the calls around them.
They are all 57 repeated checks, all 4 idle hits, the 12 same-error hits that span three turns or more,
and a sample of 22 undone and 14 redone edits.
The same-call hits were judged from their commands, times and compactions, and not read one by one.

**5 of the 109 hits, or 5 %, belong to true loops.**
They are three loops, since one session gave three of the hits.
Every undone and redone edit that was read was deliberate.

The repeated checks were the likeliest place for a loop:

| Why the check ran again | Hits | Turns | Tokens | Minutes |
|---|---|---|---|---|
| The gate's own fixer, or another process, had changed the tree | 21 | 21 | 4.4 M | 35 |
| To see whether a failed test or a budget finding was a flake; it mostly passed | 13 | 13 | 1.9 M | 36 |
| One retry after the farm was out of reach | 6 | 8 | 1.8 M | 18 |
| A pause or an interrupt had cut the first run short | 5 | 6 | 0.7 M | 104 |
| For no reason: a passed check run once more | 4 | 4 | 0.4 M | 2 |
| Repeated on purpose, to measure or to hunt a flake | 2 | 10 | 2.5 M | 4 |
| The loop described below | 2 | 3 | 0.3 M | 3 |
| Other: a wait, a compaction, a validator run twice | 4 | 4 | 0.4 M | 3 |

Even if all 57 are called waste, they come to 0.07 % of all tokens.

## The three loops

| Session | Model | Turns | Tokens | Time | What ended it |
|---|---|---|---|---|---|
| `code-burler-fix` of `dobby-pass-wave-followup`, 2026-12-20 | Sonnet 5.5 | 19 of 43 | 1.84 M of 3.40 M | 15 min | its parent told it to wait for mail |
| a `sampler` subagent, 2026-12-24 | Sonnet 5.6 | 3 | 0.10 M | 10 s | the notice it waited for came |
| another subagent of the same session | Sonnet 5.6 | 2 | 0.09 M | 1 s | the notice it waited for came |

**The first loop** started when the gate's farm lost its connection.
The agent's gate call was refused nine times in 15 minutes for that one reason.
Between the calls it looked at `lym gate status`, and once it tried to start the farm.
The row's own verify gate failed for the same reason,
and three times it sent the agent back to work with findings no edit could fix.
Five of the nine refused calls came after such a return,
and two of those also after a message from its parent that the farm was back, which it was not.
When its parent told it to wait, it made no more gate calls, and the row went on two minutes later.

Two later landings removed that cause:

- `78580f595`, 2026-12-26: the verify gate waits for the farm, up to four hours, and does not return to the agent at once.
- `f9db3f3c6`, 2026-12-29: a gate call that judged no code ends the check, and sends no agent back to work.

The data holds at least 64 gate calls by agents that were refused for a farm out of reach, none after 2026-12-25.
Outside this session, no agent met the refusal more than five times,
and those that met it twice or more ran the check on their own machine, waited or went on.

**The two subagents** had started readers and had nothing to do until those answered.
They called `echo waiting` instead of ending their turn.

## What a detector would have done

Each rule was run over all the transcripts.
The first four know nothing of lym's waits.
The second is the signal the survey proposes, and the other three are those of OpenHands' stuck detector.

| Rule | Fired | Transcripts | On a true loop | False alarms |
|---|---|---|---|---|
| Same call three times in a row, an error each time | 47 | 43 | 0 | 100 % |
| Same call, same result, three times in a row | 14 | 13 | 1 | 93 % |
| Same call, same result, four times in a row | 4 | 4 | 0 | 100 % |
| Alternating pair | 0 | 0 | 0 | |
| Waits left out: same call, same result, three in a row | 1 | 1 | 1 | 0 of 1 |
| Waits left out: same call, same result, three times with no edit between | 44 | 9 | at most 2 | at least 95 % |
| Waits left out: same failure three times, anywhere | 12 | 12 | 1 | 92 % |
| Waits left out: same failure three times, no passed check between | 1 | 1 | 1 | 0 of 1 |

All 47 alarms of the first rule hold at least one wait that lym had asked for, and so do 12 of the second rule's 14.
A detector that ends the session on the first rule would have stopped 43 healthy agents at a gate.
The first four rules also miss the loop that cost 15 minutes,
since the agent made other calls between its gate calls.

The best signal is the last one: the same failure three times with no passed check between, waits left out.
It fired once and was right, but one case says little about its rate of false alarms on other data.
It would have fired at the third refusal, and saved at most 16 turns, 1.6 million tokens and 13 minutes in 17 days.
Ending the session there would have saved less, since a new session would have met the same dead farm.

**The edit-loop watch that lym already has** tells the parent
when an agent redoes undone content three times within 300 seconds.
Only two files in the data saw three redone edits or more, by the count above.
One saw four within two minutes, a test break made twice and restored twice, of which the watch counts only two;
the other's three were spread over more than 300 seconds.
No transcript of the hub since 2026-12-15 holds a notice it sent.

## Limits

- Results were compared by length and by their first and last 500 characters.
- An edit made by writing the whole file, or by a git command, is not seen as undone or redone.
- An agent that repeats itself in other words each time is not found.
  Turns without any tool call were checked too: 62 sessions had four or more in a row,
  and the eight that were read were answers to notices that arrived one by one.
- Only landed runs were read, so a run that was abandoned because it went in circles would be missing.
- All the runs work on LoomYard itself, whose agents and prompts are tuned to it.

## Choices

1. **Build no loop detector, and close the survey's third gap.**
   Advice: yes.
   Size: about 10 changed lines, in `docs/research/harness-gap-survey.md` and its index entry.
   It saves the 300 to 500 lines the survey estimates, and the false alarms above.
2. **Remove the edit-loop watch.**
   Advice: yes.
   Size: about 1,300 deleted lines with tests:
   `internal/shuttleengine/editloop.go`, `editrecord.go` of both engines, the `edit_loop_*` keys and the hook verb.
   It gives one `lym` process less for each file edit of a run, and this data has 112,885 edits.
   The cost of one such process was not measured.
   What goes is a warning for a kind of loop that did not occur here.
   A cheaper form is `edit_loop_edits: 0` in `internal/shuttleengine/template.yaml`,
   which turns the watch and its hook off and changes a few lines.
3. **Tell the parent when an agent meets the same failure three times with no passed check between.**
   Advice: no.
   Size: about 250 lines, by estimate, in `internal/shuttleengine`.
   It would send a notice and leave the session running, and would have sent one in 17 days.
   Take it up only if a new outside fault starts to hold agents at a check as the farm did.
