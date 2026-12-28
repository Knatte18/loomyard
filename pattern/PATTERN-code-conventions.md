# PATTERN-code-conventions

- A package's `doc.go` documents that package only;
  a rule other code must follow is a PATTERN entry, never a `doc.go` paragraph,
  unless it does not earn an entry:
  it then stands in the doc of the package it concerns, or in the failure message of the test that enforces it.
- A name or path that can go stale is one named constant, declared once and referenced everywhere,
  never a repeated literal.
- lym runs on any repository, so it hard-codes no language, engine or code branch:
  each is read from config, the repository's git state or a table row keyed by name.

## No hard-coded choice

- **Language.** A language is a row of `internal/langtable`, as PATTERN-language-table sets out;
  no code path branches on a language literal outside it.
  A new language is a new row, never a new branch in the callers.
- **Engine.** An agent engine is chosen by config and reached through shuttle's provider seam;
  no caller names an engine.
- **Branch.** A code branch name is read from git or from lym's own records,
  such as the parent branch, the default branch or the pairing's suffixed name.
  No code path names `main` or any other code branch.
  A branch lym itself owns inside its records namespace is a named constant defined once in fabric,
  never a literal at a use site.
  Such are the one-repository board branch `main` under `refs/lym/heads/`,
  and the `lym-bolt` branch of the retired layout that the clone's refusal names.
  Neither is read from git by design, and only fabric knows the hub layout.
- An existing literal of any of the three is debt:
  a change that touches it moves it into the table, config or git read, and never adds another.

Review holds this entry; the language table's own tests belong to PATTERN-language-table.
