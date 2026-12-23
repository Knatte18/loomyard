// Package verifytree runs a verify command against a worktree and records the pass.
// A later site on the same tree then skips the run.
//
// Verify checks that the worktree is clean.
// It skips a run when the verified-tree record holds an entry of the same command naming HEAD's tree.
// Otherwise it runs the command and records the pass; only Verify writes an entry, and only after a pass.
// A record in an older format, or a malformed one, reads as no record.
// A caller's own cancel is a returned error and no record.
// Every site of one worktree shares one directory, Dir(anchorRoot), so a pass at one site lets the next site skip.
//
// Verify takes no gate slot and applies no timeout.
// Each command is one `lym gate test --wait` call, or such calls joined by `&&`, bounded by the gate.
// A failed command whose log holds a tier timeout line is a failed result with TimedOut set.
// One whose log holds the runner crash line is a failed result with RunnerCrash set.
// One whose log holds the memory pressure line is a failed result with MemoryPressure set.
// One whose log holds the gate's config refusal line is a failed result with ConfigRefused set.
// One whose log holds the gate's prebuilt-lost line is a failed result with PrebuiltLost set.
// One whose log holds the gate's farm fault line is a failed result with FarmFault set.
// Each judged no code, which Result.Unjudged reports.
// A site stops on an unjudged result rather than hand it to a fixer.
// A failed command whose log holds the budget line carries the over-budget packages in Result.BudgetFindings.
// It carries those whose test or fixture files the change under test edits in Result.BudgetTestsChanged.
// It carries those judged against a cost baseline set by a landing the tree lacks in Result.BudgetBaselinesBehind.
// Their way forward is a merge of the parent branch.
// Result.BudgetOnly reports a result whose only failures they are.
// A site halts on such a result with no rerun, bisection or fixer, since cutting tests to a time is the writer's call.
// A site told a ParentMerge first merges the parent once for findings behind their baselines.
// It does so through MergeForBaselines, and verifies again when the merge moved HEAD's tree.
// A site reruns a failed result whose budget findings stand beside other failures.
// It judges a passing rerun as the first result's budget findings alone, Result.CarriedBudget.
// When that rerun was the whole command, its pass recorded the tree;
// RemovePass drops the command's entry before the site halts, so the next Verify runs the command again.
// The command's environment drops the strand-name variable and gateslot.PrebuiltLymEnv.
// Bound: a test is code the fork writes, which could clear the variable itself.
//
// A site may tell Verify a PauseHold, built by NewPauseHold; a nil hold runs as above.
// Under a covering pause Verify starts no command until the resume, then starts over from the dirty check.
// A command running past a covering entry's grace end is stopped by signal on its process group.
// The stopped run is neither a pass nor a failure and reruns after the resume.
// The hold reads an unreadable record as uncovered, so a corrupt file never stops a verify.
//
// DirtyPaths is the dirty check every caller shares.
// UncommittedFindings is the one finding a producing session gets when its turn ends with dirty paths.
//
// Each spawned run writes its own `verify-<n>.log` in the verify directory, named on Result.Log and never overwritten.
//
// The landing failure record is the never-tracked file `landing-failure.yaml` in the verify directory.
// Finalize leaves it when a verify of its own gate key fails.
// It names the failing gate, tier, tests, log, HEAD and merge-in commit.
// It adds an optional trace of the failure to the plan.
// A later verify at that row that writes no record, a passing one included, removes it through RemoveLandingFailure.
//
// The unrun-tests record is the never-tracked file `unrun-tests.txt` in the verify directory.
// It holds the lines on which a passing verify call named the changed tests it left unrun.
// RecordUnrunTests replaces it with what a pass names.
// DropRunTests takes off it the tests a later pass ran, for a pass whose call names no unrun test.
// ReadUnrunTests reads it for the change description.
//
// The package imports no resolver: the worktree and the directory are told through Paths.
package verifytree
