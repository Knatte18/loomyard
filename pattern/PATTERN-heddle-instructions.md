# PATTERN-heddle-instructions

## Heddle rendering

Rule: Rendering heddle entries into a file or prompt:
only via `heddleengine`, from its shipped layer, Bolt's `heddle.json` and, under `heddle.lym_override`, lym overrides;
each `heddle.json` written only via `lym heddle` or, for Bolt's, its replayer;
fabric names no heddle file.

Heddle's instruction text is stored once per layer and rendered from those stores, never from a copy.
`internal/heddleengine`'s `doc.go` describes the layers, targets and rendered files.

- `internal/heddleengine` is the only package that reads the layers and renders them.
  Fabric hands it paths and events.
- Another module's verb, such as `lym orch rules`, writes `heddle.json` only through the write path
  the `lym heddle` verbs share.
- The verbs alone write `heddle-lym-override.json`; no verb writes a shipped entry.
- Heddle's file targets are the one place a per-worktree file lym seeds is declared, so a new such file is a new target.
  Its path joins the exclude list in fabric's config template,
  and a hub that sets its own list gains the path through a config reinterpretation.
- A Claude setting every session of a worktree shares lives only in the `claude-settings` target;
  one that differs per session or role lives only in the `--settings` document a session is launched with.
  Effort defaults come from `agents.yaml` through a derived entry, never from a copy in an entry.
- The `board-policy` skill names, for each kind of step, the `lym board policy` topic whose spec holds its rules.
  A hub adds or tunes board rules in its heddle entries, never in a plugin skill,
  which changes only with a release and holds for every hub.
- A `pattern-file` entry is one PATTERN entry, under its lower-cased ID as the slug and aimed at no other target.
  `internal/pattern` holds the entry text's shape and the file's; `heddleengine` only stores, orders and renders.
  An ID a committed `PATTERN.md` holds too is read from the committed file.
  A run writes such an entry only at its landing,
  through the shared write path, once the code is on the parent branch.
- Heddle shows its shipped and repository layers in files at the Bolt checkout's root,
  which `heddleengine.BoltFiles` lists, and only their render functions write them.
  A new one is a new row of that list, which every writer renders and the replayer claims.

## Lym instructions in code

Rule: Writing lym's own instructions to agents:
in lym's code, its stencils and specs, or an entry of heddle's shipped layer in `internal/heddleengine`;
never in a hub's `heddle.json`, which holds only a repository's own instructions.

## Placing an instruction

Rule: Adding or moving any instruction to agents:
in the layer and carrier `internal/heddleengine/placement-rules.md` names, once,
where it is already loaded for every agent it concerns.

It also bars copying a rule's text, and naming a count, model or bound in a rule.

Held by review alone; no test enforces it.
