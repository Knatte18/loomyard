# tmux polling against tmux control mode

```yaml
date: 2026-12-07
commit: a76e88ffd
by: tmux-control-mode-probe, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; the control-mode client was advised against, and the two cheaper cuts are neither made nor turned down:
  the orch watcher still polls every 2 s, and reed still reads the bindings stamp with a tmux call of its own.
```

lym drives tmux with one short-lived `tmux` client process per command,
and it learns what panes do by asking tmux on timers.
It never uses tmux control mode (`tmux -C`), where one long-lived client receives events as they happen.
This study counts the timed reads from the code and measures what they cost against one control-mode client.
It also reads psmux's documentation and source for its control-mode support.

## Verdict

A control-mode client per hub server would not pay for its cost alone.
In the measurement, the polling arm started 252 tmux processes in 50 s for 0.65 to 0.73 s of client CPU,
1.3 to 1.5 percent of one core.
The control client used 2 to 3 ms.
The tmux server's own CPU was 170 to 180 ms with polling and 140 to 200 ms with the control client.
The two arms' ranges overlap, and the server's load comes mostly from the panes' output.
Against those savings stand a long-lived client per session to supervise and reconnect,
and a stream to parse.
That stream carried 3.3 times the bytes the polling arm read, a ratio that grows with how much the panes print.

Control mode pays where something needs the panes' events:
a graphical front end that draws panes, or a reaction faster than the 2 to 10 s that a timer leaves.
Two plain levers cut more of the polling at less cost; see [Cheaper levers](#cheaper-levers).

## Timed tmux reads, from the code

Every tmux command lym runs is a fresh `tmux -L <hub server>` process,
run by `TmuxCmd` in `internal/reedengine/overlay.go`.
No code uses `-C`, `pipe-pane` or `wait-for`.
reed sets two hooks with `set-hook`, neither on Windows, and neither reads anything for lym:
one clears a window's unseen mark when the window is selected (`internal/reedengine/windowsize.go`),
and one lays a shared window out evenly again when it is resized (`internal/reedengine/ownwindow.go`).

Most timed reads go through reed's status read, `(*Engine).Status` in `internal/reedengine/lifecycle.go`.
It takes reed's operation lock and runs six tmux processes:

1. `display-message -p "#{@lym_bindings_build}"`, the bindings stamp.
   A `lym` built with no VCS stamp skips it; the installed one has a stamp.
2. `has-session -t =<session>`.
3. `display-message -p -t =<session>: "#{session_id}|#{pid}|#{session_created}"`, the pane generation.
4. `list-panes -s -t =<session> -F "#{pane_id} #{window_id}"`, the shell window lookup.
5. `list-panes -t <window> -F <pane list format>`.
6. `list-panes -s -t =<session> -F <window pane format>`.

A pane capture runs the status read's six calls, the last three through its pane check, plus `capture-pane`,
seven processes.
Setting or clearing a pane's wait mark runs the same six plus two `set-option -p` calls, eight processes.

| Caller | Process | Interval at the defaults | tmux processes per read | tmux processes per minute |
|---|---|---|---|---|
| A run's wait loop, liveness check (`internal/shuttleengine/liveness.go`) | the run's `lym` | every 10th tick of 1 s: `shuttle.poll_interval_ms` 1000, `shuttle.liveness_every_n_polls` 10 | 6, a status read | 36 per strand |
| The orch watcher (`internal/orchengine/watchloop.go`) | `lym orch watch` | 2 s, `orch.poll_interval_ms` | 6, a status read | 180 per orch |
| The watchdog's memory watch (`internal/reedcli/oomnotice.go`) | `lym reed watchdog` | 5 s, doubling to 60 s while quiet | 6, a status read | 6 to 72 per session |
| The watchdog's pane-title repair (`internal/reedengine/namerepair.go`) | `lym reed watchdog` | 10 s, doubling to 60 s | 5 | 5 to 30 per session |
| The watchdog's session discovery (`internal/reedcli/watchdog.go`) | `lym reed watchdog` | 5 s, doubling to 60 s | 1, `list-sessions` | 1 to 12 per hub |
| Creel delivery probe (`internal/creelengine/deliver.go`) | the creel daemon | 1 s, doubling to 8 s, while mail waits | 1, `list-panes -a` | 7 to 60 per waiting receiver |
| Creel sweep (`internal/creelengine/sweep.go`) | the creel daemon | 30 to 50 s, while a sweep is needed | 1, `list-panes -a` | 1 to 2 per hub |
| tmux status bar (`internal/reedengine/bar.go`) | the tmux server | `status-interval` 5 s | none; 3 `lym` processes | 36 `lym` processes per hub |

A run's wait loop reads tmux on no other tick while its agent works.
Two of its waits add reads, read from the code and not measured:

- A gated run whose gate entry is pending evaluates the gate every 5 s.
  Each evaluation sets and clears the wait mark, 16 tmux processes, so about 190 a minute per pending entry.
- A run held for a reply captures its pane on each 5 s probe once two probes found no reply, about 84 a minute.

The orch watcher's 2 s status read is the largest steady caller.
In a hub with one orch and three running agents, it makes 180 of about 300 tmux processes a minute.

## Measurement

The study test is `TestPollingAgainstControlMode`, at tier 2.
It starts a hermetic tmux 3.6a server with one session: four strand panes above one idle shell pane.
Each strand pane rewrites a 120-byte status line ten times a second, standing in for an agent's terminal UI.
The test ran only by hand, one run per call, each on a fresh server after a 3 s warmup.
Commit `81f3798b9` last held this study's test, under `docs/research/reed/tmux-control-mode-probe/`.

The four runs were `poll_1`, `control_1`, `poll_2` and `control_2`, in that order.

- **Polling arm.** The first strand stands for the orch and the other three for running agents.
  The arm replays the reads of the table above at their default intervals, each as a fresh tmux process.
  The orch watcher reads status every 2 s, and each agent reads status every 10 s, the agents 3 s apart.
  The watchdog's three reads run once in the window, at their 60 s ceiling.
  The status read's six calls carry lym's own targets and formats.
- **Control arm.** One `tmux -C attach-session` client reads the session for the same window.
  It subscribes with `refresh-client -B` to the facts a status read lists:
  each pane's `#{pane_dead} #{pane_pid} #{pane_title} #{pane_current_command}`.

The window is 50 s, not the 60 s first planned.
A test package's time budget is 60 s per run, and a 60 s window with its warmup and setup ran past it.
Each call would then have run its arm a second time and failed.
At 50 s each call ran in 53 s.

Each row is one run on Neve, the machine's other load running beside it:

| Run | tmux processes | Client CPU | Server CPU | Bytes read | Sum of call wall time (longest call) | Control notifications |
|---|---|---|---|---|---|---|
| poll_1 | 252 | 648 ms | 170 ms | 86,021 | 0.752 s (6 ms) | |
| poll_2 | 252 | 729 ms | 180 ms | 86,021 | 1.031 s (106 ms) | |
| control_1 | 1 | 3 ms | 200 ms | 286,510 | | `%output` 1933, `%subscription-changed` 5, `%begin` and `%end` 2 each, `%session-changed` 1, `%exit` 1 |
| control_2 | 1 | 2 ms | 140 ms | 288,730 | | `%output` 1948, `%subscription-changed` 5, `%begin` and `%end` 2 each, `%session-changed` 1, `%exit` 1 |

- The 252 processes are the schedule's count:
  25 orch status reads and 15 agent status reads of 6 calls each, and 12 watchdog calls.
  Per minute that is about 300 tmux processes and 0.8 to 0.9 s of tmux client CPU.
- A tmux call took 3 to 4 ms of wall time and about 3 ms of CPU; the longest took 106 ms.
  The test measured neither the fork in the caller nor what lym adds around a status read,
  its operation lock and its state file reads.
- The server's CPU overlaps between the arms.
  A run with no reader, which would show the share the panes cause alone, was not part of the study.
- The control client read every line the panes printed, about 5.7 KB/s here.
  `%subscription-changed` came once for each of the five panes at the start;
  no subscribed value changed during the window.

## What control mode would replace

A control client sees one session: tmux sends it `%output` for the panes of the session it is attached to.
A hub server holds one session per worktree,
so a client per hub server is a client per session, or one that switches between sessions.
The study attached to one session and did not measure a client that switches.

Each part of the status read has a control-mode stand-in:

- Pane death, pane pid, title and current command: a `refresh-client -B` subscription,
  which tmux checks at most once a second.
- Panes and windows that appear or go: `%window-add`, `%window-close` and `%layout-change`,
  and `%unlinked-window-*` for windows of other sessions.
- The pane generation, which tells a restarted server: the client's `%exit` and its loss of the connection.
- The session check: `%sessions-changed` and `%session-changed`.
- The bindings stamp is lym's own option and changes only when lym sets it, so a long-lived reader reads it once.

The client then has to stay attached.
It is one more process per session to start, watch and reconnect after `%exit`,
and a reconnect has to read the state afresh, since events from the gap are lost.

## What a graphical front end would need

A front end that draws panes from control-mode events needs:

- A terminal emulator per pane: `%output` carries the pane's raw bytes, octal-escaped, not a rendered screen.
- The starting screen of each pane at attach: `capture-pane -e -p -t <pane>` through the client,
  its reply between `%begin` and `%end`.
- Geometry from `%layout-change` and the window events,
  and its own size told with `refresh-client -C <width>,<height>`.
- Flow control: `refresh-client -f pause-after=<seconds>`.
  A pane that prints faster than the front end draws is then paused with `%pause` instead of the client being dropped,
  and its output arrives as `%extended-output`.
- Input sent back as `send-keys` commands on the same client.
- One client per session it shows, by the one-session rule above.

## psmux

psmux is the multiplexer lym runs on Windows.
Its documentation, `docs/control-mode.md` and `docs/iterm2-control-mode.md`, and its source say it supports control mode,
with gaps.
They were read at commit `05764f18` of <https://github.com/psmux/psmux>, version 3.4.0.
Nothing of it was run here.

- `-C` and `-CC` are both accepted (`src/main.rs`), and `-CC` carries the iTerm2 opening sequence.
- `format_notification` in `src/control.rs` emits `%output`, `%message`,
  `%window-add`, `%window-close`, `%window-renamed`, `%window-pane-changed` and `%layout-change`.
  It also emits `%session-changed`, `%sessions-changed`, `%session-renamed`, `%session-window-changed`,
  `%client-detached`, `%client-session-changed`, `%paste-buffer-changed`, `%paste-buffer-deleted`,
  `%pane-mode-changed`, `%exit`, `%pause`, `%continue`, `%extended-output` and `%subscription-changed`.
- By default psmux runs one server per session, so it has no `%unlinked-window-*` notifications
  and a psmux hub has a server per session.
  At that commit an opt-in shared mode, `PSMUX_SERVER_MODE=shared` or `set -s server-mode shared`
  (`src/server/shared/mod.rs`), holds a namespace's sessions in one server.
  The study did not examine that mode further, nor what a control client sees in it.
- `refresh-client -B`, `-f pause-after`, `-A '%<pane>:continue'` and `-C` work in control mode.
  `-A ...:pause` is accepted and does nothing.
- Control mode runs a subset of commands: `capture-pane`, `set-hook` and `wait-for` are in it, `pipe-pane` is not.
  A control client's `wait-for` that would block is dropped instead.
- A client has no output buffer of its own:
  without `pause-after`, a client that does not read for 5 s is disconnected.
- On Windows the console host consumes the alternate-screen sequences, so a pane always reads as the primary screen.

lym's earlier Windows study used psmux 3.3.4, older than this source; which of these that version had was not checked.

## Cheaper levers

These cut the polling without a long-lived client:

- The orch watcher reads reed's status every 2 s,
  60 percent of the tmux processes of a hub with one orch and three agents.
  A longer `orch.poll_interval_ms`, or a lighter presence check than the full status read, cuts the most.
- The bindings stamp read runs on every reed operation, one process in six of a status read.
  A long-lived process that kept the stamp it last read would drop most of these reads,
  at the cost of seeing later when another `lym` binary pins its own bindings.
