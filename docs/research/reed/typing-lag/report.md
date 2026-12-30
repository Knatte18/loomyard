# Typing lag through reed and tmux 3.6

```yaml
date: 2026-12-07
commit: b343282e9
by: reed-typing-lag, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; the fix is left: reed's tmux server gets no systemd scope of its own with a raised CPU weight,
  the agent panes' scopes keep the default weight, and the fix's trial was never made.
```

Typing into a Claude Code session through `lym reed attach` lags visibly on Neve and on OSL-1046,
both on Ubuntu 26 with Plasma 6 on Wayland, Konsole 25.12 and tmux 3.6a.
The operator found no lag in bash in a plain Konsole,
in Claude Code started straight in Konsole,
or in Claude Code under a plain tmux 3.6 server with no config (`tmux -L lagtest new claude`).
This study measures where the time goes.

## Verdict

No option, hook or status job that reed sets adds a measurable delay to a key's echo.
Through a stand-in terminal, reed as it boots, reed with the mouse off,
reed with eight more sessions and reed with its status `#()` jobs removed
all echo a key in a median of 0.5 to 0.8 ms across their measurements, against 1.4 ms for plain tmux.
Every case's range overlaps plain's, and the tails follow the machine's load, not the case.
A key's echo was 1070 bytes under reed, with one measurement at 1074, and 1070 to 1071 under plain tmux.

The measurements point to the hub's tmux server being short of CPU on a busy machine.
Measured: busy sibling panes raise a key's p99 echo time in plain tmux and reed alike,
and the live hub's server waits for CPU in a scope it shares with the hub's work.
Inferred and not measured: that this wait causes the lag the operator feels,
and that the shared scope is why the operator's plain tmux did not lag.
On Neve during the study, the hub's server used 26 % of a core
while reading 7 MB/s, about 4 MB/s of it its panes' output, most of that from three Claude Code sessions at work.
It waited on the run queue for a third of the wall time.
Its cgroup is a Konsole tab scope that it shares with `lym` processes using 1.8 cores,
while the agent panes run in 24 scopes of their own, each at the default CPU weight.
The machine's 1-minute load stood at 11 to 56 on 12 cores.
In the measurement, four hidden windows redrawing like working agents raised a key's p99 echo time
to 90 to 900 ms, in plain tmux and in reed alike.
The operator's plain tmux test had neither busy sibling panes nor a cgroup shared with the hub's work.
Load alone also gives plain tmux long tails:
the test's plain server, outside the hub's scope and with no busy panes,
reached p99s of 216 and 175 ms at load 42 and 43 in the last call.

The fix to make is to give reed's tmux server CPU ahead of the work around it:
start the server in a systemd user scope of its own with a CPU weight above the default,
through the same route reed already takes to put each pane in a memory-capped scope;
see [The fix to make](#the-fix-to-make).
Nothing here measured that fix; its trial is part of it.

## The measurement

The study test was `TestTypingLag` in `typinglag_linux_test.go`, with the pane programs in `typist_test.go`.
Commit `8a7145341` last held both, under `docs/research/reed/typing-lag/`.
It was run by hand, one call per repeat:

```sh
lym gate test --tier 2 --host local ./docs/research/reed/typing-lag -- -run '^TestTypingLag$' -v
```

- **The pane program.** It reads keys in raw mode.
  For each key it redraws its screen the way Claude Code's Ink renderer does:
  inside one synchronized update (mode 2026) it erases the previous frame line by line from the bottom,
  then writes an eight-line frame of status line, input box holding the typed text, mode line and a token line.
  The token is six letters that all change with every key, so the test can find a key's echo in tmux's output.
- **The outer terminal.** A pty 200 columns by 50 rows.
  It sets `TERM=xterm-256color` and `COLORTERM=truecolor`, as Konsole does.
  The test writes a key to the pty master and times it until the read that completes the key's token.
  It answers none of the queries tmux sends, so tmux detects no terminal feature from a reply.
- **Plain.** A tmux server with no config but the test kit's four lines (shell, `exit-empty off` and a marker option),
  with one session running the pane program, attached with `tmux attach-session`.
- **Reed.** A copied fixture hub, the built `lym`, `lym reed add --cmd <pane program> --name typist --focus`,
  and `lym reed attach` on the pty: every option, hook, binding and status job reed sets, as it sets them.
  Reed's status format holds 12 `#()` jobs, three distinct commands:
  `lym slack bar`, `lym beam autonomy-bar` and `lym fabric sync-status`, at `status-interval` 5.
- **The reed variants**, each on the same server and client, each taking one thing away or adding one:
  `reed_mouse_off` sets `mouse off`;
  `reed_sessions` adds eight sessions, so the status line's session loops have a hub's worth to walk;
  `reed_no_jobs` sets the three status-format lines with every `#()` job cut out;
  `reed_busy` and `plain_busy` open four hidden windows running the busy program.
  It redraws a 50-line frame in many colours every 25 ms, 3 MB/s from the four together,
  standing in for the live hub's working agents (below).
- **One repeat** types 200 keys per case, 30 ms after each echo.
  It runs plain, then the reed variants in one order and in the reverse order.
  Then it runs plain again with the reed server down, so a drift over the call weighs on every case alike.
  Each case records the 1-minute load, the server's CPU time, the processes the server started
  and, in the last repeats, the bytes the server read per second.

The gate's time budget re-ran each call once, so each call gave two repeats.
Three calls gave six repeats of the first five cases;
the busy cases came with the last call, in two repeats.
Two earlier calls that tried the test out are not counted.
The machine ran tmux 3.6, not 3.6a.

## Results

Each case's median, p99, maximum and mean echo time, over its measurements,
as the median across measurements with the range in parentheses:

| case | n | load1 | median ms | p99 ms | max ms | mean ms | bytes to echo | server CPU ms |
|---|---|---|---|---|---|---|---|---|
| plain | 12 | 14–51 | 1.39 (0.37–9.29) | 71.48 (17.20–216.08) | 130.11 (46.78–376.77) | 7.21 (1.21–32.65) | 1070 | 90 |
| reed | 12 | 17–54 | 0.53 (0.33–3.11) | 38.86 (4.97–215.20) | 53.43 (6.17–348.90) | 2.90 (0.67–19.56) | 1070 | 85 |
| reed_mouse_off | 12 | 11–51 | 0.61 (0.34–8.39) | 35.86 (6.64–139.04) | 101.07 (12.57–187.86) | 3.90 (0.69–20.49) | 1070 | 85 |
| reed_sessions | 12 | 12–56 | 0.81 (0.42–3.76) | 77.66 (5.59–115.42) | 101.40 (8.71–341.25) | 4.95 (0.73–13.85) | 1070 | 110 |
| reed_no_jobs | 12 | 13–54 | 0.49 (0.34–15.04) | 47.03 (7.58–285.32) | 97.87 (23.48–343.28) | 3.81 (0.65–40.77) | 1070 | 80 |
| plain_busy | 4 | 41–51 | 2.75 (0.94–12.02) | 358.87 (88.86–895.43) | 604.20 (194.02–1299.26) | 28.52 (9.74–63.87) | 1070 | 1445 |
| reed_busy | 4 | 29–55 | 7.12 (1.20–15.72) | 256.34 (175.62–752.75) | 619.80 (444.87–1191.63) | 29.76 (18.61–48.09) | 1070 | 1650 |

- **Reed against plain.** Reed's medians sit at or below plain's, and the ranges of every reed variant overlap plain's.
  Every case had keys of 100 ms and more in some measurement, plain included;
  the worst plain median was 9.3 ms and the worst plain p99, in another measurement, 216 ms.
  The spread follows the load the machine had, which no case controls.
- **The mouse, the sessions, the jobs.** None of the three moves the echo time out of reed's own spread.
  With the jobs, the server reaped 3 to 15 processes per case.
  It read 0.5 to 1.3 MB/s, against 15 to 140 kB/s without them;
  those bytes are the reaped jobs' own reads, which Linux adds to the parent's counters when it reaps a child.
  The server's own CPU time was the same with and without the jobs.
  The stand-in sent no mouse report in any case that ran,
  so `reed_mouse_off` measures only the server's side of the `mouse` option,
  and the test does not log the mode changes the option sends to the client.
- **Busy sibling panes.** Four hidden windows at 3 MB/s raised the server's CPU from about 90 ms a case to 1.2 to 1.9 s.
  They raised the p99 of a key to 90 to 900 ms, in plain and in reed alike.
  tmux parses every pane's output on its one thread, shown or not,
  so a key's echo waits behind whatever pane output came first.
- **What the terminal sees.** A key's echo is 1070 bytes in every measurement but two kinds.
  Plain tmux's first case of each repeat took 1071, and one `reed_no_jobs` measurement took 1074.
  tmux rewrites the frame's lines, not the whole screen, and wraps nothing in a synchronized update
  for a terminal that answered no query.
  The one difference in the modes tmux sets is the mouse:
  reed's attach turns on mouse reporting `?1000h`, `?1002h` and `?1006h`, and plain tmux turns them off.
  Neither turns on any-motion reporting (`?1003h`), so a terminal reports no mouse motion while nothing is pressed.

## The live hub's tmux server

Read on Neve from `/proc` and the cgroup files during the study, without any command to the server:

- **CPU.** In 15 s the hub's server (`lym-loomyard-…`) ran for 3.8 s and waited on the run queue for 5.0 s,
  over 5162 time slices, 0.98 ms of wait per slice on average.
  The quarry hub's server, with few agents, ran for 50 ms in the same 15 s.
- **Pane output.** The server's read counters rose by 125 MB in about 17 s, 7 MB/s,
  in 2.5 million `read` calls, about 50 bytes each.
  Those counters include the reads of every child the server reaped in that window,
  as under [Results](#results), "The mouse, the sessions, the jobs".
  It holds 29 panes.
  The panes' own output was about 4.1 MB/s:
  three Claude Code sessions wrote 3.0 MB/s, 0.84 MB/s and 0.28 MB/s, and every other pane wrote under 1 kB/s.
  No tmux client process was caught connecting in 15 s of sampling every 100 ms.
- **Its cgroup.** The server runs in `app-org.kde.konsole-3016.scope/tab(3037).scope`,
  the Konsole tab it was first started from, at `cpu.weight` 100.
  That scope holds 105 processes: 52 `lym`, 9 `code`, git and the server.
  In 10 s its processes used 17.8 s of CPU.
  `lym gate test`, `lym loom pusher`, `lym beam dobby` and `lym batten step` used the most.
  Its `cpu.pressure` read `some avg10=41.49`: some task in it waited for CPU 41 % of the time.
  The machine's own read `some avg10=53.45`.
- **The agents' scopes.** Each strand pane runs in a `lym-pane-<pid>.scope` of its own, each at `cpu.weight` 100.
  There were 24 of them.
  Panes have run in memory-capped scopes since `10ae7e112`, 2026-11-23.
  Under contention, the systemd user manager shares CPU between sibling scopes by weight,
  so the Konsole scope holding the server's tab scope gets one share among the 59 scopes of `app.slice`.
  The server's tab scope splits that share with that Konsole's other child scopes, such as any other tab,
  and the server competes inside its tab scope with 1.8 cores' worth of `lym` work.
  A plain tmux started from another Konsole tab sits in a tab scope of its own, away from that work.

## tmux 3.5 and 3.6

Read from the tmux change log for changes to what reed sets:

- 3.5 reduced the default `escape-time` to 10 ms.
  Reed does not set it, so reed and plain tmux both have the new default.
- 3.5 ran `#()` jobs through `default-shell`, and 3.5a went back to `/bin/sh`.
- 3.5 revamped extended keys and always requests mode 2 from the outer terminal; plain tmux and reed both do this.
- 3.6 stopped the mouse wheel entering copy mode in the alternate screen.
  It added nicer default second and third status lines; reed sets all three status lines itself.
- 3.6a fixed a buffer overread and an infinite loop in format processing.

None of these makes a key's echo cost more under reed's options than under plain tmux,
and the measurement found no such cost.

## The fix to make

Start reed's tmux server in a systemd user scope of its own, with a `CPUWeight` above the default of 100,
when a session boot finds no server answering.
Reed already starts a transient scope for each pane through the user manager's `StartTransientUnit`,
so the server can take the same route with `CPUWeight` among its properties.
The server then wins the CPU over the hub's `lym` work and over each agent scope
whenever a key or a pane's output wakes it, while it uses little CPU at rest.
Lowering the agent pane scopes' `CPUWeight` below 100 works the same way from the other side,
and keeps a busy agent's tool runs from crowding out the server.

The fix needs a trial before it lands:
read the server's run-queue wait per slice from `/proc/<pid>/schedstat`, as above, before and after, on a loaded hub,
and have the operator type through `lym reed attach` with agents at work.
The server's own parse load stays:
while agents write MB/s, tmux spends its CPU parsing them whether their windows show or not.

## What this does not measure

- **Konsole's paint.** The stand-in reads tmux's bytes and paints nothing.
  The bytes per key differ by a few at most between reed and plain tmux, so the paint should cost the same.
  No measurement here shows that.
- **The terminal's replies.** Konsole answers tmux's queries and the stand-in does not,
  so tmux may turn on features toward Konsole, such as synchronized updates, that it did not turn on here.
- **The tmux 3.4 baseline.** No machine with tmux 3.4 took part,
  so the study cannot say what changed with the move from Ubuntu 24.04.
  The pane scopes, the number of agents and the Claude Code version may each have changed since then too.
- **tmux 3.6a.** The test ran tmux 3.6.
