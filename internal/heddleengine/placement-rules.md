# Where an instruction lives

These are lym's rules for placing an instruction to agents: which heddle layer holds it, and which carrier delivers it.
Apply them when you add an instruction, and when you move one that sits in the wrong place.

## 1. Who a rule holds for decides its layer

- A rule for every hub that runs lym is **shipped**: lym's own code, stencils, specs or heddle's shipped layer.
- A rule for this repository alone is in the **repository** layer, the hub's `heddle.json`.

## 2. Who needs it, and when, decides its carrier

- Every agent of either engine, all the time: the `agents-file` target, which renders into `CLAUDE.local.md` and `AGENTS.override.md`.
- Claude agents alone: `claude-file`, or `claude-prompt` for the system prompt.
  Codex agents alone: `codex-file`.
- Claude's tool permissions and settings: `claude-settings`.
- The orch, all the time: the `orch-prompt` target, or, for a shipped rule, the orch role text under `contracts/orchrole`.
- The orch at one kind of mail: that kind's autonomy stencil under `contracts/stencils/autonomy/`.
- One role at one row: that role's stencil.
- A job's rules that several roles share, such as how a run files a follow-up or what an entry of each type becomes:
  a fragment that each stencil includes, when only stencils need them;
  one spec under `contracts/specs`, printed by its own verb, when the orch, a skill or a heddle file needs them too.
  Every other text of a role that does the job includes or points at it, and no skill body holds the rules.
- A structural rule of the repository's code: an entry of its committed `PATTERN.md`,
  or, in a repository that keeps its rules out of git, an entry aimed at `pattern-file`, which renders into `PATTERN.local.md` and `pattern.local/`.
- How a command is used: its skill, such as `ly:board`, or its `--help`.

An entry that fits only some repositories carries a condition, so it reaches only those:
`lym heddle set <slug> --when-tracks '<glob>'` renders it only where the repository tracks a file matching the glob.

## 3. A rule stands in one place

Choose the place where the rule is already loaded for every agent it concerns.
When no carrier reaches exactly those agents, fix the loading; never copy the text.
A short pointer, such as "written by the rule on X", is fine where it helps the reader.

## 4. A rule names no count, model or bound

A rule names the command that shows them instead, such as `lym board profiles`.
