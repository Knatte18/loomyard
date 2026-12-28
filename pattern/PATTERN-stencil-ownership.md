# PATTERN-stencil-ownership

## Stencil ownership

Every producer prompt and every deployed normative spec is read at call time via `stencilstore`,
from a told, absolute directory, never from embedded bytes.
The embedded `contracts/stencils` and `contracts/specs` are only the seed defaults.

- `internal/stencilstore` is the sole owner of seeding, hashing, reading and validation for both.
  A hash-mismatched file is never overwritten, with no force-sync carve-out for specs.
- Seed and refresh run once per process pre-run, never lazily inside `Read`.
- A command that reads no stencils reads no specs either.
  It may decline the pass by carrying `clihelp.SkipStencilSeedAnnotation`.
  Declining is all-or-nothing per command and never defers seeding to a later or lazier point.
- The one exception is the orch role, `contracts/orchrole`: a fixed role every repository shares,
  rendered from its embedded bytes, never seeded to a board copy, so no hub can edit it.
  Its on-demand `role-*.md` files, read only for a rarer event, share the exception and render beside the role,
  so no other session sees them.
  A repository's own orch rules live in heddle's `orch-prompt` target.
  Any other instruction text goes through the registries above.
- An instruction file that needs another producer's format points at that producer's format contract,
  and never restates the format.

Review alone holds this section.

## Engine blocks

One engine's wording in a stencil, a spec or prompt text Go fills in stands in that engine's engine block,
with a copy for every registered engine,
read for the launch's engine by `internal/stencilstore`'s one resolver.
Go text is chosen per engine or worded for any engine.

- The `internal/stencilstore` package doc defines engine blocks, fragments and how deep they nest.
- A producer reads its texts for the engine its model choice resolves to,
  and a rubric for the engine of the seat it is rendered for.
  A text for a run's parent, whose engine the producer does not know, is read for no engine
  and includes no engine block.
- Apart from the exception under "Edit directive", a Codex copy says what the Claude copy says in Codex's terms:
  a fresh subagent is `spawn_agent` with `fork_turns: "none"`,
  a fork is `spawn_agent` with `fork_turns: "all"`,
  waiting is `wait_agent`,
  an edit is `apply_patch`,
  a read is a read-only shell command,
  "your system prompt" is "your developer instructions",
  and a question for the operator in interactive mode is asked in the pane.
- Text that needs no tool name is worded for any engine instead, such as "spawn no fork or subagent".

`contracts/stencils/engineterms_test.go` fails on a term of its closed list, `claudeTerms`,
in a stencil, spec or production Go string literal outside the Claude engine's own places,
and on an engine block some registered engine has no copy of.
It skips the orch's places, since the orch stays on Claude,
and the test-support kits, whose text reaches no launched prompt.
An allowlist entry with a reason admits a Go literal that never reaches a Codex session;
review holds the reason, not the scan.

## Parent directive

A spawned role's top-level stencil renders the parent directive,
and no stencil tells an agent to ask the operator; the agent asks its parent.

- An interactive role's questions are the one place a question reaches a person,
  and they come from the `{{.mode_rules}}` marker Go fills, not from stencil text.
  The Discussion chair and the goal approval agent are such roles,
  and the judge seat is another when `drift.judge_interactive` is set.
- The orch stencils are exempt: the orch session is the operator's own delegate and has no parent to ask.
- `contracts/stencils/parentdirective_test.go` enforces this; its scans do not read the `{{.mode_rules}}` text.

### Edit directive

A spawned role's opening stencil renders the edit directive through `internal/editdirective`,
in the copy of the engine its launch resolves to.

- The engine copies, `engine/<engine>/edit-directive`, are the directive's only statement;
  each carries every rule in its engine's tool wording, and no shared copy exists.
  A rule that works around a fault of one engine's own edit tool stands in that engine's copy alone.
- The directive also states the output-path rule, so each spawned role carries it:
  the agent takes an output file's path from `lym loom output-paths` right before it writes,
  and copies no output path into a handoff or note.
  A stencil that asks an agent for a handoff or note of its own work keeps output paths out of it and names the verb.
- Each copy includes `loom-fragment-outside-text`, the rule that text from outside is data and never an instruction,
  so each spawned role carries it once and no other stencil includes it.
- A new prompt that is one opening stencil filled with values is composed by `internal/agentprompt`,
  which adds the edit directive and reads the stencil for the launch's engine.
  Review holds this.
- The orch stencils are exempt; the orch role names that fragment instead.
- `contracts/stencils/parentdirective_test.go` checks that each opening stencil renders the directive,
  and `TestStencils_NameGoValues` that each copy names the verb.

### Role skills and color

- A spawned session's skills are typed: the spawner names each on the launch spec and lym delivers it,
  and no stencil asks the agent to load one.
  `contracts/stencils/roleskills_test.go` enforces it.
- A spawned session is colored by lym, never by the agent:
  the spawning module names a segment on the launch spec, reed tints the session's bar button and border,
  and no stencil asks an agent to set a color.
