# PATTERN-one-job-text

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

## Enforcement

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
