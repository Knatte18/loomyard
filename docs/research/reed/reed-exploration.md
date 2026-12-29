# reed — hands-on tmux exploration log (tmux on Windows)

```yaml
date: 2026-06-12
commit: 102e393b4
by: unknown
status: acted-on
outcome: >-
  lym's tmux module was built on the findings (`361407b36`):
  it hosts each agent in a pane and starts its `claude` without the inherited Claude Code variables,
  while the worktree columns and the rendered `window_layout` string are not in the built module.
```

Empirical evidence behind the `reed` module,
which lives in `internal/reedengine`, `internal/reedengine/render` and `internal/reedcli`.
For the package documentation see [overview.md#modules](../../architecture/overview.md#modules).
The exploration asks:

- what tmux supports in practice with Claude Code,
- how Claude attaches and resumes inside panes,
- what the harness owns versus what reed must own,
- what a minimal v1 is.

This file is the committed log;
the `internal/reedengine` package documentation is the as-built reference that draws from it.
The built reed differs from this log:

- each placed strand gets a window of its own, a group window or the overview, with no worktree columns;
- reed renders no `window_layout` string, and the only layout it issues is the even layout of a group window;
- `lym reed attach` attaches the operator's terminal in place and pops no window;
- the Claude engine, not reed, passes `--session-id`.

All probes use an isolated tmux server (`tmux -L lyxprobe …`), so the operator's real session is never touched.
Scratch scripts live in `.scratch/reed-probe/` (gitignored).

Environment (verified 2026-06-11):
- tmux **3.3.4** (via tmux on Windows)
- pwsh **7.6.2** (resolved via PATH;
  a WindowsApps alias stub also exists)
- claude **2.1.173**, native install first on PATH
- node **not required** (claude runs from the native Bun binary;
  Loomyard is Go, tmux is Rust-based/C on Windows port)
- tmux's default shell on this box = PowerShell 7

---

## Landed decisions

1. **Layout grunnform: columns.**
   One full-height vertical column per worktree.
   Rows rejected (4 rows @ ~16 high = unusable).
   4 columns @ ~69 wide acceptable;
   3 @ ~91 comfortable.
2. **A `Column` is a self-owned subtree object** (worktree + x-offset + width + ordered panes).
   v1: one pane per column.
   v2: the same column gets extra panes stacked downward (dispatched agents).
   v2 needs no architectural change.
3. **reed computes the layout itself (layout-string renderer), not presets.**
   `even-horizontal` flattens vertical sub-stacks,
   so once a column owns an internal stack, reed must render the `window_layout` string directly.
   The tmux layout checksum is verified and reproducible in Go.
4. **Orchestrator/hub = its own tmux *window*, not a column** — keeps the worktree overview at fewer, wider columns.
5. **Overflow and orchestrator-switch use tmux *windows* inside ONE attached client.**
   Not WT tabs, not multiple tmux clients.
   `Ctrl+b` switches.
   This is the only "tab" mechanism reed can drive without client-mirroring, smallest-wins, or WT-quoting fragility.
6. **Loomyard never owns OS window management.**
   Popping ONE maximized window attached to a session is fine and reliable (`lym reed attach`).
   Precise multi-window docking and WT multi-tab launching are brittle → best-effort, not core.
   reed is host-agnostic;
   tmux auto-resizes to the attached client.
7. **Crash recovery via native `claude --resume` — works, given env hygiene.**
   reed assigns each pane `--session-id <uuid>` at launch and records it (+ worktree + layout) in local-state.
   After a crash `lym reed resume` rebuilds the layout and runs `claude --resume <session-id>` per pane.
   **The one requirement:** strip the inherited Claude-Code parent-session env before launching claude in a pane.
   The prime culprit is `CLAUDE_CODE_CHILD_SESSION=1`.
   Also strip `CLAUDECODE`, `CLAUDE_CODE_SESSION_ID`, `CLAUDE_CODE_ENTRYPOINT` and `CLAUDE_CODE_SSE_PORT`.
   When claude inherits them, it treats the pane as a nested child and **suppresses transcript writing** → empty resume.
   **This is the common path, not an edge case:**
   the primary use is *claude itself running `lym` to spawn reviewers/implementers*,
   so Loomyard is normally launched from inside a Claude Code session and inherits these vars.
   Loomyard (Go) is the chokepoint → spawn the tmux server with a sanitized `exec.Cmd.Env`.
   Agent panes spawned later inherit a clean-started server's env,
   even when the spawning `lym` call came from a poisoned claude.
   Per-launch clear in the pane is the verified fallback.
   reed's `capture-pane` journal is then **optional** belt-and-suspenders, not the primary resume mechanism.

Open sub-decisions:

- window naming;
- whether the orchestrator is always isolated or only on overflow;
- reflow on worktree add/remove (re-render);
- stable column ordering across syncs;
- exact journal format + cadence + how much scrollback to re-inject on resume (full vs summary).

---

## Verified findings

### Core scripting contract
- **send-keys + capture-pane: reliable.**
  Clean round-trip to a detached pane targeted by name and by `%id`, with the default shell and explicit pwsh.
- **Default shell = pwsh 7.**
  `new-session -d` with no `-- cmd` gives a PowerShell 7 prompt.
- **`pane_current_command` always = `shell`.**
  tmux/Windows never reports the real foreground process name.
  A daemon cannot use it to know what runs in a pane;
  it must use `capture-pane` content or `pane_pid`.
- **Bare `pwsh` fails inside a pane;
  explicit path works.**
  `new-session -- pwsh` rendered nothing (WindowsApps execution-alias stub under ConPTY);
  explicit `C:\Code\tools\powershell7\pwsh.exe` rendered a prompt.
  Launch with explicit binary paths, never PATH aliases.
- **`capture-pane` returns *rendered* text.**
  Long lines come back wrapped at pane width, not as the raw scrollback line, so a parser must account for wrapping.

### Layout & the "Column owns its subtree" model
- Naive repeated `split-window -h` gives uneven columns (`99|49|24|25`) — split halves the active pane.
- `select-layout even-horizontal` rebalances a flat row to equal columns (`49|49|49|50`).
  That needs no math and is sufficient for v1 (one pane per worktree).
- **tmux natively models a column with a vertical sub-stack.**
  `dump-layout` for "3 columns, 3rd split vertically" gives:
  `{65x50,0,0,2, 65x50,66,0,3, 68x50,132,0[68x24,132,0,4, 68x25,132,25,5]}`.
  `{…}` = left-right container (columns);
  `[…]` = top-bottom container (the stack inside a column).
- **`even-horizontal` FLATTENS sub-stacks** — re-applying it pulls a stacked child out into its own top-level column.
  So presets are v1-only.
- **Hand-built layout strings work.**
  Format `<csum>,<body>`;
  tmux checksum = rotate-right-1 accumulate over body bytes (16-bit).
  Verified against a real dump (`723c == 723c`).
  `select-layout "<csum>,<body>"` is accepted (rc=0), **preserves column+sub-stack structure**, and **honors sizing**:
  asked `120|39|39`, got `118|37|43`;
  tmux normalizes a few cells for constraints.
  reed therefore owns a `render(columns) → layout-string` function.
  It is applied atomically via `select-layout` and recomputed on each mutation.

### Windowing & the width/height trade-off
On one 1440p/27" screen (~280×70 cells) you cannot get all three at once:

- (a) all worktrees visible,
- (b) comfortable width per WT,
- (c) vertical height to stack agents.

Measured: 4 columns = 69 wide (narrow);
2×2 grid = 139×35 (grid kills the height v2 stacks need);
rows = 280×16 (too short).
**Full-height columns are the right form**;
the width crunch is the operator's screen limit, mitigated by zoom and (if needed) tmux-window overflow.
- `Ctrl+b z` zoom (per-pane, not per-column-subtree) = the read/type grip.
- Multi-window pagination across tmux windows verified.
  The `pag` session had 3 windows.
  Per-window `split`+`even-horizontal`, `select-window`, `list-windows -F` and `list-panes -s` all work.
  3 cols/window = comfortable width + full height.

### tmux windows are TABS, not OS windows (critical boundary)
- tmux "windows" = tabs inside one attached terminal;
  `select-window` flips the tab the single viewport shows.
  tmux never opens, positions, or docks an OS window.
- **No clean simultaneous multi-window view.**
  tmux does NOT support tmux grouped sessions
  (`new-session -t pag` gave a session with 1 window, not shared;
  `session_group` empty).
  Two clients on one session mirror each other → the design must not assume seeing two pages at once.
- **Smallest client wins.**
  Two clients on one session → tmux sizes the window to the SMALLEST.
  A 120×29 pop-up shrank a 210×56 view to 120×29 (4 columns → 29×29).
  A pop-up helper must pop **maximized** or be the sole client.
- **`detach-client` by name is NOT supported** (`detach` is self-detach only).
  A harness cannot remotely kick a client to fix sizing;
  pop maximized instead.

### Controlling Windows Terminal
- **Pop ONE window attached to a session: reliable** (done repeatedly).
  The command is `wt -w new [--maximized] --title … pwsh -NoExit -File <attach.ps1>` via `Start-Process`.
  The popped terminal has a real TTY, so `attach` renders there.
  The agent's Bash tool has no TTY, so `attach` there only prints the version banner and returns.
- **Driving WT's own multi-tab layout: brittle.**
  Two-tab launches (separate sessions per tab) repeatedly failed to attach the first tab.
  The `;`-delimited multi-tab commandline is finicky and version/machine-dependent:
  it depends on the pwsh quoting/escaping layers, `--title` placement and the implicit-first-tab rules.
  Solvable,
  but too fragile to be load-bearing.
- WT tab title "Command Prompt" is cosmetic (default-profile name);
  panes run pwsh 7.

### End-to-end external-process proof
An external process drove the whole lifecycle headless, with zero human attach:

- built a 3-column window,
- sent real `git log`/`git status` into panes and read output back via `capture-pane`,
- split a column vertically to add an `agent-reviewer` pane (v2) and drove and read it,
- added a worktree paginated to a new window.

**Only the human "watch" act (attach) needs a TTY;
the orchestrator never attaches — it sees via `capture-pane`.**

### From the tmux repo docs (`C:\Code\tmux\docs`)
- **claude-code.md**: tmux has first-class Claude Code agent-team support.
  Inside a pane it auto-sets `TMUX`, `CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=1` and `PSMUX_CLAUDE_TEAMMATE_MODE=tmux`,
  and it defines a `claude` wrapper injecting `--teammate-mode tmux`;
  teammate agents then spawn into panes via split-window/send-keys.
  **Requires pwsh 7+** (present).
  Caveat: **Opus prefers `isolation:"worktree"`**
  (in-process, invisible;
  tmux integration hardcoded-disabled on Windows),
  so Opus agents won't appear in panes regardless.
  Teammate panes spawn only in **interactive** mode, not `-p`.
- **control-mode.md**: `tmux -CC` = tmux-compatible control protocol over stdin/stdout.
  It offers live `%output %<pid>` notifications, `dump-state` (JSON) and pane events.
  It is an alternative to capture-polling for a future daemon.
  ConPTY caveats:
  - the alternate-screen flag is always false;
  - `capture-pane` only sees the primary buffer;
  - Ctrl+C hits ALL console processes (prefer app quit-keys);
  - allow 4–6s for TUI-exit screen settle.

### Real interactive `claude` in a pane (verified 2026-06-11)
Cross-reference: [`psmux-tui-behavior.md`](psmux-tui-behavior.md).
That document holds prior millhouse findings on psmux/Windows with claude 2.1.158/159.
tmux's own behavior is assumed similar but was not separately verified.
This session re-verified on claude **2.1.173**.
- **Renders + drivable.**
  A real interactive `claude` TUI launched via `send-keys` in a pane renders fully in `capture-pane`;
  `send-keys -l "<text>"` + `send-keys Enter` submits a prompt;
  the response is read back via `capture-pane`.
  Round-trip confirmed repeatedly.
- **Primary == alternate here.**
  `capture-pane -p` and `capture-pane -a -p` returned identical 55-line output.
  reed can use plain `capture-pane -p`.
  (millhouse's `-a` insistence was version-specific.)
- **Marker grammar** (for a parser):
  - `❯ ` = input line (echo of sent text, or empty = idle);
  - `● ` = an assistant response;
  - `✻ Verb for Ns` = completion marker;
  - `✽`/`·` = spinner.

  `❯` is present in ALL states → never an idle signal.
  Idle vs processing keys on status-bar ASCII tokens: **`shortcuts`** (idle) / **`interrupt`** (processing).
- **Status-bar spaces are ASCII on 2.1.173** (`20 3f 20 66 6f 72 20 73 68 6f 72 74 63 75 74 73` = `? for shortcuts`).
  millhouse's non-ASCII-space bug (2.1.158) did NOT reproduce.
  Still match the single token (`shortcuts`/`interrupt`) to stay version-agnostic.
- **Multi-line prompts cannot be typed into a running pane**
  (paste-buffer drops content;
  bracketed paste submits on each `\n` — see psmux-tui-behavior.md).
  reed gives each claude its task **at launch**, as a positional `[prompt]` arg or a `Get-Content -Raw` script.
  It never types the task into a live TUI.
  Reuse = single-line only, and must send **Esc** first to clear leaked auto-suggest.
- **Teammate-mode does NOT auto-spawn panes here.**
  With `CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=1` + `--teammate-mode tmux` + interactive + attached,
  asking haiku to delegate produced an **in-process** `Agent(...)` (no new pane;
  pane count stayed 1).
  → **reed owns pane creation** (`split-window` + launch);
  it must not rely on claude populating panes via its teammate integration.
  (Confirms the "Column owns its subtree, reed renders layout" decision.)

### Session persistence & `--resume` — RESOLVED: native resume works; root cause was inherited env
**Final determination:** native `claude --resume` **works for programmatically-driven tmux panes.**
The persistence failures were an artifact of the test harness: probes ran from **inside a Claude Code session**.
tmux passed that session's env vars (Landed decision 7) into the panes,
and claude, as a **nested child session**, wrote only an `ai-title` stub.
**Strip those vars before launching claude in the pane, and persistence and native resume work.**
This was verified independently twice, in this session and in a separate thread
(14.3 KB transcript with real `user`/`assistant` records;
`claude --resume <id>` after `kill-server` recalled the codeword).
The cause is not send-keys, the visible window or the model.

The evidence trail follows.
The bullets that report no persistence were all run with the poisoning env present.
They show the symptom, not a limitation.
- claude stores transcripts at `~/.claude/projects/<cwd-encoded>/<session-id>.jsonl`.
  Path encoding replaces `:`, `\` and `.` with `-`.
- **A real keyboard-typed interactive `claude` in a tmux pane persists the FULL transcript.**
  **`--resume` restores it — VERIFIED end-to-end.**
  Operator launched `claude --session-id <id>` in an attached tmux pane and typed "Husk kodeordet appelsin001" by hand.
  After the operator stopped it, the `.jsonl` was **18.6 KB / 17 records**.
  It held real `user`/`assistant`/`last-prompt` entries.
  Then `claude --resume <id>` in a fresh tmux pane (same cwd) **reopened the prior conversation**.
  It **recalled the codeword** ("Kodeordet du ga meg var appelsin001.").
  So native resume works **when the transcript exists**, as it does for a human-typed session.
  tmux puts no limitation on the *resume* step;
  the only question is whether the transcript got written.
- **Programmatically-driven sessions do NOT persist — this is the case that matters for reed.**
  Every probe where input was injected (`send-keys` burst, `send-keys` char-by-char,
  or the task passed as the launch `[prompt]` arg) wrote **only an `ai-title` stub** (~100 B).
  They never wrote `user`/`assistant` records,
  so `--resume` finds nothing.
  Controls ruled out, one at a time, all still failing:
  - model (haiku *and* default);
  - cwd (collision, dot-dir, clean);
  - **attach** (detached *and* a real maximized WT client, 210×56);
  - concurrency;
  - teammate-mode (wrapper *and* raw `claude.exe` env-cleared);
  - exit method;
  - **flush-timing** (+60 s / +150 s while running);
  - input cadence (burst vs char-by-char);
  - launch shape (positional `[prompt]` vs send-keys);
  - **an autonomous tool-using agent** (`--dangerously-skip-permissions`, task as positional arg):
    it created `proof.txt` (tools ran), yet the transcript stayed **116 B / ai-title only.**

  The *only* surviving correlate is **human keystrokes through an attached client vs server-side injection**;
  the latter (which is what any programmatic driver does) never persists.
  **Caveat:** `send-keys` writes the same bytes to the pty as real typing,
  so claude cannot distinguish them at the input level.
  The *correlation* is solid, but the root cause is unproven.
  - **Web research (cited):** the `ai-title`-only `.jsonl` is an independently **documented Claude Code regression**:
    GitHub **#60984** (Windows, plain interactive mode, 2.1.144/145;
    2.1.143 last good).
    The documented cause is a **flush/shutdown race**:
    the `ai-title` is written by an early async step and survives;
    buffered `user`/`assistant` records are lost if the process is killed before flushing (SDK **#625**, **#21751**).
    Ink processes pty-injected keystrokes identically to typing (so send-keys is "not supposed to" be detectable).
    The transcript is officially append-only/incremental (https://code.claude.com/docs/en/claude-directory).
    The flush-race / teardown-timing explanation is **falsified** here:
    the probes failed even while running (+150 s), even as an autonomous tool-using agent, and even char-by-char.
    The design does not depend on resolving the mechanism.
  - **False-positive warning:** content-searching the `.jsonl` for a codeword matches the `aiTitle` string,
    which echoes the prompt.
    It is NOT a persisted turn.
    Check file **size / record count** (a real transcript is KB+ with `user`/`assistant` records), not a substring hit.
    The "it persisted" readings in these probes were this false positive.
- **Headless `claude -p` also persists + resumes** (21 KB;
  `--resume` recalled the codeword), even while another claude session runs → **concurrency is not the blocker.**
- **Reference point:** a real-terminal interactive claude writes its transcript **incrementally while running**.
  This was verified on a live 2.1 MB / 997-record session with seconds-old `user`/`assistant` records.
  That is why a human's reboot → `/resume` works.
  The tmux-pane programmatic case never writes the init records,
  so this reference does not transfer to reed's use.
- **Design implication:** the poisoning env blocks native `claude --resume` for programmatically-driven panes.
  Under it, `lym reed resume` would need reed's **own** durable per-pane journal.
  The journal polls `capture-pane` and appends to local-state, keyed by the `--session-id` reed assigned at t0.
  On resume reed rebuilds the layout and relaunches a real interactive claude per pane (full TUI, not `-p`).
  It **re-injects the journal as opening context.**
  Fidelity cost: rendered conversation text, not exact tool-call/internal state.
  With the env stripped, the journal is optional.

### Driving send-keys from git-bash mangles slash-args
From the **Bash tool (git-bash/MSYS)**, a leading-`/` arg to `send-keys` is path-converted and never reaches claude.
Example: `send-keys -l "/exit"` becomes `C:/Program Files/Git/exit`.
The same applies to `/model`, `/resume` and absolute POSIX paths.
Drive `send-keys` from **pwsh** (or Go `exec`, which has no MSYS layer).
This affected the probe harness, not Loomyard.

### Hooks & event-driven monitoring (tested 2026-06-12)
tmux documents tmux-style hooks (`set-hook -g <event> "<cmd>"`, `show-hooks`, `run-shell -b`).
What works on this build:
- **`pane-died` fires reliably** and runs a background command via `run-shell -b`.
  Verified: a `pwsh -File logger.ps1` hook wrote to disk.
  **Requires `set-option -g remain-on-exit on`.**
  Otherwise a pane whose process exits vanishes, and the hook does not fire.
  If it is the last pane, the session and server exit.
  **Fires with NO client attached** → usable by a daemonless reed.
- **Format variables do NOT expand in hook commands.**
  `#{pane_id}` / `#{hook_pane}` came through literally/empty (`info=paneid_#`).
  So a `pane-died` hook is a **bare trigger** — it cannot tell reed *which* pane died.
  The handler must then scan `list-panes -F "#{pane_id} #{pane_dead}"` to find the dead pane(s).
  (Format vars DO expand in normal `display-message`/`capture-pane -F`, but not inside hook-invoked `run-shell`.)
- **Silence/activity monitoring is NON-functional here.**
  `set-window-option` is an *unknown command*.
  `set-option -w monitor-silence|monitor-activity|monitor-bell <n>` is **silently accepted but never stored**
  (`show-window-options` keeps showing only `monitor-activity off`).
  The `alert-silence` hook never fired across an 8 s idle.
  → **no built-in "agent went idle" signal.**
  reed must detect idle itself via the capture-pane poller.
  The `shortcuts` status-bar marker means idle and `interrupt` means busy.
- **Implication for reed:** hooks are a *minor convenience*, not a monitoring foundation.
  reed needs the `capture-pane` poller anyway,
  for the resume journal (decision 7) and for idle detection, since `pipe-pane` and silence-hooks don't work.
  That poller already sees `pane_dead`, so it can detect death too;
  `pane-died` is at best a low-latency nudge to wake the poller / trigger a cleanup-or-relaunch.
  Don't build core behavior on hooks.

### respawn-pane & control-mode `-CC` (tested 2026-06-12)
- **`respawn-pane` reuses the SAME pane id and revives a dead pane in place.**
  Verified: a dead `%3` went `dead=1 → dead=0`, id unchanged.
  This is what daemon recovery wants: the layout/column stays intact, with no re-render.
  In the test the respawn launched the **default shell**, not the custom command string passed;
  the `[shell-command]` arg form needs care through the quoting layers.
  The working pattern is therefore `respawn-pane`, then launch claude into the revived pane.
  `-k` kill-and-respawn on a live pane also works (id reused).
- **Control-mode `-CC` works on Windows tmux — including live `%output` push.**
  `tmux -CC attach` speaks the tmux control protocol:
  `%begin/%end` frames command responses (`list-windows` → `0: pwsh* (1 panes) [100x30]`).
  Commands are accepted on stdin.
  **`%output %<pane> <data>` notifications fire in real time** as a pane produces output.
  Verified: a marker echoed in the pane appeared as `%output %1 …MARKER…` in the control stream.
  → **this is the working push channel that `pipe-pane` is not.**
  Cost: the `%output` payload is the **raw VT100 byte stream** (escape sequences, `\134` = `\`, `\015\012` = CRLF).
  A consumer must ANSI-strip it, whereas `capture-pane` returns already-rendered text.
  **Design fit:**
  - `capture-pane` (rendered) is simpler for the resume journal + idle detection;
  - `-CC %output` (raw, real-time, no scroll-off) is the better basis for true streaming (e.g. the Slack relay),
    and suits a single control client that watches all panes at once instead of N pollers.

---

## Open / TODO

- [x] Real interactive `claude` in a pane: renders, send-keys drives it, capture reads it. ✓
- [x] `claude --resume <id>` **works for programmatically-driven panes** after the env is stripped before launch.
  The stripped env is the inherited `CLAUDE_CODE_CHILD_SESSION=1` (+ `CLAUDECODE`/`CLAUDE_CODE_*`).
  → native resume IS the mechanism (decision 7);
  env hygiene is the one requirement;
  reed's journal is optional.
- [x] Teammate-mode does NOT auto-spawn panes (in-process Agent) → reed owns panes.
- [x] Hooks: `pane-died` fires via `run-shell -b` (needs `remain-on-exit on`;
  no format-var expansion → bare trigger;
  fires detached).
  `monitor-silence`/`alert-silence` NON-functional (silently accepted, never fires).
  → hooks are a convenience nudge;
  poller is the foundation.
- [x] `respawn-pane` reuses the same pane id and revives a dead pane in place (layout stays intact);
  respawns the default shell → then launch claude into it.
  `-k` works on live panes.
- [x] control-mode `-CC` works on Windows incl. live `%output` push (raw VT100;
  needs ANSI strip) — the working push channel `pipe-pane` is not;
  good for streaming/Slack.

All brief questions are now answered;
remaining items are implementation-time, not exploration.
