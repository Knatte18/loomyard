---
verdict: APPROVED
findings:
  - id: F1
    severity: LOW
    class: consistency
    origin: lens:code-affected-set
    location: docs/architecture/overview.md:49
    summary: "Two rewritten sentences (lines 49 and 3135) say the package map lists the shared infrastructure packages, but the map has no line for several of them, such as internal/clihelp, internal/fslink, internal/stencilstore and internal/configreg."
    fix: "In docs/architecture/overview.md, reword both sentences so they promise no complete list. Line 49: \"What modules share is a thin layer of infrastructure packages, each described in its own package documentation; the [package map] (#status) has a line for many of them.\" Line 3135: \"The user-facing modules sit on a thin layer of shared infrastructure packages, many of which have a line in the [package map] (#status).\" Keep one sentence or clause per line, as the file does. No map line needs to be added for this finding."
  - id: F2
    severity: LOW
    class: consistency
    origin: handler
    location: docs/architecture/overview.md:466
    summary: "The added map line for internal/proc says its reads and signals of processes work on Linux and Windows, but the package doc says the process readers, signal senders and cgroup readers work on Linux only, with a few exceptions."
    fix: "In the internal/proc line of the package map in docs/architecture/overview.md, replace the text after the path with: \"process starts with no window or detached from their parent, and memory caps, on Linux and Windows, and the reads and signals of processes, most of them on Linux only\"."
---

The diff does what the board entry asks, and two added statements in `overview.md` are not quite true.

`lym gate test` passed: tier0 had 30379 passed, 0 failed and 481 skipped, and the guard tests of tier0 and tier1 passed too.
That run covers no other tier.

What the focus directive asked, and the answer:

- **Glossary completeness.** I found no missing word.
  I checked the module list of `lym --help`, the packages under `internal/`, the recipes and their row names, the role constants
  and the stencil families, and searched the code for other textile words.
  `treadle`, `webster` and `jacquard` survive in the repository only as retired names, tests and recorded data.
- **Glossary rows.** Each word names something that exists, and no row contradicts the package docs, recipes and stencils I read.
  The table has three columns, with no candidates and no translations.
  Leaving out `draft`, `driver`, `note` and `mending` is explained in the change description.
- **Package map.** Not every package has a line; see F1 and `## Rejected`.
  Seven of the eight added lines agree with their packages; F2 is the eighth.
- **Deleted folder.** No tracked file names `shared-libs/`, and no link to one of its files is left.
- **Moved word list.** The blob is the same before and after, `3968f27bc`.
  The file has no relative links, and the link to it resolves.
  Both allowlist entries are needed, and the `Loosened-Check` figure of 2 lines matches the new glossary.

### [LOW] Two sentences say the package map lists all shared packages

**Location:** `docs/architecture/overview.md:49`, and the same claim at `:3135`

**Issue:** Before the diff these sentences pointed to a page with its own list of shared libraries.
They now say the package map lists the shared infrastructure packages.
The map has no line for `internal/clihelp`, imported from 43 directories, `internal/stencilstore`, imported from 37,
`internal/configreg` or `internal/fslink`.
A reader who trusts the sentence concludes that those packages do not exist or are not shared.

### [LOW] The map line for `internal/proc` claims too much for Windows

**Location:** `docs/architecture/overview.md:466`

**Issue:** The line ends "and the reads, signals and memory caps of processes, on Linux and Windows".
The package doc, `internal/proc/doc.go`, says of the process readers, the signal senders and the cgroup readers
that they "work on Linux only".
On Windows `TreeSample`, `ListProcesses` and `ListStats` return `errors.ErrUnsupported`, and `SignalGroup` returns `ErrNoProcessGroup`.
The memory cap and the window and detach starts do work on both.

## Rejected

- The package map still lacks dozens of packages, raised as a MEDIUM `scope` finding by lens code-scope:
  the entry says to "add a line there only for a package it lacks", which limits additions and does not order the map completed.
  The gap is older than the diff, and the change description names it.
  The part the diff did introduce, the claim that the map lists the shared packages, is kept as F1.
