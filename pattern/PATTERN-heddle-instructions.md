# PATTERN-heddle-instructions

Heddle entries are rendered only via `heddleengine`,
and lym's own instructions live in its code, stencils, specs or heddle's shipped layer.
Every instruction is placed by heddle's placement rules.

## Heddle rendering

Rule: Rendering heddle entries into a file or prompt:
only via `heddleengine`, from its shipped layer, Bolt's `heddle.json` and, under `heddle.lym_override`, lym overrides;
each `heddle.json` written only via `lym heddle` or, for Bolt's, its replayer;
fabric names no heddle file.

Heddle's instruction text is stored once per layer and rendered from those stores, never from a copy.

- The shipped layer is `shipped.json`, embedded in `internal/heddleengine`.
  It holds lym's own entries and changes only with a lym release.
  Its glossary entry, `lym-glossary`, is embedded from `glossary-core.md` beside it,
  which holds the glossary's everyday terms.
  `glossary.md` beside it is the one copy of the full glossary, which `lym heddle glossary` prints on demand.
- The repository layer is `heddle.json` at the Bolt checkout's root.
- An entry of any layer may carry a condition: it renders only where the repository tracks a file matching a glob.
  A render, a show and a session's passages check it at the worktree's anchor, through fabric's tracked-file query.
- A hub's lym overrides sit in `heddle-lym-override.json` beside the Bolt checkout's `heddle.json`.
  A render reads them only while the hub sets `heddle.lym_override`.
- The `lym heddle` verbs and heddle's Bolt replayer are the only writers of `heddle.json`.
  Another module's verb, such as `lym orch rules`, writes it only through the write path the `lym heddle` verbs share.
- The verbs alone write `heddle-lym-override.json`, which the replayer leaves unclaimed.
  Fabric therefore replays a commit of it as a plain cherry-pick.
- No verb writes a shipped entry.
- `internal/heddleengine` is the only package that reads the layers and renders them.
- It renders file targets at a worktree's anchor, beside the repository's own CLAUDE and AGENTS files.
  It does so through:
  - fabric's worktree seam;
  - `lym heddle render`;
  - `lym heddle set`, `remove` and `import-pattern`, and a run's landing write of its local PATTERN changes,
    which render into every live worktree of the hub after a save;
  - the hub config reconcile, which renders into every walked worktree once per lym build.
- It renders a session's appended system prompt through shuttle's prompt seam.
- Fabric hands heddle paths and events and names no heddle file.
- Heddle's file targets are the one place a per-worktree file lym seeds is declared, so a new such file is a new target.
  Its path joins the exclude list in fabric's config template,
  and a hub that sets its own list gains the path through a config reinterpretation.
- Claude Code's worktree settings, `.claude/settings.local.json`, render from the `claude-settings` target.
  The shipped layer holds lym's hub-wide Claude settings there, and a repository's entries add to them.
  The effort defaults come from `agents.yaml` through an entry heddle derives at each render,
  never from a copy in an entry.
  A setting every session of a worktree shares lives only there;
  a setting that differs per session or role lives only in the `--settings` document a session is launched with.
- A skill target renders a project skill's `SKILL.md` under the anchor's `.claude/skills`, its frontmatter first.
  The `board-policy` skill is one: its shipped entry names, for each kind of step,
  the `lym board policy` topic whose deployed spec holds the step's rules,
  so a stencil and the orch read the same text the skill points at.
  A hub adds or tunes board rules there, never in a plugin skill,
  which changes only with a release and holds for every hub.
- The `pattern-file` target renders a repository's PATTERN rules into `PATTERN.local.md`,
  for a repository that keeps them out of git.
  Each entry is one PATTERN entry, under its lower-cased ID as the slug and aimed at no other target.
  `internal/pattern` holds the entry text's shape and the file's,
  and `heddleengine` only stores, orders and renders the entries.
  An ID a committed `PATTERN.md` holds too is read from the committed file.
  A run writes such an entry only at its landing: Finalize applies the changes the decision record declares,
  through the write path the `lym heddle` verbs share, once the code is on the parent branch.
- Heddle shows its shipped and repository layers in files at the Bolt checkout's root, one per thing a reader looks for.
  `heddleengine.BoltFiles` lists them, and only their render functions write them:
  the `lym heddle` write path after each save, heddle's Bolt replayer after each replay,
  and the hub config reconcile's board write once per lym build.
  A new file is a new row of that list, which every writer renders and the replayer claims.
- `HEDDLE.md` indexes the others, listing each entry that feeds each file by order, source and slug.
  Each other file shows what one kind of target receives, such as `AGENT-FILES.md` for the agent instruction files.
- `ORCH.md` shows what an orch session reads at its launch: the `orch-prompt` entries, the orch role and its side files.
  The role reaches it through the reader the `lym` program installs,
  since `heddleengine` does not import the orch module.

## Lym instructions in code

Rule: Writing lym's own instructions to agents:
in lym's code, its stencils and specs, or an entry of heddle's shipped layer in `internal/heddleengine`;
never in a hub's `heddle.json`, which holds only a repository's own instructions.

## Placing an instruction

Rule: Adding or moving any instruction to agents:
in the layer and carrier `internal/heddleengine/placement-rules.md` names, once,
where it is already loaded for every agent it concerns.

Held by review alone; no test enforces it.

- Who a rule holds for decides its layer: shipped or repository.
- Who needs it, and when, decides its carrier:
  a heddle target, the orch role, an autonomy stencil, a role's stencil, a fragment the stencils include,
  a spec under `contracts/specs` printed by its own verb, the `board-policy` skill,
  or a command's skill or `--help`.
- When no carrier reaches exactly the agents a rule concerns, the loading is fixed and the text is never copied.
- A rule names no count, model or bound; it names the command that shows them.
