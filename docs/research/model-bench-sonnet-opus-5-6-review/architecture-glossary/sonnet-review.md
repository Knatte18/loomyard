---
verdict: APPROVED
findings:
  - id: F1
    severity: LOW
    class: consistency
    location: docs/architecture/overview.md:49
    summary: "Two rewritten sentences say the package map lists the shared infrastructure packages, but shared packages such as internal/fslink, internal/beneath and internal/configreg have no line in it (also docs/architecture/overview.md:3135)"
    fix: "In docs/architecture/overview.md, make line 49 read `What modules share is a thin layer of infrastructure packages.` and line 3135 read `The user-facing modules sit on a thin layer of shared infrastructure packages.`, dropping the `which the [package map] (#status) lists` clause from both, so neither claims the map is complete."
    origin: lens:code-scope
  - id: F2
    severity: NIT
    class: design
    location: docs/architecture/glossary.md:35
    summary: "The tapestry row calls it the recipe with every step, but it holds only the rows of motif and arras, not those of darn, sampler, hardener, raddle or pawl"
    fix: "In docs/architecture/glossary.md line 35, make the third column read `The recipe that discusses, plans, builds and lands a task, which is motif followed by arras.`"
    origin: handler
  - id: F3
    severity: NIT
    class: design
    location: docs/architecture/overview.md:463
    summary: "The added loggerconfig line says logger.yaml sets how many trace files are kept, but its count key counts trace groups"
    fix: "In docs/architecture/overview.md line 463, make the description read: the `logger.yaml` config: how long trace files and how many trace groups are kept."
    origin: handler
---

The diff makes the change the entry asks for.
The word list moved with the same blob, the glossary has its three columns and is linked from both places,
`shared-libs/` is gone, and a search outside `_lym` and `.lym` found no remaining mention of the folder or of the old path.
The `Loosened-Check:` trailer names the widened allowlist and a counted cause, which matches the glossary's `warp` and `weft` rows.

`lym gate test`, with no package or tier named, passed its tier0 run, tier0 guards and tier1 guards.
It ran no other tier.

### [LOW] Rewritten sentences claim the package map lists the shared packages

**Location:** `docs/architecture/overview.md:49`, `docs/architecture/overview.md:3135`
**Issue:** The entry asks the text to say what is true now.
`overview.md` has no mention of `internal/fslink`, `internal/beneath`, `internal/fabriclayout`, `internal/configreg`, `internal/editdirective`, `internal/parentdirective` or `internal/secretpath`, all shared between modules by their purpose.
A reader who follows the link for the shared layer gets only part of it.
Rewording is proposed over adding lines, since the entry asks for a line only for a package the map lacks and the deleted folder listed none of these.

### [NIT] The tapestry row overstates what the recipe holds

**Location:** `docs/architecture/glossary.md:35`
**Issue:** `tapestry-recipe.yaml` is the Motif and Arras blocks.
Rows such as `Darn-Write`, `Sampler-Session`, the Harden ring and `Beam-Up` belong to other recipes.

### [NIT] The loggerconfig map line says files where the config counts groups

**Location:** `docs/architecture/overview.md:463`
**Issue:** `internal/loggerconfig/template.yaml` describes `trace_retention_count` as the number of trace groups with no running process that the exit sweep keeps.

## Rejected

- The affected-set lens rated the package-map claim MEDIUM; it is the same defect as the scope lens's finding and is kept once as F1 at LOW, since only a documentation pointer is incomplete.
