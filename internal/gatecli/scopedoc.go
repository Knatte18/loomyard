// scopedoc.go holds the package documentation's sections on what a call's tiers run over:
// the scope forms, each language's scoper, a repository with no code and the inert paths.

// # Scope
//
// A call takes one scope form:
// explicit `<targets>`, `--all`, `--card <id>`, `--base <rev>`, `--guards-only` or, with none of them, the computed form.
// The Guard step section says what `--guards-only` runs.
// Explicit targets replace each run's `{targets}` and run in the `-C` directory, else in the tier's `dir`.
// With `-C` they go in as typed.
// Without it, a path that names nothing in the tier's `dir` is read from the worktree root:
// when it exists there and lies in the tier's `dir`, the run gets it relative to that `dir`, and a stderr line says so.
// A bare Go package directory, as in `internal/x`, gets its `./` form, and a stderr line says so.
// Any other target goes in as typed, bar a path under the `rust` scoper.
// It goes only to the tiers of its language, as the section on them says.
// `--all` sets `{targets}` to the tier's `all_targets`.
// A command holding neither `{targets}` nor `{test_targets}` runs once, whole, under any scope, and says so on stderr.
// Explicit targets that no listed tier's command takes are refused before any slot.
// When every such command holds `{args}`, the refusal also names a filter after `--` as the way to select tests.
// It names too the words after `--` that show a passing test's own output, for a runner that hides it.
// Beside a `--gate` key of scope `marked`, explicit targets instead narrow its guard step.
// The Held tests section says how.
// A stderr line or slot label that names a list of targets or packages names a short list whole.
// A longer one reads as its count and, per directory below the list's common directory, how many lie there,
// so an agent reading the line over a wide scope pays for a few words, not every target.
// The budget re-run line keeps every package in the run log, and the tiers' command lines still carry every target.
// Flag-shape refusals need no config and no hub:
// `--tags`; a `--tier` word that is no number, whose refusal names the number form; a negative `--upto`;
// `-C` without explicit targets; `--gate` beside `--tier`, `--upto`, `--all` or `--base`;
// more than one scope form; `--guards-only` without `--gate` or beside `--diff`; and `--main-packages` without `--card`.
// A run agent is a call whose environment names a strand through `agentname.StrandNameEnv`.
// Once the config is loaded, its call is refused in two cases, neither of which refuses an orch's call.
// The first is for a tier whose `gate.tiers.<tier>.tmux` is true, whatever its number:
// `--tier` or a reaching `--upto` lists it, or a `--gate` key does and the call has explicit targets,
// and the call names no package or holds a wildcard;
// a wildcard is `all`, `work` or a word holding `...`, among the targets or the words that open the args after `--`;
// a filter after `--` alone does not open the call.
// The refusal names `lym gate test --tier <n> <package> -- <filter>` as the way forward.
// For a whole run of the tier it names the agent's parent.
// `--host farm` does not open the call:
// tests a passing farm run skipped for what the farm lacks still run on this machine.
// A tier that does not set the key is not refused so, whatever its number.
// The second is on a hub that sets `gate.tiers.tier3.billed` false:
// `--tier` or a reaching `--upto` lists tier3, and the call does not name exactly one test in full.
// Each counter kind says how its runner names one, such as `--filter FullyQualifiedName=<name>` for `vstest`,
// and the refusal names that form.
// A call that passes with no target, `--base` or `--card` runs as `--all` does.
// Its diff scope could leave the named test out.
// On a hub whose tier3 is billed the gate refuses no such call, and the agents' prompts leave the tier to the operator.
// `RefusesRunAgentCall` judges a call's words by the same two rules, so a call written into text is judged early.
// Bound: both read only the call's words,
// so a name that several files or packages share counts as one test.
// A `--gate` key that lists either tier is not refused over its own scope, since `gate.yaml` sets it.
// A key of scope `marked` is never refused, since its targets only narrow the marked tests.
//
// # Scoper
//
// The hub's languages are the ones `gate.languages` lists, in any order, and none of them is the main one.
// A tier's scoper is its `gate.tiers.<tier>.scoper`, or else the one language that list holds.
// It decides what the computed, `--base` and `--card` forms mean for the tier.
// Each language of the listed tiers derives one scope, and a tier gets its own language's targets alone.
// Each changed file counts for the tiers of one language by the first of these rules that fits it:
// an inert file counts for no tier;
// a file that a `gate.tiers.<tier>.input_paths` pattern matches runs that tier whole;
// a file the scoper places, such as any file under a Go package directory, narrows the tiers;
// a source file of another language of the hub is skipped, bar by a row that names no source file, such as `none`;
// and any other file runs the tiers whole.
// A tier left with no file runs nothing, and one whose command takes no targets runs whole when a file is left.
// A `--card` call reads the files its cards name for `input_paths`, and every file of a named symbol's directory.
// A symbol may have no readable directory, such as a C# or Python one.
// It runs whole every tier that declares inputs, bar those of the plan's own row.
// The call skips a member symbol of another language of the hub, bar for a row that names no source file.
// Under `--card` a tier of the `go` row runs the packages that hold the cards' targets instead of these rules,
// so a target in a directory with no Go source gives it none.
// Bound: a test that starts a program of another language, or reads its source, is missed without `input_paths`.
// A tier that names no scoper, but whose counter belongs to another row than the hub's one language, takes no targets.
// It runs whole, and a stderr line names the scoper to set.
// Go's extras, such as nested modules and guard, held and watched tests, act on Go tiers beside any other language.
// Guard tests under the number of a tier of another language are named on stderr as left unrun.
// The go.mod and the guard tests of a call are read in tier0's directory, or the lowest Go tier's when tier0 is none.
// The computed form takes its base per listed tier.
// The base is the newest ancestor of HEAD the green record holds whole-green for the tier.
// Whole-green there means under the tier's current fingerprint, in its own module and in every nested module it covers.
// With no such ancestor, the base is the merge base of HEAD with the parent branch.
// A tier with neither base, such as the prime on `main`, runs whole.
// A dirty worktree reads no record, so it takes the merge base.
// A `--gate` call of `gateslot.FinalizeGateKey` takes the merge base too, never a green ancestor.
// `--base` names one base for every tier.
// `--card`, repeatable, reads the plan and takes the packages of the named cards.
// A package the cards only removed files from, by deleting, moving or renaming, is left out.
// That holds once it holds no .go file.
// A path one named card writes and a named card numbered after it removes is left out once it is gone from disk.
// An id is a card's number or its `N-slug`; an unknown id and a worktree with no plan are refused.
//
// Under the `none` scoper each scoped form is whole, so a tier takes its `all_targets`, and no guard step is planned.
// A tier there runs none of the nested modules that the `go` scoper's paragraph below defines.
// When a whole run or an explicit target reaches one, the call names it on stderr.
// The line names the `gate.tiers.<tier>.scoper` value that runs it.
// A hub that lists `go` gets no such line.
// Under the `go` scoper a computed or `--base` scope is the packages the base-to-working-tree diff impacts.
// A derivation that falls back gives a whole scope and names the reason on stderr.
// A `--gate` key of scope `own` takes the changed packages alone instead.
// A changed embedded file, such as a prompt template, also adds each package whose tests name the variable it fills.
// Its guard step takes the guard tests of the packages that depend on them, and a key of scope `all` runs those packages.
// It reads the change from the parent merge base, whether the derivation narrows or widens to whole.
// An explicit-targets call reads it too.
// It names the changed tests it leaves unrun, as the steps section states.
// It takes the edited tier unless the call takes explicit targets.
// A change that touches a path a `gate.risk.high_paths` pattern matches widens such a key to the impacted packages,
// and the call says so on stderr.
// A change whose every file a `gate.risk.low_paths` pattern matches narrows a `--gate` key of scope `diff`.
// That key then takes the changed packages alone, and the call says so on stderr.
// That change is the diff from the merge base with the parent branch to the working tree, untracked files included.
// Under the `dotnet`, `python` and `none` scopers scope `own` is scope `diff`.
// A `--card` scope is the cards' packages and, per module, every package whose build or tests reach one of them.
// So a test outside the cards that asserts on what they change runs in the same call;
// a module `go list` cannot list keeps the cards' packages alone, which the call names on stderr.
// With `--main-packages` it also holds every `package main` package of tier0's module.
// Under `--gate card` every listed tier runs the cards' packages alone,
// and the guard step takes only the guard tests of the tiers the listed runs are or cover.
// It says so on stderr, since a `--gate batch` call over the cards runs the dependent packages and every guard test.
// Under `--gate batch` the lowest declared Go tier runs that scope, and so does a tier covering it.
// Each listed tier above it that does not cover it runs the cards' packages alone, with the main packages when asked,
// and the call names it on stderr.
// A tier that runs whole is neither narrowed nor named there.
// The gates that run the whole tree run the slower tests of the dependent packages once per plan.
// A narrower scope runs each listed tier once per module, in that module's directory.
//
// Under the `go` scoper a tier whose command takes targets also covers its nested modules.
// A nested module is one that the go.mod of the tier's module replaces with a directory inside that module.
// A whole run makes the tier's own invocation and then one over `./...` in each such nested module's directory.
// That holds for `--all`, a fallback, a `carry: false` tier and every tier a gate key runs whole.
// Explicit targets without `-C` are split by module.
// A target at or under a nested module's directory runs in that module's directory.
// It may be spelled from the worktree root, from the tier's `dir` or as an absolute path.
// The invocation spells it relative to the module's directory, with a trailing `/...` kept.
// The other targets stay in the tier's own invocation, which is left out when none is left for it.
// A wildcard typed above a nested module, such as `./...`, holds no package of it, as `go` reads it.
// The guard step, `//lym:only` and `--guards` read the root module alone.
// A tier run over explicit targets goes on past a failing invocation, so the named packages of every module run.
// It stops there only under `-failfast`, or when a timeout or a guard ended the invocation.
// Any other tier run stops at its first failing invocation,
// so a failure in the root module leaves the nested ones unrun until it is fixed and the call is run again.
// The failure report names the targets a run left unrun.
// A farm of an earlier build stops at the first failure over explicit targets too, and the report then names the rest.
//
// One slot hold and one `gate.tiers.<tier>.timeout_min` cover every invocation.
// An empty scope, such as a diff of Markdown files only, runs no listed tier's command, bar a tier with `carry: false`:
// each other listed tier passes with zero discovered and takes no slot, and only the guard step runs.
// A tier with `carry: false` runs whole over its `all_targets` under every scope form but explicit targets.
// A tier with nothing to run, as the section on a repository with no code says, is the exception.
// The import graph cannot see everything a narrower run skips, such as `go build ./...`;
// the whole runs at `final` and `landing` cover that.
// A landing gate that a `--tier0-base` call narrows lacks that cover.
// So does a tier that sets `gate.tiers.<tier>.diff_only` or that a low-risk change narrows.
//
// A whole run of a `dotnet`, `python` or `typescript` tier may leave tests under the tier's `dir` out.
// The call then names on stderr those that no target of a declared tier of that language reaches.
// The line gives the `lym config gate` call that adds them to `all_targets`.
// When the longer value would not run, it names that key alone.
// It changes no exit code or record.
//
// A narrowed run of such a tier may leave a changed file without a test.
// The call then names on stderr each changed file for which the tier runs none, a test outside its targets not counted.
// The line also names the call that runs the tier whole.
// That is the `finalize` gate's when it runs the tier whole on every change, and one with `--tier` and `--all` otherwise.
// It changes no exit code or record.
//
// Under the `dotnet` scoper the forms are derived over test projects and their classes.
// A narrowed share runs each selected test project once in the tier's `dir`.
// The project path is `{targets}` and its class terms render into `{filter}`.
// A project selected whole has no class terms.
// Explicit targets run once each too, since `dotnet test` takes one project, and the tier reports them as one run.
// So do the words of `all_targets` in a whole run.
// A value that holds an option goes into one invocation, since an option belongs to the target beside it.
// An option starts with `-`, or is a slash switch such as `/p:Name=value`.
// A derivation that falls back gives its tiers a whole share and prints the reason.
// A `--card` call starts from the cards' seeds for the `dotnet` row.
// A target that names no file or type for it runs the tiers whole, such as a Go symbol in a hub with no Go language.
// When no run of the call reaches a selected project, the call closes with a stderr line per project.
// The line says the pass is not green for that project; it is output only and changes no exit code or record.
// A command or target that names a solution or solution filter reaches the projects that file lists.
// An empty scope is no invocation when nothing testable changed,
// and a tier with `shared_build` runs only its build when no test class is named.
// Any other tier runs whole, so a compile break still fails the gate.
// A key of scope `all` may narrow a tier, by `gate.tiers.<tier>.diff_only` or a low-risk change.
// Such a tier runs not at all instead.
// A compile break is then caught only by a tier that runs whole or has `gate.tiers.<tier>.shared_build`.
// A `--diff` call is the computed form, so it keeps that form's rule and runs such a tier whole.
// A share of that narrowing by a key of scope `all` may select more than one project, one that runs whole included.
// That change counts as one to a shared type, so its tiers stay whole and the call prints why.
// A `--diff` call does not apply this rule.
// Each tier of that narrowing reads its test filter against the selected classes' source.
// The filter is the call's own `--filter`, else `gate.tiers.<tier>.filter`, read only when the command holds `{filter}`.
// A tier whose filter selects none of the classes runs no test, bar the build of a `gate.tiers.<tier>.shared_build` tier,
// and the call prints why.
// A tier whose filter may select any of them runs every selected class.
// The scope plans no guard step and no vet step,
// and a hub none of whose languages takes Go's extras refuses `--guards`, naming its languages.
// A project invocation that carries class terms is partial and writes no green entry.
// A project selected whole carries none, so its invocation is not partial.
// The class closure misses the references the package doc of `internal/dotnetimpact` names;
// the `finalize` gate, which runs whole, catches those.
// A landing gate a `--tier0-base` call narrows is not one of them.
// Nor is a `gate.tiers.<tier>.diff_only` tier or a tier a low-risk change narrows.
//
// Under the `python` scoper the forms are derived over pytest test files.
// A narrowed share runs each tier once in its `dir`.
// Its `{targets}` are the selected test files' paths relative to that `dir`.
// Each tier takes only the files its `all_targets` reach, and a tier left with none is one whose change selects no test.
// A tier whose files would make the command too long for the system runs whole, and the call prints why.
// A derivation that falls back gives its tiers a whole share and prints the reason.
// A change that selects no test file runs a tier with `shared_build` only its build, and any other tier whole.
// A key of scope `all` may narrow a tier, by `gate.tiers.<tier>.diff_only` or a low-risk change.
// Such a tier runs not at all instead of whole.
// A `--card` scope starts the import closure from the cards' seeds for the `python` row:
// a file target seeds that file, and a glyph or `plan:` handle seeds the files of its dotted module.
// A target that seeds neither, such as a Go symbol in a hub none of whose languages is Go, runs the tiers whole.
// The scope plans no guard step and no vet step, as under `dotnet`.
//
// Under the `typescript` scoper the forms are derived over vitest test files.
// Its shares, fallbacks and refusals are those of the `python` scoper.
// A `--card` scope starts the import closure from the files the cards name by path.
//
// Under the `rust` scoper the forms are derived over the crates of the Cargo workspace `cargo metadata` reports.
// A share holds the members owning a changed file and every member depending on one of them.
// A changed member manifest also selects the members it depends on, since it may turn on their features.
// It selects too the members that use a crate outside the workspace that one of these uses.
// A change inside such a crate that lies in a member also selects the members that use the crate.
// A narrowed share runs each tier once in its `dir`, its `{targets}` one `--package=<name>@<version>` word per crate.
// A derivation that falls back gives its tiers a whole share and prints the reason.
// A `--card` scope starts from the files the cards name by path.
// Each explicit target that is a path becomes the words of the crates that own it or a path below it.
// A path that names no crate refuses the call.
// The scope plans no guard step and no vet step, as under `dotnet`.
//
// Once the config is loaded, planning refuses these before any slot, naming `lym config gate`:
// words after `--` for a tier whose command lacks `{args}`;
// explicit targets no listed tier's command takes, bar beside a `--gate` key of scope `marked`;
// an undeclared tier; a hub with no `tier0`, naming `gate.tiers.tier0` in full;
// a `--filter` after `--` for a command that holds a `--filter` of its own and no `{filter}`;
// a `covers` entry naming an undeclared tier; and a guard group whose tier the hub does not declare.
// Every such refusal but the `tier0` one closes with a clause for a session that is not the prime:
// it takes none of the steps, reports status: FAILED and leaves them to the orch.
// A hub with no tier at all meets the `tier0` refusal too.
// That refusal names the `lym config gate --set` command that declares the tier.
// It sends a session that is not the prime to its parent, reporting status: FAILED and naming `gate.tiers.tier0`.
// Such a session runs no test any other way.
//
// # A repository with no code
//
// A repository that holds no code of a tier's language yet has nothing for that tier to test,
// and a runner such as `go vet ./...` fails there.
// A tier whose command takes targets then runs no command and no shared build, a tier with `carry: false` included.
// It passes with a stderr line that says so.
// A code file is told by the extensions of the tier's language row, and a row with no source extension never applies.
// Both the working tree, untracked files included, and the commit the change starts from must hold none.
// That commit is `--base`'s, else the merge base with the parent branch, else HEAD.
// So the call that tests the removal of the last code file still runs its tiers, and fails where the runner does.
// These run as in any other repository, bar that a hub of several languages skips such a tier under explicit targets:
// explicit targets, a key of scope `marked`, a `--card` scope that names packages, and a command that takes no targets.
// A `--guards` call over explicit targets runs no guard step there when the missing code is Go's.
//
// A hub that takes Go's extras also judges each run directory of a whole run on its own.
// Take a `./...` invocation where the pattern matches no package under the tier's build tags:
// it runs nothing and prints a stderr line that says so, while the tier's other invocations still run.
// A tier left with no invocation passes as in a repository with no code.
// The invocation runs as usual in two cases:
// the change since the commit above removed or altered a Go file there that the pattern could have matched,
// or it altered a `go.mod` or `go.work` there while that commit held such a file.
// It runs too when the packages or that commit cannot be read.
// So does one of a call whose words after `--` set build tags, such as `-tags` or `-race`.
// Explicit targets and narrowed shares are never dropped.
// Bound: a command that takes targets and is of another language still runs where its runner matches nothing.
// Bound: the listings show no ignored file and nothing inside a git submodule,
// so a repository whose only code stands there passes such a tier.
// Bound: a file under a directory named like one of the row's fixture directories is no code file.
// Code only there passes such a tier.
// A tier that names no scoper, but whose counter belongs to another row than the hub's one language, still runs.
// Bound: only a `go` card scope names packages here.
// Under another scoper a `--card` call can pass when the source its card names was not written.
// Bound: with no parent branch, a removal that is already committed is not seen.
//
// # Inert paths
//
// A hub's `gate.inert_paths` lists the patterns of files no test reads.
// A file a pattern matches is no inert file when a test may read it, which two things tell.
// One is its place: a word of its directory's path opens with `test`, and only patterns without a slash match it.
// The other is the code of the hub's languages, which may name it by a string literal or a `//go:embed` pattern.
// Such a literal, as in `include_str!`, holds the file's path from the code file's directory.
// One that holds a slash may hold the path from any directory above the code file too.
// Under the `go` and `none` scopers a computed or `--base` scope gets the empty scope when its diff is inert-only.
// A diff is inert-only when it matches only inert paths, untracked files included;
// an empty diff is not inert-only, and a read error holds the diff not inert.
// Under `dotnet` and `python` the derived scope leaves inert paths out.
// Under every scoper a `--gate` key of scope `all` checks the diff from the merge base with the parent branch,
// so the Finalize gate of an inert-only change runs no tier.
// A `--card` scope is not narrowed by `gate.inert_paths`.
// A whole invocation of a tier that carries is carried over inert-only history.
// This holds when the newest whole entry of an ancestor has an inert-only diff to the working tree;
// the entry is taken under the tier's fingerprint and module, and a whole entry is written for the current tree.
// The carry runs only on a clean tree, and the inert list is part of the fingerprint.
// A `--gate` call of `gateslot.FinalizeGateKey` takes such a carry only from an entry a run passed on its tree.
// So a parent that moved by inert files alone reruns no carried tier the landing gate passed before the move.
// On its own tree such a call reuses only a pass of that tree, or of a tree the format step turned into it.
// The record marks an entry a run on its tree passed as `ran_on_tree`, and such a call reuses only those,
// so it skips the entry a carry writes for the current tree.
// Bound: a test that reads an inert file in another way is skipped when only that file changes.
// Such a file is one named by a path put together at run time, or by a project file alone.
// So is one named by its bare file name from another directory than the code file's.
package gatecli
