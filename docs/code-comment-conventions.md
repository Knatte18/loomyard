# Code comment conventions — Go only for now

> **Status: implemented; a durable convention doc, not a module-design draft.**
> It is the standing rationale for a rule this repository's code follows, so the [documentation lifecycle](overview.md#documentation-lifecycle) does not treat it as a deletion candidate.
> Agents load and follow the rule from the `code-quality` and `golang-code` skills of the shared `scribe` plugin, [`Knatte18/scribe`](https://github.com/Knatte18/scribe), under `plugins/scribe/skills/`.
> This document gives the "why" behind the rule, not the rule text.
> C#/Python versions are deferred until Go is proven.

## The rule

The canonical text is the Docstrings section of the `scribe:code-quality` skill in `Knatte18/scribe`,
with its exceptions.
In short, a doc comment states only what its symbol does and why it exists, as a standalone contract.
It never refers to, compares itself with, or depends on any other named symbol.

## Why this is stronger than a staleness rule

A cross-reference can go stale, but the deeper problem is implementation detail:
describing a symbol by what it uses, or by how it differs from another.
Implementation detail does not belong in a doc comment, even while the reference is accurate.

A doc comment that needs outside context to be readable is a defect:
the symbol underneath it is not self-contained.

## What replaces the lost context: query, not prose

A query answers on demand what this rule keeps out of the text.
`quarry impact <symbol>` (and `refs`) must return a result for every caller.
Each result carries the file:line, the caller's full enclosing function or method, **and its own doc comment**.
To answer "Who depends on X, and why", run the query and read each caller's own self-contained comment.
X's comment never names the caller, and the caller's comment never names X.

The `impact` and `refs` verbs are not implemented; this section documents the intended mechanism.

## Enforcement

Enforcement has two tiers:

1. **Review discipline**, carried by the `code-quality`/`golang-code` skills.
   No mechanical check of the cross-reference rule exists.
2. **Once `quarry impact` and `refs` exist — a lint pass, advisory not a hard gate.**
   It flags any identifier-shaped token in a doc comment that resolves to a symbol outside the current type or package.
   It excludes the exceptions in `code-quality`'s Docstrings section:
   the symbol itself, its signature, a type's members, and stdlib/language contracts.
   The check is mechanical because the rule has no "except when load-bearing" carve-out:
   a hit is always a violation.

Loading the skills does not depend on model discretion, and no stencil asks an agent to load a skill.
The spawning module names the skills on the launch spec, and lym delivers them.
