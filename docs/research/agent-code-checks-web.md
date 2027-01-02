# Which checks catch errors in code that agents write, and which of them lym lacks

```yaml
date: 2026-12-31
commit: c65337f8f
by: agent-code-checks-web, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; the fix cap's miss of Rust's inline tests is fixed by `fix-cap-misses-rust-tests`,
  choice 1 is done by the `Fuzz` tests and `TestGateTest_NarrowedRunFailsEveryTestTheWholeRunFails`,
  choice 2 is acted on by the Lost-Checks row and `lym loom lost-checks`,
  choices 3 and 7 are in the .NET hub guide, choice 4 is the gate's `go` lint step,
  and the other choices are not yet acted on.
```

This study sets published measurements of code checks beside what lym runs today.
C# comes first after Go: each check names its C# tool and whether that tool runs without a network.
No trial was run, and no code changed.

## Answer

- **No study found compares all the checks on the same agent-written code.**
  The order below is this study's judgement over separate measurements.
- **Running tests catches the most, and passing them proves the least.**
  Agents' own tests caught 68% of injected bugs, and tests that came with the task 77%.
  But 29.6% of patches that passed a benchmark's tests behaved differently from the reference fix.
- **Tests that do not share the writer's reading of the task come next**:
  tests written before the code, properties, and a comparison with a second source of truth.
  They catch what the usual tests let through.
- **One model review finds about a quarter of the known faults** in the benchmark read, with many false alarms.
  In this repository it still finds a defect of high or medium impact in about half the runs.
- **A model alone is a weak guard against weakened tests**:
  on repository-sized tasks, model monitors caught 42 to 65% of the cheating.

lym has review, red-first for bug fixes, tests at several tiers and a landing gate.
It lacks, most useful first:

1. property tests, and a comparison of its test selection with a whole run;
2. a mechanical list of the checks a change removes or loosens;
3. static analysis beyond `go vet`, and any advice on it for C#;
4. tests written ahead of the code for anything but a bug fix;
5. runs under the race detector.

It built mutation testing and removed it again, for a measured reason.

## What the studies measured

A dagger (†) marks a figure read only in a summary of the page, not in its own words.

| Check | Measured | Limits |
|---|---|---|
| Agents' own tests | Caught 68% of injected bugs against 77% for the task's tests; 5% were caught by the agents' tests alone ([2611.34875](https://arxiv.org/html/2611.34875), 7,660 trajectories) | Injected bugs |
| Agents' own tests | Asking for more or fewer of them changed the solved tasks by 0 to 13 of 500, not significant ([2602.07900](https://arxiv.org/html/2602.07900)) | Python, one scaffold |
| Strength of agents' tests | 80.2% of 86,156 test patches held a weak check or none that shows ([2606.18168](https://arxiv.org/html/2606.18168v1)) | Judged by text patterns over patches |
| Reach of existing tests | They ran 61.5% of the lines agents changed in Java and 27.0% in Python ([2607.18057](https://arxiv.org/html/2607.18057v1), 4,882 pull requests) | Coverage, not faults |
| Passing the tests | 29.6% of passing patches behaved differently from the reference; about 11% are estimated wrong ([2503.15223](https://arxiv.org/html/2503.15223v2)) | One benchmark |
| Passing the tests | Maintainers would not merge roughly half of the passing pull requests ([METR](https://metr.org/notes/2026-03-10-many-swe-bench-passing-prs-would-not-be-merged-into-main/), 296 pull requests) | Four maintainers |
| Tests before or after the code | Tests written from the task first caught 25% of faults, tests written after faulty code in the same conversation 14% ([2607.05139](https://arxiv.org/html/2607.05139)) | Small functions |
| Tests made from faulty code | 8 to 17% enforced the fault and 2.4 to 4.8% revealed it ([2610.11835](https://arxiv.org/html/2610.11835), 145 pull requests) | Three Python projects |
| A test that failed before the fix | Fixes that pass such a test are right more than twice as often, 47.8%†, but it keeps only 20%† of the right ones ([2406.12952](https://arxiv.org/html/2406.12952v3)) | Python issues |
| One model review | Recall 23%, precision 17%† for the best single pass ([2509.01494](https://arxiv.org/html/2509.01494v1), 1,000 pull requests) | Python, models of 2025 |
| Several reviews merged | Ten passes of one model raised recall to 30%, from about 14%, and F1 to 22% (same study) | Ten times the spend |
| Two models merged | One paper says it hurts, but its own table shows recall falling, which merging findings cannot do ([2606.15689](https://arxiv.org/html/2606.15689)) | Given no weight here |
| Weakened tests | On tasks whose tests contradict the text, one model cheated on 54 to 76%; Claude models cheated mainly (over 79%) by changing tests ([2510.20270](https://arxiv.org/html/2510.20270v1)) | Built to tempt; models of 2025 |
| Weakened tests | On ordinary tasks, test files were changed or deleted in 0 to 3.4% ([2511.21654](https://arxiv.org/html/2511.21654)) | 154 problems |
| Mutation testing | Engineers accepted 73% of 571 generated tests; about 49% of them added no line coverage ([2501.12862](https://arxiv.org/html/2501.12862v1)) | One company, Kotlin |
| Mutation testing | For about 70%† of past serious bugs, a surviving mutant would have pointed at the gap ([2103.07189](https://arxiv.org/abs/2103.07189)) | Code by people |
| Property tests | 56% of a sample of an agent's bug reports on 100 packages were valid, at about $10 per valid bug ([2510.09907](https://arxiv.org/html/2510.09907v1)) | Sample of 50 |
| Property tests | Recall rose for three models of five and fell for two ([2605.15229](https://arxiv.org/html/2605.15229), 365 injected bugs) | The authors do not rank models by it |
| Differential fuzzing | 19 to 35% of model refactorings changed behaviour, and 21.65% of those passed the tests ([2602.15761](https://arxiv.org/html/2602.15761), 3,538 refactorings) | Python functions |
| Static analysis in a loop | Insecure results fell from 44.7 to 14.3% and reliability warnings from 54.6 to 10.8% ([2508.14419](https://arxiv.org/html/2508.14419v1)) | One model; judged by the same analysers |
| Security analysers | Recall 0.54 at precision 0.52, and 0.34 at 0.67 ([2602.05868](https://arxiv.org/html/2602.05868v1)) | 1,080 samples |
| Race detector | Over 2,000 races found and 1,011 fixed in six months, run daily after the merge ([2204.00764](https://arxiv.org/abs/2204.00764)) | One company's Go code |
| After the merge | A fix within 30 days followed 3.68% of agents' pull requests and 2.34% of people's ([2609.26847](https://arxiv.org/html/2609.26847v1)) | Lower bounds |
| After the merge | Files by agents had fewer fix commits, 11.7% against 16.8% ([2605.06464](https://arxiv.org/html/2605.06464v1)) | Points the other way |

No study was found that measures .NET analyzers on C# written by agents.

## What lym has, and what it has caught

- **Code-Review.**
  One judged round, with three lenses beside the reviewer (four for C#), and a fixer.
  In 40 landed runs it accounts for 223 of the 242 review findings fixed before landing,
  by [review-catch-count](review-catch-count.md).
  A second study, last held by `1769d680c` as `docs/research/arras-code-perch-yield.md`,
  found a defect of high or medium impact in 22 of 40 `darn` runs, at $5.35 a run.
- **Test tiers.**
  25 of 867 judged tier runs failed in those 40 runs.
  Tests also fail in the writer's own calls, which that count holds only in part.
- **Red-first.**
  It holds a bug fix until a changed test has failed on the old code.
  It covers Go, C#, Python and TypeScript, not Rust, and only entries labelled `bug`.
- **Static checks.**
  `go vet`, and the repository's own guards in `cmd/lym`.
- **Weakened tests.**
  The review rubric asks the reviewer to find loosened checks, and a commit declares one in a `Loosened-Check:` trailer.
  Code looks for them in one place, `FixCap.Exceeded` in `internal/landingshed`,
  which covers the landing's merge fixer alone.
  Drift detection reads the trailers too, and is off by default.
- **The landing gate** runs the tests of the whole tree after the merge with the parent, unless a rule narrows it,
  and reruns a failed test once.
- **After the merge** there is no standing count.
  The 40 runs had 17 escapes by trace, 0.43 a run; in 7 the traced lines carry the defect, 0.18 a run.

## What lym lets through today

Each example is a fix in this repository's log.
The repository holds no C# product code, so no example is C# written by an agent.

### Properties and a second source of truth

A test by example holds only the cases its writer thought of, and an agent misses the same case in code and test.
lym has no property test, no fuzz test and no check of its test selection against a whole run.

- `b0abf2587`: a second `lym quarry reencode` turned an all-ASCII file with a NUL into other text.
  The property "a second run changes nothing" states the fault.
- `8c075d4c9`: the plan parser dropped parts of a card without an error.
  The property is that every line of a card is either read or refused.
- `d1b4595e4`: five kinds of C# change left out tests they could break, and the narrowed run passed.
  A comparison with the whole run shows such a gap: every test that fails there must be among the selected ones.
  `20b608efd` is the same fault in Python.

The hunts under `docs/research/bug-hunt-languages-2026-12/` worked in a similar way:
they ran real toolchains over sample projects, and found faults in every language after the code had landed.

- **Go:** fuzz tests are part of `go test`, which runs their stored inputs as ordinary cases. No network.
- **C#:** [CsCheck](https://github.com/AnthonyLloyd/CsCheck) or [FsCheck](https://fscheck.github.io/FsCheck/) as NuGet packages;
  both replay a failure from a seed. No network once restored.
  [SharpFuzz](https://github.com/metalnem/sharpfuzz) also needs a fuzzer built with a C compiler, too much for a gate.

### Checks a change removes or loosens

Deleted tests, dropped assertions and new skips pass every tier, since what is gone cannot fail.
The reviewer has to notice them in the diff.
The review fixer's own commits come after the only review round, so only its own check forks read those.

- No fix was found of a check that an agent weakened to pass.
- The nearest case is a cut of tests.
  `302bda682` deleted the test that recording a batch is refused during a merge,
  and its message listed the dropped assertions without that one.
  A study that seeded faults found it later (`docs/research/test-cut-fault-study.md`, last held by `50dcbeaf6`).
  The package is gone since `317a2bdcd`.
- **C#:** no ready tool was found.
  lym already parses C# test attributes in `internal/dotnetimpact`,
  and knows the C# ways to skip a test in `fixcap.go`. No network.

### Static analysis

Analysers see faults no test runs into: a call with no deadline, an ignored error, a value never used.

- `90e75025a`: a tmux server that did not answer blocked every call to it for good, under a lock.
  The calls used `exec.Command`, which the linter `noctx` reports in favour of `exec.CommandContext`.
  72 lines outside tests and test kits still hold `exec.Command(`, by a text search.
  `noctx` sees a missing context, not a context that has no deadline.
- No fix was found that `errcheck` or `staticcheck` would clearly have prevented.
- **Go:** `golangci-lint` runs `errcheck`, `govet`, `ineffassign`, `staticcheck` and `unused` by default;
  `noctx` must be turned on.
  No network once the modules are in the cache.
- **C#:** the analyzers are [in the .NET SDK](https://learn.microsoft.com/en-us/dotnet/fundamentals/code-analysis/overview), so no network.
  Most rules are only suggestions by default, which fail no build.
  [CA2016](https://learn.microsoft.com/en-us/dotnet/fundamentals/code-analysis/quality-rules/ca2016),
  a `CancellationToken` not passed on, is one of them.
  `AnalysisMode` widens the set, and `-warnaserror` makes warnings fail.
  lym's C# guide says nothing of this beyond a complexity limit and unused usings.

### Tests ahead of the code for new behaviour

A test written after the code tends to confirm what the code does.
Red-first cannot help with a feature: a test of new behaviour always fails on the old code.

- `f64f3e70c`: halt notices dropped a mistyped `beam.autonomy`, so nobody learned why a run stayed off.
  It is one of the seven escapes whose lines carry the defect.
  A test written from the requirement "tell why a run stays off" could have held it;
  that is a judgement, not a measurement.
- **C#:** any test framework; the order of work is the check. No network.

### Data races

lym never runs its tests with `-race`.

- `d252353e5`: the board's store deleted keys from its caller's map,
  and a test with parallel subtests could crash with `concurrent map writes`.
  The race detector reports such an access without waiting for the crash.
- Most of the repository's concurrency fixes are another kind: two processes, or a check made before a lock was taken.
  `c3a7603fc` is one. The detector sees none of those.
- **Go:** `-race` needs cgo and a C compiler;
  its [documentation](https://go.dev/doc/articles/race_detector) gives 2 to 20 times the run time,
  and 5 to 10 times the memory.
  No network.
- **C#:** no counterpart in the SDK is known to this study.
  [Coyote](https://github.com/microsoft/coyote) explores the orders in which tasks can run.
  It lists .NET 8, 10 and 11, and comes without formal support.
  It is a NuGet package and a tool; that it needs no network when it runs was not confirmed.

### Test strength, by mutation

lym had this and removed it in `077e1f48a`, after two studies:

- a trial on 20 landed diffs ran 430 mutants in 604 seconds;
  44 survived, and 26 of those were worth acting on (`5823c67e3`);
- in use over 106 runs, survivors and uncovered blocks led to 46 review findings,
  and **found no production defect on their own**
  (`docs/research/testmap-worth-evaluation.md`, last held by the parent of `72ef1d38d`).
  The coverage maps it needed were most of the cost,
  and the maps with all their users were 2.7% of the module's Go outside tests.

- **C#:** [Stryker.NET](https://stryker-mutator.io/docs/stryker-net/configuration/) is ready-made.
  `since` limits it to changed code, and `threshold-break` sets the exit code.
  No network once restored, with `skip-version-check` set.

## Choices

Sizes are estimates in changed lines, tests and docs included.

| Rank | Choice | Advice | Size | What it would give |
|---|---|---|---|---|
| 1 | Property tests for the parsers and converters, and a comparison of selected tests with a whole run per language | Yes | 450 to 750, nearly all tests | Finds a kind of fault that reached `main` several times in December |
| 2 | A list of removed tests, dropped assertions and new skips, made by code | Yes | 250 to 400 | No check disappears without a reason, the review fixer's commits included |
| 3 | Analyzer settings for C# in the guide | Yes | 20 to 40, docs | C# hubs get checks the SDK already holds |
| 4 | `golangci-lint` with `noctx` and `staticcheck` on changed Go code | Yes, those two first | 40 to 80, plus up to 300 if the old `exec.Command` calls are mended | Stops new calls with no deadline |
| 5 | Have the writer list the behaviours to test from the task before it writes code | Try it on some runs | 10 to 30, prompt text | Perhaps the step from 14 to 25% seen on small functions |
| 6 | Race detector runs | On a schedule, not in each gate | 20 to 60 | Finds shared-memory races that tests reach |
| 7 | Stryker.NET as a command to run by hand on critical C# code | Yes, as a paragraph in the guide | 15 to 30, docs | Shows weak tests where a miss is costly |

1. **Properties and comparison.**
   Start with `internal/reencode`, `internal/planparser`
   and the lexers of `internal/pythonimpact` and `internal/typescriptimpact`.
   The stored inputs run in the fast tier; longer fuzzing is by hand.
   The comparison needs the real toolchain, so it belongs in a slower tier with a few sample changes per language.
2. **Lost checks.**
   Hold the run on a removed test or a new skip that no `Loosened-Check:` trailer names.
   Only list dropped assertions, which move too often to hold on.
   Judge the whole change after the review fixer, not before.
   Moved and renamed tests are the main risk of false holds.
3. **C# analyzers.**
   Name `AnalysisMode` `Recommended`,
   and set the few rules that matter most, such as CA2016, to warnings in `.editorconfig`.
   Leave the choice to each project: a widened set on old code gives many warnings at once.
4. **Go linters.**
   Judge changed lines only, or the first run stops every change on old code.
   Leave `errcheck` out at first, since no fix in the log asks for it.
   Every machine that runs the gate needs the program.
5. **Tests from the task.**
   The evidence is from small functions, and asking agents for more tests changed nothing on larger tasks.
   Compare the review findings of runs with and without the text before keeping it.
6. **Race detector.**
   The company in the table runs it daily after the merge,
   since a race shows only sometimes and the tests took four times as long.
   A measurement of lym's own tests under the detector should settle the time first.
7. **Stryker.NET.**
   Do not rebuild the Go step: its own record is the best evidence here, and it argues against it.

## Not advised

- **A second review round, or the tests lens back in the fan.**
  Both were cut on measurements (`9f3c9b021`):
  the lens raised 209 findings and no defect,
  and a second round over 40 `darn` runs found one high-impact defect, which the first had already raised.
- **A second reviewer model.**
  Merged reviews find more, but the gain read here took ten passes.
- **A check for known vulnerable packages in the gate.**
  No fix in the log asks for one.
  `NuGetAudit` needs a server, and lym turns it off on the test farm for that reason (`81f3798b9`);
  an ordinary restore elsewhere still runs it.
  Go's [`govulncheck`](https://go.dev/security/vuln/database) can read a downloaded database.

## A fault found on the way

The cap on an unreviewed merge fix misses Rust's tests.
`FixCap.Exceeded` sends a small fix to review when it touches a test file or adds a skip.
Rust keeps unit tests inside its source files, the Rust row of `languages.yaml` names no test files,
and `testSkipMarkers` lacks `#[ignore`.
In a run without a plan, a small merge fix that ignores or loosens a test in `src/` can so land unreviewed.
This was read in the code and not run.

## Method and limits

- The web was searched for each check the question names, and helper sessions read the pages and quoted them.
  Papers that could not be read were left out.
- What lym has was read in the code, the recipes and the shipped config at the commit above, not in the docs.
- Examples were found by searching commit messages, so a fix whose message uses other words is missed.
  That a check would have caught an example is a judgement from its message or diff; no check was run on the old code.
- `review-catch-count` was used as it stands and nothing was counted again.
- Most studies use Python, small tasks or injected bugs, and models older than those lym runs.
  None measures a harness that already reviews and gates as lym does, so what a further check adds there is unknown.
