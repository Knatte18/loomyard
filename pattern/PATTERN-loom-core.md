# PATTERN-loom-core

Deciding a loom verb: its rules in `loomcore` over read facts, as tier0 rows;
`loomcli` keeps reads and effects, tested by broad flows via exported verbs, never by a test of a core rule.

A hub test trimmed alone comes back in later changes;
moving the rules out and capping the fixture builder calls keeps a hub step for what needs a hub.

## The core

A choice a `lym loom` verb makes over what it read is a function of `internal/loomcore`.

- Its input is the facts the verb read: plain values in the core's own types,
  never a type of a package that reads the hub.
  Its output is what the verb acts on: a refusal with its way forward, a choice, a path list or a notice.
- Where a choice turns on reads made one after another, the facts say which read is due next,
  so the verb reads no more than the choice needs and in the same order as before.
- The core imports only the standard library and does no I/O ([PATTERN-leaf-packages](PATTERN-leaf-packages.md)).
- Each rule has tier0 rows in `internal/loomcore`, its expected values taken from literals.
- A refusal or way forward that moves into the core keeps its words.

## The verbs and their tests

`internal/loomcli`'s tier1 and tier2 tests are broad flows.

- Such a test copies a shared hub template and enters through a `lym loom` cobra verb, an exported function,
  a deps constructor the verb's wiring calls, or a `loomCLI` wiring member
  (a method the verb calls to build its seams, or a seam field that wiring sets).
  It never enters through a helper below such a constructor or member.
- It keeps the steps that need a real repository: a real commit, a merge, a merge base, rename detection or a push.
- A test that asserts a rule a `loomcore` row decides is deleted.
- A rule a landing or push engine owns, such as `internal/landingshed`'s or `internal/runpusher`'s,
  is tested in that package, and a `loomcli` test of it is deleted too.
- A new hub step extends a family's broad test or becomes a tier0 row where its rule lives.
- Tier0 tests of `internal/loomcli` that build their facts by hand and run no git stay.

A goto guard whose refusal text or lazy read belongs to another package stays in `internal/loomcli`,
such as `aheadCheckGotoGuard`:
a function over injected reads, with tier0 rows in `internal/loomcli`.

`TestLoomcliTests_StayWithinTheBuilderCallCap` in `internal/loomcli` caps the fixture builder call sites.
Review holds the rest.
