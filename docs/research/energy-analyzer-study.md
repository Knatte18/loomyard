# What energy-state-analyzer holds that lym or scribe can use

```yaml
date: 2026-12-26
commit: 3410eeaf0
by: energy-analyzer-study, darn writer on claude-opus-5-6
status: acted-on
outcome: >-
  ideas 1, 2 and 3 are taken over (`swappable-params-lens-ca1502`).
  Idea 1: the C# `numerics` lens asks for neighbouring parameters a caller could swap.
  The skill lines of ideas 1 and 2 went to the scribe repository by mail.
  Idea 3 is documentation: `docs/languages/dotnet-hub.md` says how a repository's owner turns CA1502 on.
  Ideas 4, 5 and 6 are turned down for now:
  the figures do not justify the length check, and nobody needs the ranking or the duplicate search yet.
```

Six ideas are worth taking over, and the first two are only lines in a skill or a lens.
The tool itself is not worth building into lym:
it reads no Go, and its own recorded C# results hold a clear false positive.
For a C# repository, .NET's own complexity rule gives the most useful part inside the build lym already runs.

Read: [energy-state-analyzer](https://github.com/cardamomcode/energy-state-analyzer)
at `6875797f83a1f7502bb1b9163770a82bfb2042d7` (2026-12-25, just after release 2.6.0), MIT licence.
Nothing from it was built, installed or run.
What it reports for C# is read from its source and from the recorded results in its `parity/golden/`.

## Ideas worth taking over, the best first

### 1. Name the parameters a caller can swap or cannot read

- **The idea:** its `primitive-obsession` and `opaque-boolean` detectors flag
  two neighbouring parameters of the same primitive type,
  two or more booleans in a signature, a boolean parameter that picks between two behaviours,
  and a bare `true` or `false` among other arguments.
- **What it gives:** a swapped pair of `double` arguments compiles,
  and in numerical code it gives a plausible wrong number.
  Nothing in lym asks for this by name.
  `scribe:code-quality` says only "Make the signature strict, so that wrong use is hard to write".
  The C# `numerics` lens names units "mixed or converted inconsistently", not arguments that can change places.
  Only the Rust `api-design` lens mentions "a bool or an Option standing in for an enum",
  and `api-design` is not in the `review-code` fan.
- **What it costs:** two or three lines of text, no code.
- **Where:** scribe's `code-quality`, under "Boundaries", and the `numerics` lens in `internal/lenses/sets/csharp.yaml`,
  which the C# `review-code` fan already runs.
- **Proposed text for the skill:**
  "Give neighbouring parameters a caller could swap types of their own, or make the call name them.
  Replace a boolean that picks between two behaviours with two functions or an enum."
- **As a detector it would be noise:** every `(int x, int y)` is a medium finding, which fails its default scan.
  A reviewer can tell a risky pair from a harmless one; the syntax cannot.

### 2. Say how to treat a finding, and when to leave the code alone

- **The idea:** its agent skill sorts each finding as valid, an intentional exception,
  or a fault in the detector or its configuration.
  It forbids weakening a threshold to pass.
  When a change made for a finding leaves the code worse,
  the agent keeps or restores the better version and reports the finding as unresolved.
- **What it gives:** scribe tells an agent how to write a suppression,
  and to split a long function or "answer with that reason".
  It has no general rule for a finding that is wrong, nor one against moving code around only to satisfy a check.
  The nearest rule in lym is the `Loosened-Check:` trailer, which covers assertions and limits in tests only.
- **What it costs:** two lines of text.
- **Where:** scribe's `code-quality`, under "Before you are done".
- **Proposed text:**
  "When a fix for a lint or review finding makes the code harder to read,
  keep the better code and answer with the reason.
  Never loosen a rule or a threshold to pass."
- **One more line from the same skill, for "Functions and files":**
  "When a `switch` is too long, keep it and move the work of its cases into named functions;
  never replace it with a map to shorten it."
  Scribe today only says that a flat `switch` may stay whole.

### 3. Turn on .NET's own complexity rule in a C# repository

- **The idea:** a complexity limit that a run meets before a person reads the code.
- **What it gives:** the .NET SDK ships
  [CA1502](https://learn.microsoft.com/en-us/dotnet/fundamentals/code-analysis/quality-rules/ca1502),
  a cyclomatic complexity limit.
  It is off by default, with a default threshold of 25.
  A repository turns it on in `.editorconfig` and sets the threshold in a `CodeMetricsConfig.txt`.
  With severity `error` a break fails `gate.build`, so the run fixes it like any build error,
  with no new program on the machine or the farm.
- **What it costs:** two files in the C# repository and a short section in `docs/languages/dotnet-hub.md`; no lym code.
  The rule reads the whole repository and knows no base branch,
  so the first threshold must be the highest value already there, lowered later.
  A warning is no use here: the build passes, and nothing hands its warnings to an agent.
- **Where:** the C# repository, on its owner's word.
- **Not tried:** how many methods in a real C# repository pass 25, and what the rule adds to the build's time.

### 4. Check the length of functions a change makes longer

- **The idea:** compare each changed function with its version on the base branch, and report only what got worse.
- **What it gives:** scribe sets 60 lines as the point to consider a split,
  and says what to do "when a lint or a reviewer flags it".
  No lint in lym does: the only length check on code is 1000 lines per Go file, for this repository alone.
  No lens and no line of the code review rubric names function length.
- **How large the problem is here:** small for new code, as the table shows.

  | date | functions | over 60 lines | over 100 | over 200 |
  | --- | --- | --- | --- | --- |
  | 2026-09-26 | 2034 | 153 (7.5 %) | 52 | 12 |
  | 2026-10-26 | 8124 | 382 (4.7 %) | 119 | 23 |
  | 2026-11-26 | 13178 | 515 (3.9 %) | 157 | 29 |
  | 2026-12-12 | 18970 | 638 (3.4 %) | 172 | 32 |
  | 2026-12-26 | 21305 | 641 (3.0 %) | 163 | 25 |

  Counted with `awk` over production Go files,
  from a line that opens with `func` to the closing brace in column one, one-line functions left out.
  In the last two weeks 2335 functions came and only 3 more, net, are over 60 lines.
- **What it costs:** a small package and a finding in a `lym loom lint-*` verb.
  The quarry library lym links already gives each symbol's first line, end of signature and last line
  in Go, C#, Python, TypeScript and Rust,
  so one check could cover every language without a new parser.
- **Where:** beside `lym loom lint-limits`, which already compares test counts with the merge base.
  It should be a report to the writer and the reviewer, never a gate failure,
  since scribe allows a long function that has no nameable parts.
- **Recommendation:** build it only if C# runs turn out to write long methods;
  the figures above do not justify it for this repository.

### 5. Pick what to refactor by how often a file changes

- **The idea:** `--hotspots` ranks files by commits times score over six months.
  It follows renames, and skips merges, commits that touch more than 50 files,
  and commits listed in `.git-blame-ignore-revs`.
- **What it gives:** a reason to split one file before another.
  The same count of commits on this repository, set beside file length, points at a few files:

  | file | commits | lines | longest function |
  | --- | --- | --- | --- |
  | `internal/loomcli/wiring.go` | 110 | 1407 | `wire`, 676 lines |
  | `internal/gatecli/run.go` | 105 | 974 | `runTest`, 295 lines |
  | `internal/shuttleengine/run.go` | 75 | 1704 | `launch`, 133 lines |
  | `internal/boardcli/cli.go` | 72 | 1416 | `storeVerbs`, 620 lines |
  | `internal/battencli/wire.go` | 68 | 1593 | `wire`, 716 lines |

  Many of the most changed files are `doc.go` files, led by `internal/gatecli/doc.go` with 184 commits.
  A package doc that changes in every other task costs reads and merge conflicts, which is a finding of its own.
  This count follows no renames, so a moved file is counted low.
- **What it costs:** nothing to use once: it is one `git log --numstat` command.
  A `lym report` verb would be a small task, and is not needed until someone asks for the ranking twice.
- **Where:** as grounds for a refactoring task.
  It does not fit the upkeep run, which runs tests and files a note per failure: a ranking never passes or fails.
  Nor does it fit `lym rewrite`, which covers every file and changes comments alone.

### 6. Try the search for duplicates once, on a C# repository

- **The idea:** `--duplicates` finds functions, blocks and runs of statements with the same syntax tree,
  whatever their names and literals, when they occur at least three times with at least 30 tokens each.
  It lists what the copies call each name they differ in,
  so the reader sees how many parameters a shared function would take.
- **What it gives:** agents that work in separate runs write the same helper again, and a review sees only its own diff.
  Nothing in lym compares code across files.
- **What it costs:** the trial is one command by hand on a machine with Node:
  `npx energy-state-analyzer <path> --duplicates --report json`.
  It downloads and runs an outside program, so it is the operator's call.
  Our own version for Go would be the largest item here: the original is about 2300 lines of Rust without its test file.
- **Where:** if the trial finds real copies, as grounds for a rewrite or refactoring task, never as a gate.
  The tool too treats the list as evidence and lets it fail nothing.

## The five questions

### Which detectors are there, and what would they find that we miss?

All work on syntax alone, with no types and no name resolution.
"Medium" and "high" fail a scan by default; "low" does not.

| detector | decides by | does lym or scribe cover it today? |
| --- | --- | --- |
| cyclomatic complexity | over 10 paths medium, over 15 high; one-step `switch` cases count as one together | no |
| cognitive complexity | over 15 medium, over 25 high; nesting adds weight | no |
| nesting | deeper than 3 medium, deeper than 5 high | no |
| oversized block | over 10, 15 or 25 steps in a branch, loop, `try` or lambda | in part: scribe's 60 lines per function, unchecked |
| parameter count | over 5 medium, over 8 high | no |
| file coherence | over 12 free functions that share no name, type or call; over 5 functions longer than 20 lines; unrelated classes; many imports | in part: scribe's "one subject" per file; 1000 lines per Go file here |
| god class | over 15 methods over unrelated types | in part, as above |
| inversion | nested `if`s that could be early returns | no |
| match opportunity | an `if`/`else if` chain of three or more branches on one variable | no |
| logical operator as control flow | `a && b()` as a statement | no, and neither C# nor Go allows it |
| magic numbers and strings | any number but 0, 1, -1 and 2 outside a constant; a string compared twice | no |
| primitive obsession, opaque boolean | see idea 1 | barely |
| parse, don't validate | a check that returns its input unchanged | in part: scribe's "Validate outside data where it enters" |
| suppression | an ignore comment that hides nothing | no |

Most of the "no" rows are matters of style that a review may raise but nobody asks it to.
Only idea 1 can hide a wrong result.

### Is it of use in a C# run?

The ideas are; the tool is not, as it stands:

- **It counts `else if` as nesting in C#.**
  Its recorded result for `CyclomaticComplexity.cs` reports a flat chain of one `if` and ten `else if`
  as nested up to 10 deep, at high severity.
  The cause is in `detectors/nesting.rs`, which counts every `if_statement` inside another.
- **It does not know C# test files by their usual name.**
  `is_test_file` accepts `OrderTest.cs` and a directory named `tests`,
  but not `OrderTests.cs` or a project directory such as `Orders.Tests`,
  so expected values in tests are reported as magic numbers.
- **It measures methods, constructors, local functions and lambdas**, not property accessors or operators.
- **Numerical code would drown in magic numbers and swappable `double` pairs.**
- **It is one more program for each machine**: a native binary from npm, which the farm's .NET runs do not carry.

A repository that wants it can still run it by hand or as a GitHub Action, without lym.

### What does its agent skill say?

It says to triage each finding, keep the better code and report what stays unresolved, as idea 2 gives it.
It also says that a clean scan proves neither correct nor good code.
Scribe already covers its advice on names, coherent files, generic `utils` files and reasoned suppressions.
Scribe lacks the triage, the rule for `switch`, and the advice on swappable parameters and flags.

### How do the comparison, the ranking and the duplicate search work?

- **Comparison with a base branch.**
  It lists the files changed since the merge base,
  scores each at both versions with 1, 4 and 9 points per low, medium and high finding,
  and fails when any file's score rises.
  It never sets a rise in one file against a fall in another, which is the part worth copying.
  Three weaknesses make it a poor gate:
  a new or renamed file never fails, one high finding can be traded for two medium ones in the same file,
  and the old version is read from the tip of the base branch, not the merge base,
  so others' landed work can show up as the change's own.
  lym's reviews already read the diff from the merge base, and its ratchets already hold single counts per file or package.
- **Ranking by history.** See idea 5.
- **Duplicates.**
  Each syntax node gets a fingerprint that ignores names and literals;
  nodes that agree are then compared by the pattern in which they repeat their names.
  Repeated runs of statements are found with a suffix array.
  Signatures, imports, comments and test files are left out.
  See idea 6.

For the review rounds only idea 4 is of use, for the upkeep run none, and for picking a refactoring ideas 5 and 6.

### What would each cost?

| idea | way to take it over | cost |
| --- | --- | --- |
| 1. swappable parameters | lines in a skill and a lens | very small |
| 2. treating a finding | lines in a skill | very small |
| 3. CA1502 | config in the C# repository, a doc section | small |
| 4. function length | our own check, on quarry | one small task |
| 5. ranking by history | one command | none, or one small task for a verb |
| 6. duplicates | the tool as it is, by hand | one trial; our own version is a large task |

## Looked at and turned down

- **The tool as a gate step in C# hubs:** the `else if` fault, the test file names and a new program on every machine.
- **Its score, 1, 4 and 9 points per finding:** it adds unlike things, and an agent can lower it without better code.
- **Failing a run on a complexity limit in Go:** few new functions are long,
  and scribe allows a long function that cannot be split well.
- **Magic numbers and strings:** too many harmless findings, most of all in numerical code.
- **File coherence and god class:** guesses from names and types; the reviewer reads the file anyway.
- **Oversized blocks, inversion and match opportunities:** style; the function length of idea 4 catches the worst cases.
- **Reporting an ignore comment that hides nothing:** a sound idea,
  but it needs a linter of our own with ignore comments first.
- **Three copies before code is shared:** scribe already sets the limit at two call sites,
  and nothing here shows that to be wrong.
- **Its ban on `&&` as a statement:** neither C# nor Go allows it.
- **Its GitHub Action, badge, editor views and language server:** they serve people in an editor or on GitHub, not a run.
- **SonarAnalyzer in place of CA1502:** its [repository](https://github.com/SonarSource/sonar-dotnet)
  now carries Sonar's own source-available licence; not studied further.
