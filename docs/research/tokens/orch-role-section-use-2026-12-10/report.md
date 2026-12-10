# Which sections of the orch role the orch acted on in one week (2026-12-10)

```yaml
date: 2026-12-10
commit: 0a5334036
by: orch-role-trim, darn writer on claude-opus-5-5
status: acted-on
outcome: >-
  the orch role's main file moved the pull request, the raddle split's approval, a stop's fork,
  benches and Codex, Remote Control and the IDE, and the decision verb's refusals to on-demand files,
  and cut its repeats of the board skills and of its own on-demand files (orch-role-trim).
```

## Question

The orch role's main file, `contracts/orchrole/orch-role.md`, is loaded whole at every orch start.
Which of its sections does an orch act on in most sessions, and which only for a rare event?

## Method

The input is every orch session transcript of the loomyard hub's prime from 2026-12-03 to 2026-12-10:
the six Claude Code transcripts whose opening pointer asks the session to read the orch role.
One of them began on 2026-11-15, so only its entries from 2026-12-03 on are counted.
Fork and subagent transcripts are left out.

`count_sections.py` beside this report counts two things per section:

- actions: an assistant command, file read, agent launch or reply text matching the section's signatures,
  such as `lym batten status` for Investigating a stop or `pr-continue` for A run's pull request;
- triggers: creel mail the section tells the orch how to handle, such as `[run watch]` lines, each mail counted once by its id.

A signature counts a call, not a decision, so a count is a proxy for use, not an exact tally.
A count of zero still says the section's event did not come up in the week.
The refused `lym loom decision add` calls were counted apart, from each call's own result.

Run it from the transcript directory:

```
python3 -I count_sections.py 2026-12-03T00:00 <transcript.jsonl> ...
```

## Counts

"Sessions" is how many of the six sessions show the signal at least once.

| Section | Signal | Count | Sessions |
|---|---|---|---|
| Opening | `lym help index` or a `--help` read | 261 | 6 |
| Side-file list | a read naming a `role-*.md` file | 58 | 6 |
| The autonomy module's mail | `[autonomy]` mails | 216 | 2 |
| The run loop | releases | 176 | 6 |
| The run loop | `lym loom resume` | 90 | 5 |
| The run loop | `lym batten run` | 20 | 2 |
| The run loop | `lym board queue` | 12 | 2 |
| The run loop | `lym batten cancel` | 6 | 2 |
| The run loop | `lym batten pause` or `goto` | 3 | 1 |
| Notices | `[run watch]` lines | 145 | 4 |
| Notices | `[dobby notice]` lines | 127 | 5 |
| Notices | `[batten notice]` lines | 18 | 4 |
| Notices | `[dobby triage]` lines | 16 | 4 |
| Notices | `[dobby chase]` lines | 10 | 2 |
| Notices | `[dobby nudge]` lines | 0 | 0 |
| Investigating a stop | `lym batten status` or `lym loom status` | 112 | 6 |
| Investigating a stop | pane or system-log reads | 16 | 3 |
| Investigating a stop | forks and agents launched | 11 | 3 |
| A run's pull request | `lym loom pr-continue` | 0 | 0 |
| A why on every call | calls carrying `--why` or a `"why"` key | 226 | 6 |
| Knock-offs | `[operator] knock-off` relays | 2 | 1 |
| Knock-offs | halts reading `settle: operator` | 0 | 0 |
| Holding a run | holds | 10 | 3 |
| Holding a run | `lym tender resume` | 13 | 4 |
| A raddle split's approval | raddle approval lines or split-ready relays | 0 | 0 |
| Reaching Slack | posts to the SLACK program | 46 | 5 |
| After landing | mail naming a landing | 238 | 5 |
| After landing | `lym board promote`, of notes and Sketches | 131 | 6 |
| After landing | `land_notice` settings | 4 | 2 |
| After landing | `lym adopt` | 1 | 1 |
| The board | `lym board upsert` | 473 | 6 |
| The board | `lym loom decision add` | 155 | 5 |
| The board | of which refused | 1 | 1 |
| The board | `lym loom decision rule` | 17 | 2 |
| The board | `"parked"` writes | 14 | 3 |
| The board | `lym loom decision replace` | 4 | 3 |
| The board | `"lane"` writes | 2 | 2 |
| The board | a `Decision for <slug>:` note | 0 | 0 |
| Working rules | attach commands given | 140 | 6 |
| Working rules | `lym beam start` or `status` | 90 | 3 |
| Working rules | text naming Codex | 43 | 4 |
| Working rules | `lym fabric add` | 14 | 1 |
| Working rules | IDE opens | 2 | 2 |
| Messaging | `lym creel post` | 332 | 6 |
| Messaging | replies | 184 | 5 |
| Messaging | `lym creel read` or `inbox` | 10 | 6 |
| Messaging | Remote Control | 19 | 1 |
| Messaging | posts to another hub | 13 | 4 |
| Messaging | hold notices | 9 | 3 |
| Notes and orch rules | orch note writes | 2 | 1 |
| Notes and orch rules | handoff writes | 0 | 0 |

The After landing mail count takes every mail whose first line names a landing, so it overlaps the notice rows.

The Codex count is mostly board and chat text about Codex work: one Codex session was launched in the week.
The `lym fabric add` calls all came from one bench in one session.

## Findings

- Most sessions act on the run loop, the notices, Investigating a stop, the why on every call, holding a run,
  Reaching Slack, After landing, the board's decision recording and Messaging's creel posts and replies.
  These stay in the main file.
- No session acted on a run's pull request, a raddle split's approval, a `[dobby nudge]` line or a decision note.
- One session acted on Remote Control and one on a bench's `lym fabric add`;
  two acted on an IDE, and one launched a Codex session.
- One `lym loom decision add` call of 155 was refused,
  so the passages on its refusals during Discussion-Write and Record-Write serve a rare event.
- Knock-off relays are rare, but how a knock-off works is the operator's rule and stays in the main file.
