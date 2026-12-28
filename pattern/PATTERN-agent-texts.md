# PATTERN-agent-texts

An instruction to agents stands once, in its right place.

## One text per job

Each job lym instructs its agents in, such as how a run files a follow-up,
has its rules in one shipped text, so no two copies drift apart.

- When only stencils need them, the text is a fragment that each stencil includes with `{{template "<name>"}}`.
  When the orch, a skill or a heddle file needs them too, it is a deployed spec under `contracts/specs`,
  and `internal/specverb` builds the read-only verb that prints the hub's copy of it.
- A skill body never holds a job's rules.
- Every other text that needs the rules includes the fragment or names the verb or spec, and restates none of them.
  It may say what its own reader does about a rule, never the rule again.
- A rubric includes the rule its writer follows, and adds only the class and severity of a breach.
- A pointer names the fragment, the verb or the spec, so a search for a renamed one finds it.

### What holds the job texts

`contracts/stencils/jobtexts_test.go` scans every text lym ships to agents, its leading comment removed.

- The scan counts, for each set of texts, the lines of `repeatedLineMinWords` words or more
  that the set shares word for word, list markers and case aside.
  A set fails when it has no entry in `repeatedLineList`, or shares more lines than its entry records.
  The list only shrinks, and an entry higher than what its set still shares fails too.
  Codex's engine blocks are left out, since each says in Codex's terms what another engine's copy says.
- The table `jobPhraseRows` names each job, the text that owns it and phrases only its rule uses.
  Such a phrase fails in any other text.
  The change that merges a job's copies into one text adds the job's row.
- Bound: a rule retold in words that avoid every phrase passes both scans,
  and so do instruction text held in a Go string and a hub's own edited copy of a stencil; review holds those.
- Bound: the scan cannot tell a raised or added entry of `repeatedLineList` from an original one,
  so review holds the list closed.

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

The rules on heddle rendering, lym's instructions in code and placing are held by review alone; no test enforces them.
