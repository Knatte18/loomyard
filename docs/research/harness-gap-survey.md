# What lym lacks against five other coding-agent harnesses

```yaml
date: 2026-12-13
commit: 5f8ba2750
by: harness-gap-survey, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; a Rust row that runs on this machine landed (`lang-rust-row`):
  the whole scope, the nextest counter, the rustfmt formatter, a preset, a lens set and docs/languages/rust-hub.md;
  gap 5 was acted on: `lym machine setup` reports what a machine lacks
  and installs what has a route, through apt or the language table's install commands, after the operator's yes at a terminal;
  Rust plans now cite code by glyph through quarry v0.8.0's rust alphabet, and a Rust `--card` scope follows them,
  narrowed to the crates a change reaches;
  the other ranked gaps and the Rust farm are still open.
```

A comparison of lym with five coding-agent harnesses in ten areas:
what each offers that lym lacks, which of those gaps lym should close for a single operator running several hubs,
which it should leave, and which language to add first.

## Method

- **The other harnesses** were read from their public documentation and public repositories only, on 2026-12-13.
  Nothing was installed, cloned or run.
  Each gap cites the page that documents it;
  a feature no page confirmed is left out, or marked unconfirmed where the comparison leans on it.
- **The five harnesses:**
  OpenHands (docs.openhands.dev), Aider (aider.chat), Codex cloud (learn.chatgpt.com, which `developers.openai.com/codex` now redirects to),
  Claude Code's own multi-agent features (code.claude.com/docs: subagents, agent teams, background sessions, workflows, and the cloud and CI surfaces around them),
  and Vibe Kanban (vibekanban.com, `BloopAI/vibe-kanban`), which runs several agents over a kanban board, each task in its own git worktree.
  Vibe Kanban's maintainers announced on 2026-04-10 that its hosted services end and the project continues as community-maintained open source
  ([shutdown post](https://www.vibekanban.com/blog/shutdown));
  its board needs a self-hosted server since.
- **lym's side** was read from this repository's code at the commit above:
  Go sources, the shipped YAML under `internal/` and the recipes under `contracts/recipes/`.
  Docs only pointed the reading.
  An absence was established by a search of `internal/`, `cmd/` and `go.mod`, named where it matters.
- **Sizes** are estimates in non-test Go lines, set against the wiring of comparable features already in the tree;
  no prototype was written.
- No test, trial or benchmark ran.

## Gaps by harness

Each table lists only what the harness offers and lym lacks.
A feature lym already has, in another form, is left out;
the [not worth closing](#gaps-not-worth-closing) section says why for the ones a reader might expect.

### OpenHands

| Area | What OpenHands offers that lym lacks | Where documented |
|---|---|---|
| Task intake | Event triggers from Jira, Bitbucket, Azure DevOps and signed webhooks (Linear, Slack, GitLab); `@openhands` comments and labels in Jira and Linear | [event automations](https://docs.openhands.dev/openhands/usage/automations/event-automations.md), [project management](https://docs.openhands.dev/openhands/usage/cloud/project-management/overview.md) |
| Task intake | Cron-scheduled automations that start agent work on a timer | [automations](https://docs.openhands.dev/openhands/usage/automations/overview.md) |
| Planning and review | A critic model that scores a finished run's chance of success and sends the agent back below a threshold | [critic](https://docs.openhands.dev/openhands/usage/agent-canvas/critic.md) |
| Sandboxing | One Docker container per conversation; Kubernetes network policy with per-workflow egress groups | [Docker sandbox](https://docs.openhands.dev/sdk/guides/agent-server/docker-sandbox.md), [sandbox network access](https://docs.openhands.dev/enterprise/k8s-install/sandbox-network-access.md) |
| Parallel runs | Remote and cloud sandboxes, a warm sandbox pool, a sandbox lifecycle API | [API sandbox](https://docs.openhands.dev/sdk/guides/agent-server/api-sandbox.md), [warm pool](https://docs.openhands.dev/cookbook/warm-sandbox-pool.md) |
| Recovery | A stuck detector, on by default: the same action and observation four times, the same error three times, an alternating loop, repeated context-window errors; it can halt the run | [stuck detector](https://docs.openhands.dev/sdk/guides/agent-stuck-detector.md) |
| Cost control | Monthly organization and per-user budgets with alerts at 80, 90 and 100 percent | [budgets](https://docs.openhands.dev/openhands/usage/cloud/organizations/budgets.md) |
| Cost control | Model routing by task | [task routing](https://docs.openhands.dev/sdk/guides/llm-task-routing.md) |
| Observability | OpenTelemetry tracing to any OTLP backend, with session replay | [observability](https://docs.openhands.dev/sdk/guides/observability.md) |
| Onboarding | A hosted cloud with no install; npm, npx or Docker installs | [quick start](https://docs.openhands.dev/overview/quickstart.md) |

### Aider

| Area | What Aider offers that lym lacks | Where documented |
|---|---|---|
| Task intake | `AI!` and `AI?` comments in any source file start an edit or a question while `--watch-files` runs | [watch](https://aider.chat/docs/usage/watch.html) |
| Recovery | `/undo` reverts the agent's last commit from inside the session | [git](https://aider.chat/docs/git.html) |
| Cost control | Prompt-cache keepalive pings up to a set count, and a cheaper weak model for commit messages and history summaries | [caching](https://aider.chat/docs/usage/caching.html), [options](https://aider.chat/docs/config/options.html) |
| Onboarding | A one-line installer and `aider-install`, a Docker image, a browser GUI | [install](https://aider.chat/docs/install.html), [docker](https://aider.chat/docs/install/docker.html) |
| Languages | A tree-sitter repository map for about 40 languages, Rust, Java, Kotlin, C and C++ among them, and linting for more | [languages](https://aider.chat/docs/languages.html) |

### Codex cloud

| Area | What Codex cloud offers that lym lacks | Where documented |
|---|---|---|
| Task intake | Delegation from Slack mentions and Linear issue assignment, progress posted back to the thread or issue | [Slack](https://learn.chatgpt.com/docs/third-party/slack), [Linear](https://learn.chatgpt.com/docs/third-party/linear) |
| Planning and review | Automatic review of every PR on a repository, and `@codex review` on demand, ruled by a `## Code Review Rules` section in `AGENTS.md` | [GitHub](https://learn.chatgpt.com/docs/third-party/github) |
| Sandboxing | A per-environment egress allowlist that can also limit HTTP methods to GET, HEAD and OPTIONS | [internet access](https://learn.chatgpt.com/docs/cloud/internet-access) |
| Parallel runs | Tasks run in the vendor's cloud while the operator's machine sleeps | [cloud](https://learn.chatgpt.com/docs/cloud) |
| Parallel runs | Several attempts at one task, best of N (third-party pages only; unconfirmed on OpenAI's) | [community post](https://community.openai.com/t/codex-generates-multiple-responses-simultaneously/1287639) |
| Observability | Workspace analytics, an Analytics API and a Compliance API | [governance](https://learn.chatgpt.com/docs/enterprise/governance) |
| Onboarding | Connect GitHub and publish an environment from a browser; a default universal image | [cloud environments](https://learn.chatgpt.com/docs/environments/cloud-environments) |
| Languages | A universal image with Python, Node, Rust, Go, Swift, Ruby, PHP, Java, Bun, Erlang and Elixir runtimes, versions set per environment | [codex-universal](https://github.com/openai/codex-universal) |

### Claude Code's multi-agent features

| Area | What Claude Code offers that lym lacks | Where documented |
|---|---|---|
| Task intake | Scheduled cloud tasks started by a schedule, an API call or a GitHub event | [routines](https://code.claude.com/docs/en/routines.md) |
| Task intake | `@Claude` in Slack starts a sandboxed run that can open a draft PR | [Claude Tag](https://claude.com/docs/claude-tag) |
| Planning and review | Managed Code Review: parallel review agents, a verification step and severity-ranked inline comments on GitHub PRs | [code review](https://code.claude.com/docs/en/code-review.md) |
| Sandboxing | A Bash sandbox on macOS, Linux and WSL2; a dev container with an egress firewall | [sandboxing](https://code.claude.com/docs/en/sandboxing.md), [devcontainer](https://code.claude.com/docs/en/devcontainer.md) |
| Parallel runs | `claude agents`, one board of every background session on the machine, grouped by state | [agent view](https://code.claude.com/docs/en/agent-view.md) |
| Parallel runs | Cloud sessions started with `claude --cloud`, pulled back with `--teleport` | [web](https://code.claude.com/docs/en/claude-code-on-the-web.md) |
| Recovery | Checkpoints and `/rewind` of code, conversation or both | [checkpointing](https://code.claude.com/docs/en/checkpointing.md) |
| Cost control | `--max-budget-usd` and `--max-turns` per headless run; spend limits per organization, group or member | [headless](https://code.claude.com/docs/en/headless.md), [costs](https://code.claude.com/docs/en/costs.md) |
| Cost control | `/usage` with a session estimate and usage by skill, subagent and MCP server while the session runs | [costs](https://code.claude.com/docs/en/costs.md) |
| Observability | OpenTelemetry metrics for cost, tokens, sessions, commits and PRs, log events and beta traces; analytics dashboards and an API | [monitoring](https://code.claude.com/docs/en/monitoring-usage.md), [analytics](https://code.claude.com/docs/en/analytics.md) |
| Onboarding | Install script, Homebrew and WinGet; login on first run | [quickstart](https://code.claude.com/docs/en/quickstart.md) |
| Languages | LSP plugins giving diagnostics after each edit for C/C++, C#, Go, Java, Kotlin, PHP, Python, Ruby, Rust, Swift, TypeScript and others | [code intelligence](https://code.claude.com/docs/en/plugins/code-intelligence.md) |

### Vibe Kanban

| Area | What Vibe Kanban offers that lym lacks | Where documented |
|---|---|---|
| Planning and review | A diff review view whose inline line comments go back to the agent as one message | [reviewing code](https://vibekanban.com/docs/reviewing-code.md) |
| Parallel runs | One workspace spanning several repositories, each with its own target branch | [creating workspaces](https://vibekanban.com/docs/workspaces/creating-workspaces.md) |
| Parallel runs | A choice among ten agent CLIs per session, Gemini, Copilot and Cursor among them | [supported agents](https://vibekanban.com/docs/supported-coding-agents.md) |
| Observability | Browser push notifications on completion, a need for attention and an error | [general settings](https://vibekanban.com/docs/settings/general.md) |
| Onboarding | `npx vibe-kanban`, no account, a first-run choice of agent and IDE | [getting started](https://vibekanban.com/docs/getting-started.md) |
| Onboarding | Its own MCP server, so an agent can create issues and start workspaces | [MCP server](https://vibekanban.com/docs/integrations/vibe-kanban-mcp-server.md) |

## Where lym stands in each area

What lym holds today, for reading the tables against.

- **Task intake:** one board per hub (`internal/boardengine`), GitHub issue intake by verb and by an intake agent on a timer (`internal/boardengine/intake.go`, `internal/intakeagent`, `internal/dobbyengine/intake.go`), a triage agent, and a loopback board viewer that creates and edits entries (`internal/boardserve`).
  No other tracker.
- **Planning and review:** recipe rows from Discussion through Plan, Code-Review, Drift and PR-Review (`contracts/recipes/`), review lenses per language (`internal/lenses`), an arbiter (`internal/shedarbiter`), and a review pair for a PR someone else opened (`internal/prreview`).
  Comments a reviewer leaves on lym's own PR are not read.
- **Test gates:** tiers, scopers per language, gate slots, red-first, card verify, a cold fixer and the farm (`internal/gatecli`, `internal/gateslot`, `internal/gatefixer`, `internal/farmserve`).
  GitHub checks are read only to judge whether a PR may merge (`internal/pullrequest/mergestate.go`).
- **Sandboxing:** tenter's Landlock, seccomp and namespaces around sessions and tier runs, behind `shuttle.tenting`, Linux only (`internal/tenting`); the shell guard table (`internal/shellguard`); the farm runner's own namespaces and seccomp filter.
- **Parallel runs:** a worktree pair per task, a dobby per beam, at most `beam.max_runs` runs a beam and `beam.hub_max_runs` a machine, a landing queue per parent branch, owner machines and `lym adopt` (`internal/dobbyengine`, `internal/landingqueue`, `internal/adoptcli`).
- **Recovery:** the run state machine and settlement table (`internal/runfsm`, `internal/stopclass`), session resume after a crash, a revive of sessions stalled on API errors, driver respawn, hibernate and `lym machine start`.
  A session is bounded by its awake-time deadline and its row's attempts; nothing watches for a loop inside it.
- **Cost control:** per-run usage records with a USD figure (`internal/shedrun/usage.go`), `lym report cost` over landed runs, a model per role, prompt-cache keep-warm, and account pacing over the five-hour and seven-day windows (`internal/shuttleengine/claudeengine/accountpick.go`).
  No cap stops a run on money or tokens: a search for a cost or token limit in `internal/` found none.
- **Observability:** the hub event record and its digest (`internal/hubevents`), one trace file per process (`internal/logger`), `lym report`, status panes and the Slack relay.
  `go.mod` holds no OpenTelemetry or metrics library, and every view covers one hub.
- **Onboarding:** built from source with Go and a C toolchain, installed as a Claude Code plugin, a hub made with `lym fabric clone`, presets for Python and TypeScript (`internal/configcli/preset.go`).
  No release binary, no setup command and no check of a machine's prerequisites beyond the git and tmux floors (`internal/toolfloor`).
- **Languages:** the rows `go`, `none`, `dotnet`, `python` and `typescript` (`internal/langtable/languages.yaml`).

## Gaps to close, ranked

Ranked by value to one operator who runs several hubs from a few machines.
Each size counts non-test Go lines; stencil, YAML and doc lines come on top.

1. **A spend cap per run and per hub, with the running cost shown while a run works.**
   Claude Code caps a headless run with `--max-budget-usd` and an organization with spend limits;
   OpenHands alerts at budget thresholds.
   lym prices a run only once it lands, and paces accounts by usage windows, not money:
   a run that loops through review rounds or gate attempts on several hubs at once shows its cost only afterwards.
   The work: read each live session's usage from its transcript as the usage records already do,
   sum it per run and hub, show it in `lym beam status`,
   and stop a run past a configured cap through a new stop class the settlement table settles.
   Claude Code's flag does not fit as it stands, since lym's sessions run interactive in panes, not headless.
   Size: about 500 to 800 lines, across `internal/shuttleengine`, `internal/shedrun`, `internal/stopclass` and the status pane.
2. **One view of every hub on a machine.**
   Claude Code's `claude agents` shows every background session on the machine in one place;
   Vibe Kanban and Codex cloud show one task list across repositories.
   lym's board viewer, digest and status panes each cover one hub,
   so an operator with several hubs opens one view each to see what waits on them.
   The work: a view over `internal/hubregistry`'s hubs that lists each hub's running runs, halts and waits for the operator, read from each hub's records,
   in the board viewer or as a `lym report` verb.
   Size: about 600 to 1,000 lines.
3. **A loop detector inside a session.**
   OpenHands halts an agent that repeats one action, one error or an alternating pair.
   lym bounds a session only by its deadline and its row's attempts, so a loop spends tokens until the deadline.
   The work: a transcript check for repeated tool calls with the same result, run while the session lives,
   that ends the session as a transient stop the driver re-steps.
   How often lym's sessions loop is unmeasured; a count from past transcripts should come before the detector.
   Size: about 300 to 500 lines, in `internal/shuttleengine` and `internal/shedtransient`.
4. **Language-server diagnostics in agent sessions.**
   Claude Code's LSP plugins report diagnostics after each edit, and Aider's repository map covers about 40 languages.
   lym's plan glyphs come from `quarry`, which parses only Go, C#, Python and TypeScript.
   For a language beyond those, a language server is the cheapest way to give writers a compile error before the gate runs.
   The work: a language row's list of plugins every session of the hub's engine loads, as `language.skills` names skills today.
   The engine-parity rule asks every engine to get the same through its own channel, and Codex has no such plugin, so a Codex session would go without.
   Size: about 100 to 200 lines, mostly in the launch manifest code.
5. **A setup check for a new machine.**
   Claude Code, Aider and Vibe Kanban each install with one command and check what they need on first run.
   lym needs Go, a C toolchain, git, tmux, a logged-in Claude Code, a GitHub token and, for confinement, a Linux kernel new enough for tenter;
   only the git and tmux floors are checked, and only when a verb needs them.
   For an operator adding a second or third machine, one verb that checks every prerequisite and names the fix for each saves a session of guessing.
   Size: about 300 to 500 lines, on top of `internal/toolfloor`.
   Release binaries are not part of this, since the operator builds from source on purpose.
6. **Recurring tasks.**
   OpenHands and Claude Code start agent work on a schedule.
   lym's dobby runs intake on a timer and nothing else;
   recurring work, such as a weekly bug hunt of one area or a dependency bump, is filed by hand each time.
   The work: a board entry that carries a schedule, from which the dobby files a task once each period.
   Size: about 400 to 600 lines, in `internal/boardengine` and `internal/dobbyengine`.
7. **Reviewer comments on lym's own PRs fed back into a fix round.**
   Codex cloud and Claude Code review PRs with inline comments, and Vibe Kanban sends a reviewer's line comments to the agent.
   lym's PR-Review row waits for an approval, a merge or `lym loom pr-continue`, and reads no comment.
   This matters only for a parent branch that requires a PR, where the operator, or a review bot, comments instead of approving.
   Size: about 600 to 900 lines, in `internal/pullrequest` and `internal/landingshed`.

## Gaps not worth closing

- **Jira, Linear, GitLab, Azure DevOps or Bitbucket intake** — one operator keeps work on lym's board, and GitHub intake already brings in outside reporters.
- **Slack messages starting a task** — the Slack relay already reaches the orch, which files the task on the board.
- **A Docker or Kubernetes sandbox** — tenter confines sessions and tier runs with no image to keep current, and the operator's machines run Linux.
- **Confinement on macOS or native Windows** — the operator runs lym on Linux and the farm in WSL2.
- **Running whole runs in a vendor's cloud** — the operator owns the machines; the farm already moves tier runs off the main machine, and a cloud run would take the hub's credentials off it.
- **Best-of-N attempts** — each attempt costs a whole run, and lym's review rows and Drift already catch what a second attempt would.
- **Checkpoints and rewind** — every step commits on the task branch, so git already holds each checkpoint.
- **An OpenTelemetry export** — one operator has no collector to send it to; the cross-hub view of rank 2 answers the same need.
- **A critic model scoring a finished run** — the Bouncer, Code-Review and Drift rows judge a run against its plan and its baseline.
- **A diff review view with inline comments** — the operator reviews through the review rows and the PR; what a hub view should show is already open in [gui-contents-research](gui-contents-research.md).
- **Watch-mode comments in source files** — the board is where a request is written, so its record and review survive.
- **Ten agent CLIs to choose from** — each engine lym adds must reach parity across skills, guards and hooks, and [gemini-antigravity-engine-study-2026-11-17.md](engines/gemini-antigravity-engine-study-2026-11-17.md) already sizes the next one.
- **One workspace across several repositories** — a hub holds one project repository, and a change across repositories is two tasks with a dependency.
- **Organization analytics, compliance APIs and per-member spend limits** — there is one operator.
- **An MCP server for the board** — agents already reach the board through `lym board`.

## Which language to add first

Rust first, then C or C++, then Java or Kotlin.
The judgment rests on what a row of `internal/langtable/languages.yaml` and the farm need for each, set against `docs/languages/README.md`'s steps for adding a language.

What any new language gets at little cost:
a row with the `whole` scope, `red_first: none`, `build_cache: none` and `extras: none` needs no Go code of its own;
a preset, a lens set under `internal/lenses/sets/` and a hub doc are config and prose.
A test runner that writes JUnit XML reuses the JUnit reading the `pytest` and `vitest` counter kinds share (`internal/gatecli/junitcounter.go`), behind a small new counter kind.
What none of the three gets without outside work: plan glyphs, since `quarry` v0.7.0 carries tree-sitter grammars for C#, Go, Python and TypeScript only;
a row without `glyph_alphabet` runs no glyph checks.

For scale, the TypeScript row's own Go code is about 1,900 lines:
`internal/typescriptimpact` (990), `internal/gatecli/redfirsttypescript.go` (124),
the farm's `node-dist` toolchain kind in `internal/farmlisten/node.go` (134) and `internal/farmserve/node.go` (116),
the `npm-lock` dependency kind in `internal/farmlisten/npmlock.go` (316),
the `node-package` formatter (65) and glyph decorator handling (139).

### Rust

- **Row:** `.rs`; `Cargo.toml`, `Cargo.lock` and `rust-toolchain.toml` as build configuration; `target` as a tool path.
- **Counter:** `cargo test`'s JSON output is unstable, but `cargo-nextest` writes JUnit, so the counter reuses the JUnit reading.
- **Formatter:** `rustfmt`, a call as simple as the `ruff-format` kind.
- **Farm toolchain:** a rustup toolchain is one self-contained directory, as a uv-managed Python is,
  so a toolchain kind that sends it fits the pattern of `node-dist` and `uv-python`, with `RUSTUP_HOME` and `CARGO_HOME` set inside the run.
  The farm needs a linker, which `system_packages` installs the way the `dotnet` row gets `libunwind8`.
- **Farm dependencies:** `Cargo.lock` names every crate with its checksum, so a `cargo-lock` kind can fetch each crate and check it
  as `npm-lock` does for tarballs, then run cargo offline and frozen.
- **Narrowing:** `cargo metadata` prints the workspace's crate graph, so a scope kind that narrows to the crates a change reaches
  reads a graph instead of parsing source, which keeps it far smaller than `internal/dotnetimpact`.
- **Size:** about 200 lines for a row that runs on this machine with the `whole` scope;
  about 1,500 to 2,000 for the TypeScript row's parity, farm and narrowing included.

### C and C++

- **Row:** `.c`, `.cc`, `.cpp`, `.h`, `.hpp`; `CMakeLists.txt`, `CMakePresets.json` and `Makefile` as build configuration; `build` as a tool path.
- **Counter:** `ctest --output-junit` and GoogleTest's XML output both fit the JUnit reading; projects using other test runners would each need their own counter.
- **Formatter:** `clang-format`.
- **Farm toolchain:** the compiler is the farm machine's own, installed through `system_packages`.
  Every toolchain kind today sends a distribution from the caller's machine, so a kind that uses the farm's installed compiler is new,
  and versions are then the farm's, not the caller's.
- **Farm dependencies:** no common lock file exists; Conan, vcpkg and CMake's FetchContent would each need a kind of their own.
  A project that vendors its dependencies or takes them from apt needs `dependencies: none`, which keeps the first row cheap but serves only those projects.
- **Narrowing:** an include-graph scope is the analogue of `dotnetimpact`, with headers making a change's reach wide.
- **Size:** about 200 lines for a local row; the farm's installed-compiler toolchain kind about 300 more; narrowing on the scale of `dotnetimpact`.

### Java and Kotlin

- **Row:** `.java`, `.kt`, `.kts`; `pom.xml`, `build.gradle(.kts)`, `settings.gradle(.kts)` and the wrapper properties as build configuration.
- **Counter:** Gradle and Maven write JUnit XML, which the JUnit reading takes.
- **Farm toolchain:** a JDK tarball fits the send-one-distribution pattern of `dotnet-sdk`,
  but Gradle or Maven is a second distribution, or a wrapper that downloads one and must be made to run offline.
  The Gradle daemon needs the care the `dotnet` row's `MSBUILDDISABLENODEREUSE=1` gives MSBuild's nodes.
- **Farm dependencies:** the hard part.
  Maven has no lock file and Gradle's locking is opt-in, so no file names every artifact with its checksum,
  and a dependency kind would have to send a resolved cache such as `~/.m2/repository` instead.
- **Size:** about 200 lines for a local row; the farm's two toolchains and a cache-sending dependency kind well past the TypeScript row's farm code.

### The choice

Rust gets the most for the least:
its lock file and self-contained toolchain fit the farm's existing send-a-distribution and lock-file patterns,
`cargo metadata` makes narrowing cheap, and Codex cloud's universal image and Claude Code's LSP plugins already serve Rust.
C and C++ come second, cheap on the farm through apt but with no lock file and a new toolchain kind.
Java and Kotlin come last, since neither build tool gives the farm a lock file to restore from.
For all three, plan glyph checks wait on a `quarry` release with the language's tree-sitter grammar.
