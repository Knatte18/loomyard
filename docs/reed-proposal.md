# Proposal: how to build `reed` (single-worktree agent stack)

> **Status:** proposal. Reed is built as `internal/reedengine` (see its package documentation and [overview.md#modules](overview.md#modules)), which does not necessarily implement this design, and `mplex` is not built. The proposal builds on the findings in [`research/reed/reed-hooks-exploration.md`](research/reed/reed-hooks-exploration.md) and the primitives proven in the muxpoc prototype, and it adopts a **module split** (below).
> The proposal writes the binary as `lyx`, which is `lym`, and not every `reed` verb it names exists; `lym reed --help` lists those that do.

## The module split (recommended)

Two modules, built in priority order:

| Module | Scope | Priority |
|---|---|---|
| **`reed`** | **One worktree at a time.** You open a terminal in the worktree you're working in, and reed runs the tmux session *for that worktree*: an **orchestrator claude plus the sub-agents it spawns**, stacked as visible panes you can watch and type in. | **Now** |
| **`mplex`** | **Many worktrees.** One tmux instance with **a column per work-folder**, tiling several worktrees at once. | **Later / low** |

The single-worktree agent stack goes first because its hard parts are **proven** in muxpoc
(spawn, dominant-bottom layout, crash recovery),
and the exploration's event-driven model fits it.
`mplex` is additive layout work that can reuse `claude agents --json --cwd` and the supervisor
for cross-worktree discovery, so it loses nothing by waiting.

---

## What `reed` is

Within one worktree, an **orchestrator** Claude Code session spawns sub-agents (reviewer, implementer, …)
as **real interactive `claude` processes in stacked tmux panes**, replacing the invisible in-process Agent tool.
Nesting is orchestrator → child → grandchild (**≤3 deep**).
Only the deepest pane is active, since its ancestors block waiting on it,
so the **bottom/active pane dominates** the column height.
`lyx reed <subcommand>` drives it, with one tmux session per worktree.

This is muxpoc's model, productionised and made **event-driven** with the hook findings.

## Load-bearing decisions (each grounded in a verified finding)

1. **Direct-launch, never attach.**
   `lyx reed spawn` launches a **fresh `claude` process directly in the pane**, *not* `claude --bg` + `claude attach`.
   In the live latency test, `claude attach` → `cc-daemon` added perceptible per-keystroke lag,
   and direct launch in a pane was noticeably snappier.
   The supervisor (`claude --bg`) is **not** the interactive path;
   it is reserved for a possible future *headless* mode (see [Out of scope](#out-of-scope-for-reed)).
2. **reed owns the pane↔session map.**
   It **assigns each pane a `--session-id` at launch** and records it in local-state from t0.
   This id is the join key for everything (hooks, resume, reconciliation).
3. **Task injected at launch** as the positional `[prompt]` arg.
   Multi-line prompts cannot be typed into a running TUI:
   paste-buffer drops content, and bracketed paste submits per `\n`.
4. **Env hygiene is mandatory.**
   Strip `CLAUDE_CODE_*` / `CLAUDECODE` when spawning the tmux server.
   Every pane's claude is then a clean top-level session, so transcripts persist and `--resume` works.
5. **Event-driven via per-child hooks (replaces the capture-pane idle poller).**
   Each spawned claude is launched with a `--settings` whose hooks call back `lyx reed …`,
   keyed by **its own `session_id`** (present in every payload, verified).
   Focus follows `Stop`:
   ```jsonc
   // injected into every spawned child's --settings (commands run under git-bash → POSIX paths / PATH binary)
   {
     "hooks": {
       "SessionStart":     [{ "hooks": [{ "type": "command", "command": "lyx reed on-start  --session-id $SID" }] }],
       "UserPromptSubmit": [{ "hooks": [{ "type": "command", "command": "lyx reed on-active --session-id $SID" }] }],
       "Stop":             [{ "hooks": [{ "type": "command", "command": "lyx reed on-idle   --session-id $SID" }] }],
       "PreToolUse":       [{ "matcher": "Agent", "hooks": [{ "type": "command", "command": "lyx reed deny-agent" }] }]
     }
   }
   ```
   - `Stop` is the **immediate** idle/needs-input edge and carries `last_assistant_message` + `background_tasks`.
     On it, reed `select-pane`s focus back to the parent / next active pane.
   - `SessionStart` carries the child's own `session_id` and confirms/repairs the pane↔session map.
   - **`lyx` is invoked PATH-resolved** so the git-bash hook executor finds it.
     Bash destroys a literal Windows path with backslashes (verified failure).
6. **Deny-guardrail keeps work visible.**
   The `PreToolUse` matcher on `Agent` **denies** the in-process Agent tool
   and injects a reason steering the model to run `lyx reed spawn` instead.
   Nested delegation then cannot slip back to an invisible in-process subagent.
   The deny path is a pending spike.
7. **Layout: bottom-active-dominant vertical stack**, as a hand-rendered `window_layout` string,
   since preset layouts can't express "bottom dominant".
   Go can reproduce the checksum.
   Proven in muxpoc.
8. **Crash recovery: native `claude --resume <session-id>` per pane**, rebuilding the layout from local-state.
   It depends on decision 4.
   Proven in muxpoc end-to-end.
9. **`claude agents --json` is the reconciler, not a poller.**
   Join `sessionId` to local-state **on a hook event** to find orphaned panes / dead sessions / untracked processes.
   It takes ~800 ms, so never run it on a tight timer.
   Its `status` field is best-effort; don't depend on it for idle (hooks own that).

## The spawn lifecycle and the result contract (the one hard design choice)

`lyx reed spawn` must behave **exactly like an Agent-tool dispatch** so the orchestrator can swap to it transparently:

- **Task in:** the orchestrator runs `lyx reed spawn` with the brief/prompt via its **Bash tool**, not the Agent tool.
  reed launches the child in a new bottom pane (decisions 1–5).
- **Result out, the load-bearing part:** the child writes its **structured result to a file** (JSON / `<brief>.out.md`),
  and the orchestrator reads that file.
  *This file hand-off is what makes the child "return" the way the Agent tool's return value does.*
  `capture-pane` is a **liveness fallback only**, never the result channel.
- **Lifecycle:** the parent blocks on the child.
  While the child runs, it is the active, dominant bottom pane.
  On its `Stop`, focus returns to the parent.

Nail this result contract in a spike before building: it separates a robust `reed spawn` from a fragile one.

## Subcommands (v1)

| Command | Does |
|---|---|
| `lyx reed up` | Boot the orchestrator claude in this worktree's tmux session: env-stripped server, assigned `--session-id`, hooks installed, layout seeded. Idempotent / cold-recovers a crashed session. |
| `lyx reed spawn` | (Called by the orchestrator) launch a child agent in a stacked bottom pane; inject task; wire the result file. |
| `lyx reed attach` | Pop one **maximized** terminal attached to the session (real TTY → claude renders). The orchestrator never needs to attach, since it observes via the result files / hooks. |
| `lyx reed on-start \| on-active \| on-idle` | Hook callbacks (per-child, keyed by `--session-id`): update state + drive focus. |
| `lyx reed deny-agent` | The `PreToolUse(Agent)` guardrail: emit the deny + steer-to-spawn decision. |
| `lyx reed resume` | Rebuild layout from local-state and `claude --resume <id>` each pane (env-stripped). |
| `lyx reed status` | Join local-state with `claude agents --json` → panes, sessions, orphans. |
| `lyx reed down` | Stop the session; mark intentional shutdown (so `up` won't recover). |

## v1 scope (smallest useful) and spikes-first

**v1:** `up` + `spawn` (one level deep) + `attach` + the `on-start`/`on-idle` hooks + `down`.
That is a visible orchestrator that can spawn one watchable, resumable sub-agent and auto-focus it: the core value.
Stacking to ≤3 deep, `resume`, `status`, and the deny-guardrail come right after.

**Do these spikes before committing the design:**
1. **Result contract:** child-writes-file ↔ parent-reads, with a real reviewer brief.
2. **Deny-guardrail:** confirm `PreToolUse(Agent)` deny + steer redirects the model to `lyx reed spawn`.
3. **Orchestrator bootstrap + pre-granted permissions,**
   so it can run `lyx reed spawn` autonomously without hanging on a permission prompt.
   The options are `--dangerously-skip-permissions` or a scoped allowlist.

## Out of scope for `reed`

- **Multi-worktree tiling** → `mplex` (below).
- **Headless / fire-and-forget agents + monitoring** could later use Claude Code's **supervisor**.
  The supervisor is `claude --bg`, with `state`/`logs`/needs-input from `claude agents --json`;
  see [`research/reed/reed-hooks-exploration.md` §D](research/reed/reed-hooks-exploration.md).
  Its latency rules it out as the interactive path, but it suits "dispatch and walk away" work.
  It also carries the Slack signal (`state==blocked` = needs human).

---

## `mplex` (future, low priority — sketch only)

One tmux instance, **a column per worktree**, tiling several worktrees at once.
It composes over `reed`: each column is a worktree's orchestrator.
Cross-worktree discovery can reuse **`claude agents --json --cwd <repo>`** (sessions per subtree).
The supervisor can serve headless columns.
Overflow/orchestrator-switch uses tmux **windows** inside one attached client (proven in `reed-exploration.md`).
Build only after `reed` is solid.

---

## Relationship to existing docs

- The muxpoc prototype is not in this repository.
- [`research/reed/reed-hooks-exploration.md`](research/reed/reed-hooks-exploration.md)
  is the evidence for decisions 1, 4–6, 8–9 and the §A-vs-§D split.
- `internal/reedengine` (see its package documentation and [overview.md#modules](overview.md#modules))
  is the built module this proposal informed.
  The proposal's column per worktree is not built and remains a candidate for a future `mplex`.
