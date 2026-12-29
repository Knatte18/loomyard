# Where the session, pane and mail code asks too much of its reader

```yaml
date: 2026-12-29
commit: unknown
by: deepen-sessions
status: acted-on
outcome: >-
  Proposals 1 and 2 were built (`one-plan-to-resume-a-session`, `mail-copy-keeps-every-field`);
  the rest was dropped as small or uncertain gain.
```

Build the first two of the three proposals below, and leave the third until the status bar gets its next button.
The first two gather a rule that is written in several places.
In both, a copy that lagged behind has caused a real fault.
Both are small, change nothing the operator sees, and can land in steps.
The study built and ran nothing: it read the code and the changes landed from 2026-11-29 to 2026-12-29.

**Since the study:** proposals 1 and 2 are built:
1 by `ca168616b` (task `one-plan-to-resume-a-session`), and 2 by `30dc7a6df` (task `mail-copy-keeps-every-field`).
What this report says of how a session is continued and of the mail copy describes the code before those landings.
Proposal 3 is not covered by them.

## Conclusion in plain words

**What is hard today.**

- When an agent session is lost, lym continues it in four different ways:
  after a crash, after an account switch, when a check sends the agent back to work, and when a start names an old session.
  Each way works out for itself which conversation to continue, whether another process still has it open,
  and what to write down afterwards.
  Four changes in December had to correct one of these places, or make the same edit in several.
- The mail service deletes its log after seven days, and first copies what is still open into a new file.
  That copy lists every property of a message by hand, twice.
  One forgotten property made answered questions open again after a week.
- A button on the terminal's status bar is described in pieces across four files of one package.

**What would change.**
One place would decide how a session is continued, one place would copy a message, and one entry would describe a button.
Commands, config and stored files stay as they are.

**What it would save.**
A fix to how sessions continue would be made once, where today it is made two to four times.
A new message property that the weekly copy forgets would fail a test before it lands.
A new button would touch one or two files of the package, where the farm button touched four.

## Proposal 1: one plan for continuing a session

**Built** by `ca168616b`.
The gate re-prompt keeps a holder check of its own before the plan, since it is stricter.

**How sure:** strong.

**Files**, all in `internal/shuttleengine`:
`currentsession.go`, `relaunch.go`, `accountrelaunch.go`, `crashresume.go`, and the readers of a session id in
`await.go`, `forktarget.go`, `run.go`, `session.go`, `stepstop.go`, `stop.go` and `wait.go`.

### The problem

A provider can give a resumed session a new id, so a run has several.
A caller must choose among five near-names:
the field `RunState.SessionID` (the id at launch), `currentSessionID` (the newest one named),
`resumableSessionID` (the newest one that took a turn), `sessionIDs` (all)
and `turnedSessionIDs` (all but the newest without a turn).
Picking the wrong one compiles, and it works until the provider changes the id.

To continue a session, a caller must then do these steps in order:
pick the resumable id, refuse if a newer session is still open in a process, bring the transcript over and check it,
decide what a warning means, and set the resume fields of the launch spec.
Four functions do this: `relaunchForReprompt`, `relaunchSpec`, `resumeInterrupted`,
and `checkStartResume` with `resolveResumedSession`.

After the launch, `relaunchForReprompt` and `relaunchUnderAccount` each write the new session into the run's record.
Both must read the earlier ids before that write, and both carry the same comment saying so.

**Example.** `cd98a7a7c` made lym continue the session a run has now, where it had continued the one it was launched with.
It changed 15 production files of the package, `doc.go` files left out.
`fc2d4965c` followed the same day, because usage and fork counts still read one id.
It put the same line, which keeps the earlier ids, into both relaunch functions.

### The change

- A small unexported type holds a run's sessions, read once from its record and events.
  It answers which session the run has now, which one to resume, and which ones it has had.
- One function plans a resume.
  It takes the run's record, its directory and the base spec, and returns a checked spec, a warning, or a refusal.
- One function writes a launched session into the record, including the earlier ids, in the right order.

```text
Before
  gate re-prompt  --> pick id, look for holder, check, set fields --> Prepare       --> write record
  account switch  --> pick id, look for holder, check, set fields --> prepareLaunch --> write record
  crash resume    --> pick id, look for holder, check, set fields --> start
  start by id     --> pick id, look for holder, check             --> start

After
  gate re-prompt  --\                                       /--> launch --> record the launched session
  account switch  ---+--> plan the resume (all four steps) +
  crash resume    ---+                                      \--> start
  start by id     --/
```

Each caller keeps what is its own: when it acts, the prompt it sends, and what it does with a warning or a refusal.

### Evidence from landed changes

| Change | What it had to touch | With the proposal |
|---|---|---|
| `cd98a7a7c` Resume the session a run has now | The id was replaced in 10 files; the check for a newer open session was added at three sites | The rule and the check sit in the session type and the plan; readers that already ask for "now" stay as they are |
| `fc2d4965c` Read forks and usage across all ids | The same earlier-ids line in `relaunch.go` and `accountrelaunch.go`, beside readers and engines | One line in the record function; the readers and engines still change |
| `ca5c3da16` Three faults in relaunch and stop | `launchSpec()` put into both relaunch functions; the re-prompt lacked a reset the account switch had | One base spec for the plan; the reset is shared only if step 4 takes it in |
| `43c4dc4d4` Write only the waiter's own fields | The re-prompt saved the whole record and skipped the check for a stopped run that the account switch made | The re-prompt's fault could not have arisen; the other seven files still change |

### What speaks against it

- The December clean-up looked at the recovery paths and left them, since they share helpers and differ in when each acts.
  This proposal leaves the "when" alone.
  It gathers the choice of session, which `cd98a7a7c` spread over the paths after that study had read them.
- The four sites differ on purpose in places, and a careless merge would lose that; see the risk.
- `fc2d4965c` shows the limit: a change to what is counted still reaches the readers and both engines.

### Risk, and the tests that guard it

The risk is a session that continues in the wrong conversation, or runs twice.
These differences must survive:

- A relaunch treats a warning as a refusal, while a crash resume and a start go on with it.
- A crash resume takes the skills recorded at the first launch.
- The re-prompt leaves `PromptOffset` unchanged on purpose, as `ca5c3da16` explains, while the account switch moves it.
- The re-prompt refuses an engine that cannot name a session's holder.
  Today only the Claude engine can check a resume at all, so the plan refuses the Codex engine either way.
- The re-prompt calls `Prepare` directly, while the account switch goes through `prepareLaunch`.
  The two differ only for a spec with `EndsWithSession`, which is meant for runs nobody waits on.

The guards are `TestCurrentSessionRevival_ResumesTheSessionTheRunHasNow`, `TestStart_ResumesAnInterruptedRunsSession`,
`TestStart_FailedResumeRetriesAsAFreshSession`, `TestWait_UsageLimitSwitchRelaunchesInTheRun`,
`TestWait_RefusedResumeStartsFresh`, `TestGate_RepromptToGoneStrand`
and `TestRun_RecordWritesKeepFieldsAnotherProcessWrote`.

### Steps

1. Add the session type and move the readers to it, with no change in behaviour.
   Paths: `currentsession.go`, `await.go`, `forktarget.go`, `run.go`, `session.go`, `stepstop.go`, `stop.go`, `wait.go`.
   Leave the lookup in `wait.go` that reads the whole events file for its own step, since it ignores the launch offset.
2. Add the resume plan, and use it in the account switch, the crash resume and the start.
   Paths: `currentsession.go`, `accountrelaunch.go`, `crashresume.go`.
3. Move the gate re-prompt to the plan.
   Paths: `relaunch.go`, `gate_test.go`.
4. Write the launched session through one function in both relaunches, with the prompt offset as a named choice.
   Paths: `relaunch.go`, `accountrelaunch.go`, `stop.go`.

A step that shortens `run.go` or `wait.go` also lowers its line count in `cmd/lym/filelength_test.go`.

## Proposal 2: one place that copies a message forward

**Built** by `30dc7a6df`.
The test of every field showed one lost field, the reply mark of pending mail to another hub or machine, which the landing fixed.

**How sure:** strong on the problem and the test, worth trying on the rest.

**Files:** `internal/creelengine/fold.go`, `internal/creelengine/journal.go` and `internal/creelengine/journal_test.go`.

### The problem

The mail service rebuilds its state from a journal, and retention copies open entries forward before it deletes old days.
A new property of a message must be added in five places:
the `Message` type, the `record` type, and the literals in `applyPosted`, `applyCarried` and `carryRecords`.
`applyInbound` and `applyMachineInbound` each hold one more literal for mail from other hubs and machines.
Nothing complains when a place is missed, and the loss shows a week later, after the daemon restarts.

The rule for what is carried is also written twice for outbound mail, queued injects, holds and read marks:
once in `carryRecords` and once in `moveOrigins`.
If the two drift apart, `prune` can delete an entry that was carried.

**Example.** `56ea4496d` fixed answered questions that opened again after a week.
`Replied` and `Unanswered` were set on the message but missing from the copy.

### The change

- One function builds a message from the fields every original record has, and all four literals use it.
- One pair of functions, side by side, turns a message into its carried record and restores it.
  Outbound mail and queued injects get the same pair.
- One function per kind says whether an entry is carried, used by both the copy and the move.
- One test fills every field of a message, carries it, reads it back and compares.
  A field left out on purpose is named in the test.

```text
Before                                          After
  posted           --> literal 1                  posted, inbound, machine inbound --> build message
  inbound          --> literal 2                  carried --> build message, then restore the snapshot
  machine inbound  --> literal 3                  carry   --> snapshot the message
  carried          --> literal 4                  test: every field survives snapshot and restore
  carry            --> literal 5
```

### Evidence from landed changes

| Change | What it had to touch | With the proposal |
|---|---|---|
| `56ea4496d` Keep an unread question settled | Two fields added to the record and to two literals, after the fault | The test of every field fails when the field is first added |
| `035f9901d` Run posts reach the orch as one mail | `Fallback` in three literals and `Marked` in two | `Fallback` in two functions, `Marked` in the pair |
| `e7648c29b` Send Slack only knock-offs, reminders and replies | `TurnReply` in three literals | Two functions, checked by the test |
| `33ee5cfb9` and `64fee3ed7` Accept a reply after a forward | `DeliveredTo` in three literals, once for each kind of outbound mail | One pair; `6b089b36b` has since merged the two kinds |

### What speaks against it

- The number of edits per field falls only from five to four.
  Most of the gain is the test, which could be written alone.
- `6b089b36b` cleaned up the outbound half of this file on 2026-12-28.
  This proposal does not undo it, and covers what that change left.

### Risk, and the tests that guard it

The risk is lost mail.
Some record fields mean one thing on an original line and another on a copy:
`Chase` is a chase's own number on a posted record, and the message's count on a carried one.
The shared builder must therefore take only the plain fields, and leave the rest to the restore function.
The journal's keys and event names must stay as they are, since a running hub reads files written by the older build.
`TestJournal_Fold` and `TestJournal_Retention` guard this today.

### Steps

1. Add the test of every field, against the code as it is.
   It may show another lost field; fix that in the same step.
   Paths: `journal_test.go`, and `fold.go` if a field is lost.
2. Add the builder and the three pairs, and replace the literals.
   Path: `fold.go`.
3. Share the rule for what is carried between the copy and the move.
   Path: `fold.go`.

## Proposal 3: describe a status bar button once

**How sure:** worth trying, and only together with the next change to a button.

**Files**, in `internal/reedengine`: `bar.go`, `bindings.go`, `panebin.go` and `barstate.go`.
`internal/reedcli/barpush.go` fills in the state and stays as it is.

### The problem

A clickable button has its look and its click area in `bar.go`, its state text in `barstate.go`,
and the shell line it runs in `panebin.go`.
In `bindings.go` it has five more pieces:
an option name, a field, a line that fills the field, an entry that pins it and an entry that routes the click.
Its author must know all of these, and that the drawn area and the routed area must have the same name.

**Example.** `a7cb7aaf9` added the farm button and changed all four files, beside `barpush.go`.

### The change

One table entry per button holds its click area, option name, shell line and drawn format.
The bar, the pinned lines and the click routing are all built from the table.

```text
Before   farm button = range + format (bar.go) + compose (panebin.go)
                     + option + field + fill + pin + route (bindings.go)
After    farm button = { range, format, option, line }   -->  bar, pins and routes loop over the table
```

### Evidence from landed changes

| Change | Files of the package it touched for the button | With the proposal |
|---|---|---|
| `a7cb7aaf9` Farm button | `bar.go`, `barstate.go`, `bindings.go`, `panebin.go` | The table entry and `barstate.go` |
| `2b7c69969` Auto button can inherit | `bar.go`, `barstate.go` (a comment), `panebin.go` | The table entry |
| `cbcec9270` Rename the autonomy levels | `bar.go`, `panebin.go` | The table entry |

### What speaks against it

- It gathers code within one package, and no caller outside gets a smaller interface.
- No landed fault was found that came from a missed piece.
- The set of buttons may be settled now, and then the work pays nothing back.

### Risk, and the tests that guard it

The risk is a button that draws but does nothing, or a format an older tmux refuses.
The guards are `TestStatusFormatToggles_TogglesFollowTheFollowButton`,
`TestBindingArgvs_BindsTheFiveAltKeysAndTheStatusClickInTheRootTableOnly`
and the flows against a real tmux in `clientflow_integration_test.go`.

### Steps

1. Put option name, shell line and click area in one table, and build the pins and the routes from it.
   Paths: `bindings.go`, `panebin.go`, `bindings_test.go`.
2. Move each button's drawn format to its table entry.
   Paths: `bar.go`, `bindings.go`, `bar_test.go`.

## Whether it can be built

Yes, all three, with the code as it stands.
Each stays inside existing packages, adds no dependency and changes no stored format, command or config key.
This rests on reading the functions named above and the diffs of the named changes, and not on a trial build.

## What the work needs

- Proposal 1: four small tasks, in order, in `internal/shuttleengine`.
- Proposal 2: two or three small tasks in `internal/creelengine`; the first is worth doing alone.
- Proposal 3: two small tasks in `internal/reedengine`.

The proposals do not depend on each other, and nothing must land before them.
Other work on the relaunch files should land first or wait, since proposal 1 moves the same lines.

## The largest risks

- **A deliberate difference between the four ways to resume is lost.**
  Early sign: a step of proposal 1 needs an existing test's expected result changed.
  Stop there, since no step should change one.
- **Mail is lost or changed in the weekly copy.**
  Early sign: the new test of every field, which comes before any code moves.
- **The plan function grows one switch per caller.**
  Early sign: after step 2 it takes more than one option besides the record, the directory and the base spec.
  Then keep steps 1 and 4 and drop step 3.

## Whether it suits a goal project

Proposals 1 and 2 do; proposal 3 is too small to need one.
These checks can be run:

- The guarding tests named above pass, with no expected result changed.
- The test of every field passes for messages, outbound mail and queued injects.
- In the non-test code of `internal/shuttleengine`, a search finds one function
  that fills `ResumeSessionID` from a run's record, and one that writes `EarlierSessionIDs` into that record.
- A search finds one `Message` literal that is filled from a journal record.

The checks cannot say whether the result is easier to read, so a person should judge proposal 1 after step 2.

## What was not tested

- No test was run and no code was built.
  That every step can land with all tests green is a judgement from reading.
- The "with the proposal" columns are estimates of what each change would have needed.
  The order of the proposals hangs on them.
- Whether the weekly copy loses another field today was not checked by a run; step 1 of proposal 2 answers it.
- Whether anything goes wrong in use because the gate re-prompt calls `Prepare` directly was not tested.

## Looked at and dropped

- **Claude accounts as a module of their own:** of 15 account changes checked, most stayed in the account files already,
  so a move would have saved them no file.
- **One constructor for the runner of a task run:** it would save about one file in each of
  `72bcc63a6`, `f37ab6ea3` and `fb6988314`, no fault from a forgotten setting was found,
  and the clean-up left notifiers and reply probes with the callers on purpose.
- **The mail daemon's verbs across protocol, server and client:** each file holds a few lines with a type of its own,
  and `1087ffa43` added a verb with 6 lines or fewer in each of the three.
- **Locks and lifecycle of the tmux server:** the order of the locks stays inside `internal/reedengine`,
  and no caller outside it has to know it.
- **The many optional abilities of an engine:** the two engines differ for real,
  and folding the abilities together would hide what the Codex engine cannot do.
- **Splitting `wait.go` and `run.go` by size alone:** it moves lines and hides nothing.
- **The long package docs that nearly every change edits:** this is a rule about writing, not about how the code is divided.
- **Tenting and the closed area:** much of the month's history is theirs, but both are removed.
