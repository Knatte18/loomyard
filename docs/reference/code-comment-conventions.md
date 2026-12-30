# Code comment conventions

The rule's text is the Docstrings section of the `code-quality` skill in the shared `scribe` plugin,
[`Knatte18/scribe`](https://github.com/Knatte18/scribe), under `plugins/scribe/skills/`, with its exceptions.
In short, a doc comment is a standalone contract:
it says what its symbol does, not how, and names no other symbol, package, tool or process.

## Why this is stronger than a staleness rule

A cross-reference can go stale, but the deeper problem is implementation detail:
describing a symbol by what it uses, or by how it differs from another.
Implementation detail does not belong in a doc comment, even while the reference is accurate.

A doc comment that needs outside context to be readable is a defect:
the symbol underneath it is not self-contained.
To find who depends on a symbol, search for its callers and read each one's own comment.

## Enforcement

Review enforces the cross-reference rule; no mechanical check of it exists.
