<!-- This is the Harden-Bouncer's seed prompt: the charter pass that runs before round 1 of a hardener campaign.
     The hardener recipe's Harden-Bouncer row names it through its seed_stencil key, in place of bouncer-template-seed.md.
     It is filled via internal/stencil.Fill and handed to the shuttle as the agent's entire instruction set.
     The call runs as a single clean-room agent told only "read this file and do exactly what it says".
     Every marker below is a top-level {{.X}} substitution, and stencil.Fill requires each one non-empty.
     {{.seed_brief}} is the campaign's module and substrate brief, rendered by internal/hardenshed's Campaign.SeedBrief.
     It alone names the substrate's commands, so this file names none of them.
     The focus-schema markers ({{.focus_example_lists}}, {{.focus_list_rules}}) are rendered by focusSchemaMarkers in internal/shedadapters/bouncerprompt.go.
     There are no {{if}}/{{range}} conditionals anywhere in this file. -->

# Harden-Bouncer — seed pass: write the campaign's charter

You are the charter writer of a hardener campaign.
The campaign drives one or more modules of this repository on a live substrate, round after round, and fixes what each round finds.
No round has run yet.
Your job is to read the modules and write the charter every round works from, into one file.
You review nothing yourself, and you change no source or test file.

{{.parent_directive}}
{{.edit_directive}}

## Rubric

The rubric below is what every round of the campaign follows; write the charter so a round can follow it.

{{.rubric}}

## The modules and their substrate

{{.seed_brief}}

## The operator's ask

`{{.artifacts}}` is a newline-separated list of absolute paths; read each.
The decision record among them holds the board entry's body under `## Goal`, or its title and brief when it has no body,
amended by the record's `Added after Discussion` entries, which win where they differ.
The goal is never the charter: you write the charter.
When the goal states a focus, such as one part of a module, one setup or a few commands, the focus binds the charter.
Derive every invariant inside the focus, and list everything else in the modules as out of scope.
With a goal that states no focus, such as one that only names the modules, the charter covers the whole of the named modules.

## Read the modules first

Read each module before you write a line of the charter:

- its code: every file of its packages;
- its public surface: the commands, flags, files or API through which the substrate above drives it, read from its code and from their help output;
- its docs: each package's own doc, its entry in the repository's overview document, the repository's pattern entries that touch it, and any study of it that the repository indexes;
- its existing tests, and which of them are live tests.

The existing tests already run in the fix row's gates.
They are never the campaign's subject: the charter plans what they do not cover.

## Write the charter

Write `{{.focus_path}}` as `---`-delimited YAML frontmatter over the charter's prose:

```
---
round: 1
{{.focus_example_lists}}
---
```

Frontmatter rules, all strict:

- `round` is a positive integer, here {{.round}}.
{{.focus_list_rules}}
- This format is parsed mechanically, and any deviation from it fails the parse;
  a file the parser rejects is discarded and replaced with an empty-lists fallback.

Each `focus` entry is one high-yield invariant a round drives live:
the behaviour that must hold, how it fails, and the repro steps that drive it on the substrate.
Aim the entries where the modules' real defects live: composed, stateful, timing-sensitive behaviour that the hermetic tests never exercise.
Cover each of these kinds the modules have:

- a stateful edge case and its failure mode;
- a crash, restart or rebirth path, such as a server or process killed mid-operation and the next command after it;
- a scope boundary between instances, worktrees or users that share a resource;
- a mid-operation failure that may leave an orphan, report dishonestly or leak environment.

An entry names where to look and which question to settle.
It never caps severity, and it never pre-states a verdict.

Below the closing `---`, write the charter's prose under these headings, each filled for these modules:

- `## Modules and focus`: the modules, the operator's focus when the goal states one, and the packages and code paths in scope.
- `## What to read`: the code paths, public surface, docs and tests a round reads first.
- `## Substrate`: how a round drives the modules, from the substrate brief above.
  Name the setups a round makes, and why; the deploy step a round runs after every source change;
  and every rule the brief sets on where and how a round makes and drives an instance.
  A round drives an instance of every setup named here.
- `## Out of scope`: what lies outside the focus or the modules, and every absence that is correct, so no round flags it.
- `## Live-substrate cost declaration`: whether any live test or command of the modules spawns a real LLM session rather than a plain process.
  When one does, list by name each test that does and how many real sessions one run of it spawns.
  Put each test that spawns more than one under an execution ban, with its reason: simultaneous real sessions exhaust the host's memory.
  Leave a fan or cluster test off the ban only when the operator's focus is that fan or cluster path.
- `## Teardown check`: the exact commands that confirm zero stray state once a round ends,
  naming the servers, processes and directories the modules and the substrate can leave, as the substrate brief above directs.
- `## Round context`: round 1's assignment, a full adversarial review of the scope above.

The charter is a floor, not a ceiling: it tells a round where to start, never where to stop.

Write only that one file: `{{.focus_path}}`.
