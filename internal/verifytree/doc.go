// Package verifytree runs a verify command against a worktree and records the pass.
// A later site on the same tree then skips the run.
//
// Verify checks that the worktree is clean.
// It skips a run when the verified-tree record holds an entry of the same command naming HEAD's tree.
// The gate config must then also declare for the command what it declared at that pass.
// Site.GateConfig reads that config, and an entry keeps the fingerprint gateslot.Config.VerifyFingerprint gives it.
// So a tier added to a gate key or a changed tier command brings a new run.
// A command naming a key with `gate.gates.<key>.reuse` false is never skipped, nor is one whose config does not load.
// A site that tells no config compares the command and the tree alone.
// Otherwise Verify runs the command; only it writes an entry, and only after a pass.
// A pass writes none when HEAD moved during the run or the worktree is dirty after it.
// The command may then have read another tree than the one it started on.
// Bound: an edit made and undone within the run goes unseen.
// A pass also writes none when its log holds the gate's line that a run's pass is not carried.
// Result.Uncarried reports such a pass, so tests that skipped for a missing program run once the machine has it.
// A record in an older format, or a malformed one, reads as no record.
// Every site of one worktree shares one directory, Dir(anchorRoot).
//
// Verify takes no gate slot and applies no timeout.
// Each command is one `lym gate test --wait` call, or such calls joined by `&&`, bounded by the gate.
// A failed result judged no code when it has TimedOut (a tier timeout), RunnerCrash, MemoryPressure,
// ConfigRefused (the gate refused its config), PrebuiltLost or FarmFault (a fault in the gate's farm) set.
// So did one with MissingToolchain set, for a program the gate's commands need and did not find.
// Result.Unjudged reports all of them but TimedOut.
// Such a result is for halting on, not for a fixer.
// FindEndedCall reads from a log the error a gate call ended on with no failed run, such as a refusal by the host.
// Unless the call refused its scope, such an end judged no code either.
// Result.BudgetFindings holds the over-budget packages of a failed command.
// Result.BudgetTestsChanged holds those whose test or fixture files the change under test edits.
// Result.BudgetBaselinesBehind holds those whose cost finding names a landing the tree lacks.
// Their way forward is a merge of the parent branch.
// Result.BudgetOnly reports a result whose only failures they are.
// Such a result calls for no rerun, bisection or fixer, since cutting tests to a time is the writer's call.
// Before halting on it, MergeForBaselines merges the parent once, through a ParentMerge,
// for findings behind their baselines, and a verify runs again when the merge moved HEAD's tree.
// A failed result whose budget findings stand beside other failures is worth a rerun.
// A passing rerun is judged as the first result's budget findings alone, Result.CarriedBudget.
// When that rerun was the whole command, its pass may have recorded the tree;
// call RemovePass to drop the command's entry before halting, so the next Verify runs the command again.
// The command's environment drops the strand-name variable and gateslot.PrebuiltLymEnv.
// It holds gateslot.OwnCallEntry, so a `lym gate test` in the command runs on the account of the worktree's sessions.
// Bound: a test is code the fork writes, which could clear the variable itself.
//
// A site may tell Verify a PauseHold, built by NewPauseHold; a nil hold runs as above.
// Under a covering pause Verify starts no command until the resume, then starts over from the dirty check.
// A command running past a covering entry's grace end is stopped.
// The stopped run is neither a pass nor a failure and reruns after the resume.
// The hold reads an unreadable record as uncovered, so a corrupt file never stops a verify.
//
// A site may tell Verify a FarmWait, built by NewFarmWait; a nil wait returns the first FarmFault result.
// Told one, Verify pauses after such a result and runs the command again, until a run judges the code.
// Once the pauses have used up the wait's limit it returns the last result.
// Result.FarmWaited says how long the pauses took.
//
// DirtyPaths is the dirty check every caller shares.
// UncommittedFindings is the one finding a producing session gets when its turn ends with dirty paths.
//
// Each spawned run writes its own `verify-<n>.log` in the verify directory, named on Result.Log and never overwritten.
//
// The landing failure record is the never-tracked file `landing-failure.yaml` in the verify directory.
// It is left when a verify of the landing's own gate key fails.
// It names the failing gate, tier, tests, log, HEAD and merge-in commit.
// It adds an optional trace of the failure to the plan.
// RemoveLandingFailure removes it after a later verify at that row that writes no record, a passing one included.
//
// The unrun-tests record is the never-tracked file `unrun-tests.txt` in the verify directory.
// It holds the lines on which a passing verify call named the changed tests it left unrun.
// RecordUnrunTests replaces it with what a pass names.
// DropRunTests takes off it the tests a later pass ran, for a pass whose call names no unrun test.
// ReadUnrunTests reads it for the change description.
//
// The worktree and the directory are told through Paths.
package verifytree
