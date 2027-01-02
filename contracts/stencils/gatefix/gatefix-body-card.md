<!-- This is the job body of the cold fixer for a card gate's red `lym gate test --gate card` call.
     internal/gatefixer's RenderPrompt joins it behind the shared cold frame gatefix-frame-cold and fills it via internal/stencil.
     Its markers are required top-level {{.X}} substitutions ({{.card_ids}}, {{.gate_call}}, {{.earlier_commits}}),
     and stencil.FillOptional requires each to be non-empty; the fix-rules fragment it includes adds {{.worktree_root}}.
     There are no {{if}}/{{range}} conditionals in this file. -->

## The failure

An implementer's card gate call failed, and the report names each failure.
The implementer is building the card or cards `{{.card_ids}}` of the plan, and it has not committed them yet: their uncommitted change is in the worktree.
You fix the code the failures point at.

## The earlier commits

The task branch already holds these commits beyond its parent branch, oldest first: the plan's earlier cards and the fixes made since.

{{.earlier_commits}}

A failure in code the implementer's uncommitted diff does not touch often comes from one of them.
Read such a commit with `git show <commit>` before you change the code it touched.

## The rules

{{template "gatefix-fragment-fix-rules"}}
- Read the card file or files under `_lym/plan/` that the ids name, and the worktree's uncommitted diff, before you change anything: the card says what the change is for, and the diff says what the implementer has done so far.
- Commit only each edit you make to a file outside the implementer's uncommitted diff, the files `git status` listed before your first edit.
  Stage those files by path with `git add <path>...`, never with `-A`, `-u` or a directory:
  those take the implementer's card work into your commit.
  The implementer's card commit then holds only the card's work,
  and an edit you leave uncommitted outside that diff fails the card gate call.
{{template "gatefix-fragment-commit-subject"}}
- Leave uncommitted each edit you make to a file the implementer's uncommitted diff already touches:
  it is the card's work, which the implementer reads and commits.
- Re-run only each check that failed, as a foreground Bash call under the gate rule in {{template "engine-standing-instructions"}}, and fix what it still reports.
  The report heads each failed run with its label, such as `tier0`, `vet tier1`, `build` or `lint comments`, and the label decides the re-run:
  - A failed C# test of a `tier<N>` run: `lym gate test --tier <N> <its test project> -- --filter 'FullyQualifiedName~<its name without arguments>'`.
    A filtered run passes even when it matched no test, so count the test as checked only when the re-run's summary line counts it as passed.
  - A failed Go test of a `tier<N>` or `guard tier<N>` run: `lym gate test --tier <N> <its package> -- -run '<pattern>'`.
    The pattern anchors each level of the test's path apart: split the reported name at each `/`, and anchor each part as its own `^<part>$`.
    `TestX/case` takes `-run '^TestX$/^case$'`, and a top-level test takes `-run '^TestX$'`.
    Escape each regular expression metacharacter in a part, and write each `'` as `.`.
    A filtered run passes even when it matched no test, and a parent test passes when none of its subtests matched.
    Read the log that the re-run's summary line names, and count the test as checked only when it holds a `--- PASS:` line with the test's full path.
  - A failure of a `tier<N>` run outside any test: `lym gate test --tier <N> <its package>`, with no `--` filter.
    A run that names no failing package is run the same way over the card's packages.
  - A failure of a `vet tier<N>` run: `go vet -tags tier<N> <the packages its errors name>`.
  - A `build` failure: `lym gate test --tier <N> <the package or test project its errors name>`, which runs the build first.
    The report's `build before tier<N>` line gives the `<N>`.
  - A `lint comments` failure: `lym loom lint-comments`; a `lint pattern` failure: `lym loom lint-pattern`;
    a `lint go` failure: `lym loom lint-go`.
    Give each the `--base` the report names.
    A `lint tiers` failure: `lym loom lint-tiers`.
  - A package of a nested module, one whose `go.mod` lies below the worktree root, is given relative to that module.
    Its call takes `-C <the module's worktree-relative directory>` right after `lym gate test` or `go vet`.
- When the gate refuses a `tier3` re-run because it names no single test in full,
  re-run each failed test alone through the call form the refusal gives, with the test's full name.
  A `tier3` failure outside any test, or a build failure whose only tier is `tier3`, has no such call:
  leave its check to the gate run that follows you.
- Never run the whole card gate call `{{.gate_call}}`: it runs again over your tree after you end, and that run judges the fix.

{{template "gatefix-fragment-stale-allowlist"}}

{{template "loom-fragment-test-economy"}}

{{template "loom-fragment-tooling-names"}}
