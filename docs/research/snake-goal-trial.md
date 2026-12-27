# The first goal project: the game Snake in `lyt`

```yaml
date: 2026-12-26
commit: 363a82094
by: snake-goal-trial, darn writer on claude-sonnet-5-6
status: open
outcome: >-
  open; the asking state that outlived its dialog is fixed (77686dfc4, ask-state-outlives-dialog);
  so are the run that read running while it waited on a dialog and the early notice of that dialog (dialog-wait-misreported).
  Also fixed are the installed build writing over a dev build's stencils, the driver's gate resolving to the installed binary
  and the notice naming a plain `lym` (installed-lym-reseeds-dev-hub).
```

The question: does a project go from the operator's interview to a reached goal by itself, and where does a person step in?

It did reach its goal.
The operator approved it at 17:25 on 2026-12-26, and the first evaluation passed every check at 20:45,
with 3 of 12 hours, 6 of 20 runs and 1 of 4 evaluations used.
No person acted on a run of the project after the approval,
but the landing waited for the operator's word, given at 21:18.
People stepped in to get the project set up and to keep the trial's build in place.
The beam landed on `lyt`'s `main` as `ff648cd` at 09:23 on 2026-12-27; the machine hibernated from 21:18 to 09:21.
The operator played the game, and it worked.

Times are CET, on 2026-12-26 unless another date is given.

## Setup

- `lym` built from `363a82094` with `./deploy-dev`, run against the sandbox hub `lyt`; the default recipe and models.
- `lyt`'s farm turned off for the trial and on again after it.
- `lyt`'s stencils and specs synced to the dev build, which does not refresh older copies by itself.
- The dobby, the orch, its session environment and its hooks ran the dev build.
  Two of the run drivers' gates did not, as item 2 under "Where a person had to step in" shows:
  the verdicts of the gates started at 17:46:27 and 19:08:40 came from the installed build `eee484f0cee9`,
  while the drivers that started them ran the dev build.
- `glyph-closed-probe` already carried a hold and stayed held.
- Load on 12 CPUs, as 1, 5 and 15 minute averages: 4.8 3.2 2.5 at 16:17, 1.5 2.7 3.5 at 17:27,
  7.9 6.8 5.4 at 17:45, 3.4 7.4 9.1 at 19:02.
  No sample was taken after 19:02,
  so the load during `snake-player` and the evaluation, where S1's frame rate was measured, is not known.
  Other hubs ran on the machine at the same time.

## The approved goal

A classic Snake game for the operator's Linux desktop, in its own window with real graphics,
started from the KDE menu or a command, with board size and speeds set in a file in the repository.
A separate Go program reads the running game and steers it through whole games,
and every test runs on a hidden screen.

Budget: 12 hours, 20 run starts, 4 evaluations.
The full checks are in the body of `lyt`'s project `snake`; `lym board goal snake` prints them with their evidence.

| Check | Kind | What it asks | Result |
|---|---|---|---|
| M1, M2 | must | the window opens by `make run` and by the installed menu entry | passed |
| M3 | must | `make play`: 20 games in a row, no crash or rule fault, 30 food in one game | passed |
| M4 | must | `make keys`: every key, quick double turns, pause, restart, quit | passed |
| M5 | must | the high score survives a restart and belongs to one board size | passed |
| M6, M7 | must | the config sets size and speeds; a bad value is refused by name | passed |
| M8 | must | nothing shows on the operator's own screen, also when the hidden screen fails | passed |
| S1 | should | 59 frames per second | passed: 60.0 on average, 1 of 790 seconds below 55 |
| S2 | should | a clean, smooth look | passed |

## Stages

| Stage | From | To | Took | What it did |
|---|---|---|---|---|
| Interview released | 16:22 | 16:23 | 1 min | first questions in the pane |
| Interview and approval | 16:23 | 17:25 | 62 min | record reviewed, goal approved in the pane |
| Gate setup | 17:26 | 17:26 | | `lyt:orch` set the `tier0` command to test `snake/` |
| `beam start-goal snake` | 17:27 | 17:29 | 2 min | project became a beam with auto on, its own dobby and orch |
| Split of the record | 17:29 | 17:35 | 6 min | four tasks in a chain |
| `snake-hidden-screen` | 17:35 | 18:09 | 34 min | a window on a hidden screen; one permission dialog, below |
| `snake-game` | 18:10 | 18:29 | 19 min | rules, config files and window |
| `snake-connection` | 18:30 | 19:11 | 41 min | high scores, control socket, key test |
| `snake-player` | 19:12 | 20:21 | 69 min | the player for whole games, the menu entry |
| Evaluation | 20:22 | 20:45 | 23 min | every check tried and passed |
| Final report and approval | 20:44 | 21:18 | 34 min | the operator tried the game and approved the landing |
| Landing on `main` | 09:23 on 12-27 | 09:25 | | after the hibernation |

`lym board goal snake` reads more hours afterwards than the 3 used at the goal, since its count runs on after it.

## Where a person had to step in

Worst first.

1. **The gate setup would not have happened by itself.**
   The project needed its gate command to cover `snake/`, and `lyt:orch` left that as the note `snake-gate-tier0`.
   The operator pointed out that the note would not be picked up, since `lyt`'s prime does not run at full,
   and that a setup step belongs inside the project.
   `lyt:orch` then set the command itself.
2. **The installed `lym` overwrote the dev build's stencils and specs**, with older text, three times.
   - 16:53:29: `lym ide spawn snake-interview` ran the installed binary from `lyt`'s prime
     (trace `115a8dba0b9fd69d`, commits `c25acd7` and `1b39f3e` in `lyt`'s `_bolt`).
     The orch of the trial's own hub synced the dev build's back at 16:56; the record's review may have read older text.
   - 17:46:29 (`90ddd89`, `b6af769`): synced back at 19:04 by the same orch.
     `snake-hidden-screen`, `snake-game` and `snake-connection` may have read the older text.
   - 19:08:42 (`e18e9de`, `9af3b57`): no sync followed,
     so `snake-player` and the evaluation may have read the older text.

   The last two times, a run's driver, itself the dev build, ran the installed binary:
   it starts its gate as the bare command `lym gate test --wait --gate <name>`, which resolved to that binary.
   Trace `a427b5e1fa9fa4ab` shows it at 17:46:29 (gate `darn-write` of `snake-hidden-screen`),
   and trace `e135d081fbc84d22` at 19:08:42 (gate `code-burler-fix` of `snake-connection`),
   both under `_bolt/.lym/log-archive` in `lyt`.
   Every driver gate of the project used the same bare command, but the binary is proven for these two only.
   An agent's own gate call at 19:08:20 in `snake-connection` ran the dev build.
   Filed as `installed-lym-reseeds-dev-hub`.
3. **The writer of the trial could not make the interview task.** The stop:
   `a run_settings, profile or account change is refused from the session ly:snake-goal-trial:darn,`
   `which is no orch of the entry's beam; way forward: the operator, the hub orch or the orch of the entry's beam makes the change`.
   The orch ran it. This comes from how the trial was run, not from the project.
4. **`lyt` had to trust the trial's hub.** `creel.trusted_hubs` was set at 17:11 with the operator's yes,
   so that `lyt:orch` could report the approval. It also comes from how the trial was run.

The design asks three steps of a person:
the interview, the approval of the goal, and the approval of the finished work and its landing.
For the last one, `lyt:snake:orch` filed the user note `final-report-snake` at 20:44,
and closed it at 21:18 because the operator had tried the game and approved the work and the landing.
The operator also decided against the desktop menu entry, so nothing was installed after the landing.

Two config writes in `lyt` came from outside the project's runs:
the trial hub's orch set `task_account: B` at 18:44,
and `lyt:orch` set the label `snake` in `lyt`'s board config at 17:33,
since the split of the record needed a label for everything under `snake/`.

The tasks `goal-project-rules` and `auto-levels-per-beam` take up what the operator settled after the trial.

## A stop that ended by itself

In `snake-hidden-screen` a permission dialog opened at 17:43:29 on this call:

```text
make -s -C snake hidden RUN='bin/snake & bin/send-keys -pid $$! 2s=Up 2.1s=w 3s=Space 3.2s=Enter 4s=Escape; wait $$!'; echo "keys: exit $?"; make -s -C snake hidden RUN='pkill -KILL -f "[k]win_wayland --virtual.*$$(basename $$(dirname $$XDG_RUNTIME_DIR))"; sleep 20'; echo "screen lost: exit $?"
```

`lym` noticed it at 17:44:29:
`Agent lyt:snake-hidden-screen:darn has a permission or input dialog on its pane that lym cannot answer.`
`To answer it, attach to the pane with lym reed attach in the run's worktree.`
`lyt:snake:orch` filed the user note `answer-hidden-screen-dialog` at 17:45:16, and the project was reported standing still
(filed as `dialog-wait-misreported`).
At 17:45:29 the dialog timed out and Claude Code's built-in check denied the call:
`What was flagged: Claude Code can't be sure it read this command the way the shell will, so it can't rule out a dangerous removal.`
The call removes nothing. The agent went on at 17:45:34, so no person acted and about two minutes were lost.

## Other faults

- `lym shuttle state` read `asking` from 17:43:29 until the turn ended at 17:46:27, though the dialog ended at 17:45:29.
  Fixed since (`77686dfc4`, `ask-state-outlives-dialog`).
- The dialog notice names a plain `lym reed attach`, which is the installed `lym` in the operator's shell,
  not the build the hub was running. Part of `installed-lym-reseeds-dev-hub`.
- The run read `running` while it waited on the dialog. Filed as `dialog-wait-misreported`.
- The user note and the standstill report of "A stop that ended by itself" came 13 seconds before the dialog ended.
  Filed as `dialog-wait-misreported`.

## A fault in the game, found by its own tests

The test player found a start-up crash: the signal `SIGURG` interrupts Ebitengine's opening of a gamepad.
It hit 1 of 64 starts by itself and 21 of 40 when provoked, and 0 after the fix.

## Not tried

- A failed check that gives new tasks and a new evaluation.
- A stop at a limit of the budget.

## Where the game lies

On `main` of `lyt`, in `/home/knatte/Code/lym-test-LYMHUB/lym-test/snake`.
The operator starts it with:

```text
make -C /home/knatte/Code/lym-test-LYMHUB/lym-test/snake run
```

It is left in place.
