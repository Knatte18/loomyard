# PATTERN-one-job-text

Each job lym instructs its agents in, such as how a run files a follow-up or how a session learns a tool's behaviour,
has its rules in one shipped text, so no two copies drift apart.

## Rule

- A job's rules stand in one shipped text.
  When only stencils need them, the text is a fragment that each stencil includes with `{{template "<name>"}}`.
  When the orch, a skill or a heddle file needs them too, the text is a deployed spec under `contracts/specs`,
  and `internal/specverb` builds the read-only verb that prints the hub's copy of it.
  A skill body never holds a job's rules.
  Every other text that needs the job's rules includes the fragment or names the verb or spec, and restates none of them.
- A rubric includes the rule its writer follows, and adds only the class and severity of a breach.
- A text may say what its own reader does about a rule, never the rule again.
- A pointer names the fragment, the verb or the spec, so a search for a renamed one finds it.

## Enforcement

`contracts/stencils/jobtexts_test.go` reads every text lym ships to agents, each with its leading comment removed:
the registered stencils, the orch role and its files, the deployed specs, the board policy and the shipped skills.

- A line of `repeatedLineMinWords` words or more that two texts hold word for word counts for that set of texts.
  List markers and case are ignored.
  A set that shares more lines than `repeatedLineList` records for it fails, and so does a set the list lacks.
  The list holds the repeats the texts held when the scan began, and only shrinks:
  a set that shares fewer lines than its entry fails until the entry is lowered,
  and one that shares none fails until the entry goes.
  Codex's engine blocks are left out, since each says in Codex's terms what another engine's copy says.
- The phrase table, `jobPhraseRows`, names each job, the text that owns it, and phrases only its rule uses.
  A phrase in any other text fails, and the failure names the owner.
  Its first row is the edit rule, owned by each engine's edit-directive copy.
  The change that merges a job's copies into one text adds the job's row.
- Bound: a rule retold in words that avoid every phrase passes both scans,
  and so do instruction text held in a Go string and a hub's own edited copy of a stencil;
  review holds those.
  The scan also cannot tell a raised or added entry of `repeatedLineList` from one listed when the scan began,
  so such a change passes,
  and review holds the list closed.
