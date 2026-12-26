# The first goal project: the game Snake in `lyt`

```yaml
date: 2026-12-26
commit: 363a82094
by: snake-goal-trial, darn writer on claude-sonnet-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

**Interim: the trial was still running at 19:03 CET, and the last section says how to take it over.**
Times are CET on 2026-12-26.

The question: does a project go from the operator's interview to a reached goal by itself, and where does a person step in?
So far it went from the approval to the third of its four tasks with no person acting on a run.
People acted before the start, to get the project set up.

## Setup

- `lym` built from `363a82094` with `./deploy-dev`, run against the sandbox hub `lyt`; the default recipe and models.
- `lyt`'s farm turned off, and its stencils and specs synced to the dev build, which does not refresh older copies by itself.
- The dobby, the orch, its session environment and its hooks ran the dev build.
- `glyph-closed-probe` already carried a hold and stayed held.
- Load on 12 CPUs, as 1, 5 and 15 minute averages: 4.8 3.2 2.5 at 16:17, 1.5 2.7 3.5 at 17:27,
  7.9 6.8 5.4 at 17:45, 3.4 7.4 9.1 at 19:02.
  Other hubs ran on the machine at the same time.

## The approved goal

A classic Snake game for the operator's Linux desktop, in its own window with real graphics,
started from the KDE menu or a command, with board size and speeds set in a file in the repository.
A separate Go program reads the running game and steers it through whole games,
and every test runs on a hidden screen.

Budget: 12 hours, 20 run starts, 4 evaluations.
The full checks are in the body of `lyt`'s project `snake`; `lym board goal snake` prints them.

| Check | Kind | What it asks |
|---|---|---|
| M1, M2 | must | the window opens by `make run` and by the installed menu entry |
| M3 | must | `make play`: 20 games in a row, no crash or rule fault, 30 food in one game |
| M4 | must | `make keys`: every key, quick double turns, pause, restart, quit |
| M5 | must | the high score survives a restart and belongs to one board size |
| M6, M7 | must | the config sets size and speeds; a bad value is refused by name |
| M8 | must | nothing shows on the operator's own screen, also when the hidden screen fails |
| S1, S2 | should | 59 frames per second; a clean, smooth look |

## Stages

| Stage | From | To | What it did |
|---|---|---|---|
| Interview released | 16:22 | 16:23 | first questions in the pane after about a minute |
| Interview and approval | 16:23 | 17:25 | record reviewed, goal approved in the pane |
| Gate setup | 17:26 | 17:26 | `lyt:orch` set the `tier0` command to test `snake/` |
| `beam start-goal snake` | 17:27 | 17:29 | project became a beam with auto on, its own dobby and orch |
| Split of the record | 17:29 | before 17:45 | four tasks in a chain: hidden screen, game, connection, player |
| `snake-hidden-screen` | 17:30 | before 19:03 | landed on the beam; one permission dialog, below |
| `snake-game` | | before 19:03 | done |
| `snake-connection` | | | in `Code-Burler-Fix` at 19:03 |
| `snake-player` | | | waits on `snake-connection` |

Used at 19:02: 1 counted hour, 4 runs, 0 evaluations.
The goal was not reached yet.

## Where a person had to step in

Worst first.

1. **The gate setup would not have happened by itself.**
   The project needed its gate command to cover `snake/`, and `lyt:orch` left that as the note `snake-gate-tier0`.
   The operator pointed out that the note would not be picked up, since `lyt`'s prime does not run at full,
   and that a setup step belongs inside the project.
   `lyt:orch` then set the command itself. The note `goal-setup-step-first` proposes the fix.
2. **The installed `lym` overwrote the dev build's stencils and specs.**
   At 16:53:29 `lym ide spawn snake-interview` ran the installed binary from `lyt`'s prime
   (trace `115a8dba0b9fd69d`, commits `c25acd7` and `1b39f3e` in `lyt`'s `_bolt`).
   The orch of the trial's own hub synced the dev build's back at 16:56; the record's review may have read older text.
   It happened again at 17:46:29 (`90ddd89`, `b6af769`), and no later sync was made by 19:03,
   so runs after that may have read the installed build's text.
3. **The writer could not make the interview task.** The stop:
   `a run_settings, profile or account change is refused from the session ly:snake-goal-trial:darn,`
   `which is no orch of the entry's beam; way forward: the operator, the hub orch or the orch of the entry's beam makes the change`.
   The orch ran it. This comes from how the trial was run, not from the project.
4. **`lyt` had to trust the trial's hub.** `creel.trusted_hubs` was set at 17:11 with the operator's yes,
   so that `lyt:orch` could report the approval. It also comes from how the trial was run.

The operator's interview and approval are the steps the design asks of a person.

## A stop that ended by itself

In `snake-hidden-screen` a permission dialog opened at 17:43:29 on this call:

```text
make -s -C snake hidden RUN='bin/snake & bin/send-keys -pid $$! 2s=Up 2.1s=w 3s=Space 3.2s=Enter 4s=Escape; wait $$!'; echo "keys: exit $?"; make -s -C snake hidden RUN='pkill -KILL -f "[k]win_wayland --virtual.*$$(basename $$(dirname $$XDG_RUNTIME_DIR))"; sleep 20'; echo "screen lost: exit $?"
```

`lym` noticed it at 17:44:29:
`Agent lyt:snake-hidden-screen:darn has a permission or input dialog on its pane that lym cannot answer.`
`To answer it, attach to the pane with lym reed attach in the run's worktree.`
`lyt:snake:orch` filed the user note `answer-hidden-screen-dialog` at 17:45:16, and the project was reported standing still.
At 17:45:29 the dialog timed out and Claude Code's built-in check denied the call:
`What was flagged: Claude Code can't be sure it read this command the way the shell will, so it can't rule out a dangerous removal.`
The call removes nothing. The agent went on at 17:45:34, so no person acted and about two minutes were lost.

## Other faults

- `lym shuttle state` read `asking` from 17:43:29 until the turn ended at 17:46:27, though the dialog ended at 17:45:29.
  A `PermissionRequest` line makes an ask signal in `internal/shuttleengine/claudeengine/signals.go`,
  and nothing releases it when the call ends:
  only a turn start, a turn end or an interrupt does (`internal/shuttleengine/sessionstate.go`).
  Filed as `ask-state-outlives-dialog`.
- The dialog notices name a plain `lym reed attach`, which is the installed `lym` in the operator's shell.
- The run read `running` while it waited on the dialog.

## Where the game lies

In `lyt`, on the beam's branch `snake`, under `/home/knatte/Code/lym-test-LYMHUB/snake/snake`.
It had not landed on `main` at 19:03.
`make -C /home/knatte/Code/lym-test-LYMHUB/snake/snake run` opens the game.
The menu entry is installed only after the beam lands, as the note `snake-install-menu` says.
Leave the game in place.

## Taking the trial over

At 19:03 the writer had no background shell and no subagent.
It waited on a post to `ly:orch` that asks for word when the goal is reached, a limit stops the project or it stands still.
Do not poll, and repair nothing before the state of a standstill is recorded.

- Still running in `lyt`: its dobby and orch, the beam `snake` with its dobby and orch, and the run `snake-connection`.
- To restore after the trial: from `lyt`'s prime, `config gate --set farm.enabled=true` with the dev build.
- To settle: the second seed of older stencils at 17:46:29;
  who set `task_account: B` in `lyt`'s beam config at 18:44 and the label `snake` in its board config at 17:33.
- Do not rebuild `.dev-bin/lym` in the trial's worktree without the orch's yes.
- To finish: the stage times and run count, the evaluations, how it ended, the README entry's outcome,
  and the follow-up note `snake-goal-trial-decisions`.
