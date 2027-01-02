// greendoc.go holds the package documentation's sections on the green record and the judged tree.
// They say what each record holds, which call writes it and when a tier or a package is carried.

// # Green record
//
// `lym gate test` carries a green tier forward over an unchanged tree, at every site and manual run alike.
// The record is `green.json` in the worktree's never-tracked gate directory, and an unreadable file reads as empty.
// A call in a hub also reads the hub's record, `green-hub.json` in the hub's gate directory, for HEAD's tree.
// Every pass it records goes to both records,
// so a call in one worktree carries a tier that a run in another worktree passed on the same tree.
// That serves a beam's landing, whose merged tree its last member's landing gate often passed in its own worktree.
// It also serves a landing batch's chain gate, whose tree can be one a member's pre-verify passed.
// The hub's record holds only passes that ran on their tree, never an inert carry,
// and it keeps the entries of the 50 trees written last.
// A tier's fingerprint hashes its declaration without `gate.tiers.<tier>.parallel` and `gate.tiers.<tier>.slots`.
// It leaves out `gate.tiers.<tier>.timeout_min` and `gate.tiers.<tier>.test_timeout_min` too.
// It adds the declaration of the tier's build step for a `shared_build` tier, wherever the step is declared.
// It adds the hub's `gate.inert_paths` when non-empty.
// A changed command, env, targets, counter, filter, build or inert list therefore never carries.
//
// A pass also carries to a tree that the format step made from the pass's tree.
// A formatted-trees record in the same gate directory names such trees, over any number of steps.
// A formatter keeps behaviour, so no tier runs again over the formatting.
// A removal of unused imports keeps it too once each build of those files' languages has passed without them.
// The record names the tree of such a removal as well.
// It names no tree whose making changed the text of a C# string literal, as new line breaks can.
// The tiers run again on such a tree.
// A carried entry keeps the `ran_on_tree` of the entry it copies,
// so a call of Finalize's gate key takes a pass that ran on the earlier tree.
// Bound: a test that reads source text, such as a line cap, is not rerun when only formatting changes that text.
//
// A worktree dirty at the call's start neither reads nor writes the record.
// On a clean worktree each listed tier subtracts what the record holds green for the current tree:
// a whole entry covers every target, and for a Go tier a package entry covers its packages.
// For a tier of any other language only a whole entry carries.
// An entry with empty args covers a request with empty args, the guard step's own `-run` filter and the watch skip;
// any other args need an exact match, so `-- -count=1` reruns.
// An entry records the held tests apart from its args.
// It covers a request, or serves as its base, only when that request holds back each test the entry held back.
// A tier with nothing left is carried: it takes no slot, runs no command and writes a run record with `carried` set.
// Each entry names the logs of the runs whose passes it stands on.
// The record of a tier carried whole or in part lists those logs as `reused_from`.
// For a tier carried whole, a line before its summary line says it is carried and ran no test.
// That line names those logs, and `--no-carry` as the way to run its tests again.
// A tier with `carry: false` is never carried and writes no entry.
// Nor is a run over explicit targets that can be found to select no test.
// Each call therefore judges what its own targets select.
// That is every such run of a `pytest` or `nextest` tier.
// It is also one under a `--filter` on a `vstest` tier, or under a test name pattern on a `vitest` tier.
// Neither the billed tier nor a manual tier is carried, since such a tier runs only when a call names it.
// Nor is any tier of a `--gate` call whose key sets `gate.gates.<key>.reuse` to false;
// that call still writes its passes, so a later call of another key can carry them.
//
// A pass is recorded only when HEAD's tree is still the one the call started on and the worktree is still clean.
// A pass in which a test skipped for a program or host capability its host lacks is not recorded,
// and a line after its summary line names the first such test and the way to run it.
// Nor is a pass whose package budget re-run confirmed nothing, so a later call measures the package again.
// Neither machine could then run that re-run, or its machine was too busy with other work or a landing to judge it.
// A line after the summary line says of such a pass too that it is not carried.
// A whole run makes `all_targets` in the tier's own module and `./...` in a nested one.
// A pass writes a module's whole entry when its invocations there together ran all of those.
// It also writes one when an invocation's carried part and passed remainder cover them.
// Else an invocation of a Go tier writes the packages it ran.
// A diff base needs a whole entry at one commit for the tier's module and for every nested one.
// Each write keeps the current tree's entries and each fingerprint's 20 newest whole-green commits;
// only a whole entry with empty args or the watch skip alone outlives its tree.
// One with empty args can serve as a diff base.
// Over inert history it carries any watch skip, and one with a watch skip carries that same skip alone.
// The record only saves time, so a failure around it is logged and decides nothing: every tier runs.
//
// Bound: a carried tier trusts a pass over the same tree, tier declaration and args on any worktree of the hub,
// so a flaky test that passed once is not rerun.
// A Go toolchain change, inherited environment variables outside the tier's `env` and ignored files are outside it.
// An uncommitted edit made and undone while a run goes on is outside it too, since the worktree is read only after it.
// The record never leaves the machine, so an adopted run tests afresh.
// A forged or hand-edited whole entry carries every later gate on that tree.
// That is accepted: a session that can write the worktree can change the code and tests under review.
//
// # Judged tree
//
// `judged-tree.json` beside the green record names the last tree whose change a call judged as a whole.
// A call writes it when it computed its own scope, so it named no gate key, tier, card, base, target or words.
// It must also have reached every run of its plan, with no failure that judged no code,
// and the worktree must be clean and on one tree from the call's start to its end.
// A call whose tests failed writes it, and so does one whose change has no test to run.
// A refused, cancelled or halted call does not.
// `TestsJudgedHead` compares it with HEAD's tree; a hub that declares no tier0 needs no record there.
// A forged record is accepted for the reason a forged green entry is.
package gatecli
