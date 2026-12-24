// Package landingshed owns landing's general producers: the PR-Review row and Finalize.
// Any producer list may name them, and the engine that drives them special-cases none.
//
// ResolvePullRequest is the one decision of whether a landing goes through a pull request.
// PR-Review and Finalize therefore cannot disagree.
// It reads no file: its callers tell it the `beam.pull_request` mode that the per-task lookup found for the landing.
// They also tell it the origin facts and whether the task branch has commits beyond its parent.
// A yes marked MergeAtOnce is opened if need be and squash-merged at once when the landing runs.
// The lookup answers a `merge-in` mode for a beam's merge task alone, and no layer may set it.
// A `merge-in` mode on a landing that is no beam's is a no marked TrueMerge.
// So the beam keeps the parent's commit as an ancestor.
// GitHub's rules that require a pull request count as required whatever beam.pull_request says.
// A repository whose plan has no repository rules has none, so GitHub's 403 for it reads as no rule, never a failure.
// Bound: a rule the read misses ends in a direct push GitHub refuses.
// So does branch protection set outside repository rules.
//
// PR-Review takes no parent lock and never lands a run by a direct push.
// Under beam.pull_request review the row opens the pull request and waits on it, whatever the run's autonomy.
// It keeps one interactive agent session per run in the task's window, which the operator works the pull request with.
// The session runs under the publish shell guard: it cannot push, merge, close or open a pull request.
// The wait ends on an approval or a merge on GitHub, or on `lym loom pr-continue`.
// The session or an orch runs that verb on the operator's word, and it refuses every other lym agent session.
// A wait on the pull request has no timeout.
// A session that ends while the review is open halts the row, and `lym loom resume` resumes it.
// A commit made in the task worktree while the row waits is gated and pushed.
// A gate failure is mailed to the session; one that cannot be mailed, or in an ended review, halts the row.
// A commit pushed to the pull request's branch on GitHub by hand halts the row.
// A transient push or GitHub failure is an error the driver re-steps.
// Any other failure is Stuck with Halt, and each Halt names its way forward.
//
// A merge or test failure at Finalize is owned by the recipe:
// it ends in the merge fixer or a halt to the orch, and Finalize never sends the run back to an earlier row.
// The task worktree must be clean before and after each merge and after the verify;
// a dirty tree is Stuck naming the paths, so nothing uncommitted is merged over or reviewed.
//
// MergeParent is the parent merge step alone.
// It serves a row that merges the parent into a task holding no work of its own.
// It takes the parent's upstream tip, never an owed local one.
// It runs neither the landing gate nor the merge fixer, and it writes the merge record.
// A task worktree with uncommitted changes before the merge is refused, naming the paths.
// A task head that is not an ancestor of that tip is refused, naming its commits by kind, each with its way forward.
// MergeParentIntoWork is the same step for a task branch holding work of its own:
// it takes no ancestry check, and a conflict-resolution session clears its conflicts.
// MergeParentCleanIntoWork takes the same step but aborts a conflicting merge.
// BranchPoint is the one rule a drift capture's branch point is read by:
// the merge record's merged tip when it names one, and otherwise the merge base with the local parent branch.
//
// RunAheadAlign runs the ahead-align fixer, the fixer mode of a row that merged the parent into a plan written ahead.
// It is one cold session that changes no file and writes the re-align report:
// the decision entries it proposes, each naming the cards it changes and the plan gate findings it covers.
// ParseRealignReport is the report's one parser, and it refuses no unknown key.
// CheckRealignReport is Go's check that every finding is covered; the session is re-prompted until the report passes.
// Its turns are kept in the attempt record of the row it serves, never Finalize's.
//
// An action of the board can hold a run's landing until it is done.
// A held run waits in Finalize with no parent lock held, before it merges the parent and joins the landing queue.
// Its board status shows the handles of the actions, and its wait record names what holds it.
// Finalize reads the holds again under the lock, before it gates and right before it moves the parent.
// It does so too right before it merges the pull request on GitHub.
// A hold found there takes the run's queue entry out, frees the lock and sends the run back to the wait.
// A batch leader leaves a held run out when it takes the batch and when it checks its members before the move.
// The batch wait waits for no held run.
// A board that cannot be read holds the landing and is read again, so a failed read never lets a run through.
// A `lym loom pause --after` naming Finalize ends the wait as it ends the one for the parent lock.
// A run whose work the parent already holds has nothing left to hold.
// Bound: a hold written after the last read under the lock does not stop that landing.
// Bound: nor does one stop a pull request the operator merges on GitHub.
// Bound: a hold made on another machine counts once this machine has pulled the board.
//
// Finalize first merges the parent's tip into the task worktree with no parent lock held and runs no gate there.
// It runs the owner checks before that lock-free merge, and again under the lock.
// The lock-free merge takes the upstream tip.
// For a parent ahead of its upstream by owed landing tips alone, it takes the local tip instead.
// A landing known to need GitHub merges the upstream tip of an owed-ahead parent too.
// A parent that already holds the task's work gets no lock-free merge.
// It then writes the run's entry in the parent branch's landing queue and takes the parent lock through the shared guard.
// A `lym loom pause --after` naming the row that waits for the lock ends the wait and halts the row.
// The write that records that halt clears the pause, so a resume waits in the queue again instead of halting at once.
// A landing that needs GitHub does not join then.
// Between the entry and the lock, a first pass waits up to `landing.batch_wait_min` for other runs on its parent.
// The wait lets them land in one batch under one gate run.
// It waits for a running run with no entry while that run's estimated arrival at Finalize falls within the wait.
// It waits only for a run past its recipe's last review row; a run at a review row or earlier is never waited for.
// A run already at Finalize counts as arriving now.
// The estimate sums the median time the hub's in-flight runs spent in each row the run has left before Finalize.
// A run that entered its current row longer ago than that row's median plus the wait's length is not waited for.
// Halts and pauses since it entered the row count in that time.
// The wait ends once no run is due, the queue holds a full batch or the minutes pass.
// It ends too once a pause covers the run, or the run's own entry is gone or has an outcome.
// It never holds the lock.
// A first pass whose pre-verify passed waits for no batch: while that pass stands it leads only the runs already queued.
// While another live run holds the parent lock, Finalize pre-verifies before the batch wait and the lock wait.
// It gates the task worktree, which the lock-free merge left holding the parent's tip.
// The gate takes the key and the narrowing the locked pass would use, and it runs with no lock held.
// Its gate calls take their slots behind every lock holder's.
// Its tier runs therefore go to the farm when they finish there sooner.
// A failure runs the merge fixer before the lock, after its entry gets the failed outcome,
// and a fixer change sends the run back to the lock-free merge.
// A pass is kept with the task head and the parent tip it gated.
// Under the lock, a run whose task head and parent head still match that pass gates nothing and lands alone on it.
// It does so only while no other live run with no outcome waits in the queue.
// With one waiting it leads a batch, so its landing never leaves the waiting runs to merge and gate again.
// A parent that moved meanwhile is merged and gated under the lock as before.
// The run then leads a batch it did not wait for.
// Bound: the pass is kept in the process alone, so a Finalize resumed in another process gates under the lock.
// Finalize keeps the run's landing wait record.
// It adds the batch wait to it, and each stretch of its parent lock wait, as each ends.
// It adds each wait behind queued runs the same way.
// A lock wait stretch is queued behind another run's turn or held up by the run holding the lock.
// The record sits in the run's tracked records directory, so it outlives the worktree.
// Under the lock it first runs the backstop, which writes the ledger landings that a move still owes.
// Such a move is one whose mover ended before it recorded them.
// A holder whose entry has no outcome, and whose work the parent does not hold, leads a batch of the queued runs.
// A holder whose pre-verify still stands leads one only while another such run waits.
// A leader marks in the landing queue the first gate it runs after each take of its batch,
// and each rerun of a chain gate that failed with no failed run.
// The mark names the batch's runs, itself alone included.
// While the batch is not full, the mark also names until when `landing.batch_restart_min` lets it take a joining run.
// Until then the leader reads the queue every few seconds, and a live run that joined with no outcome stops the gate.
// The leader then takes its batch again with that run and gates the new chain.
// A run the gate was stopped for once never stops a gate of the same locked pass again.
// A run whose lock holder's mark names it, or can still take a run that joins, runs no pre-verify:
// the holder's batch lands it.
// Bound: a joining run the batch then does not take, such as one whose task head moved, gates under the lock.
// A run whose current entry holds a fixer change leads no batch and lands in none until a gate pass judged the change.
// This pass's pre-verify passing at the run's task head judges it.
// A run so judged leads a batch with its entry's outcome cleared,
// and a failed batch gate gates its own commit alone first.
// Its failed outcome returns when it frees the lock without landing.
// A run that can only land alone does not land ahead of runs already queued.
// Such a run holds a fixer change no gate pass judged, or its landing merges or drops a pull request.
// When other live runs with no outcome stand in the queue, it frees the lock and waits for them.
// It then takes the lock at the front of the queue.
// Its entry has the failed outcome meanwhile, so no two such runs wait for each other.
// A landing that needs GitHub gets an entry with that outcome for the wait, so no batch wait counts it as still arriving.
// It waits so once in its process, and once more after each fixer session, and never for a run that joined later.
// A wait that a pause covering the run ended does not count towards that.
// The wait ends early once no run has held the lock for the batch wait and `standFreeGrace`.
// Bound: a run whose failed outcome came with no fixer change, or with a conflict, lands alone without that wait.
// A landing queue that cannot be read ends the call in an error, so no run lands alone for want of that read.
// An entry with no outcome gets the failed one before its run's own fixer or fix review runs,
// so no leader takes the run meanwhile.
// The leader builds one chain of landing commits and gates it with its task worktree detached at the chain's tip.
// It bisects a failed gate to the run that fails it, and moves the parent over the passing runs with one fast-forward.
// Each prefix the bisection gates first runs the chain's failed tests alone, when the chain's log names them so they can;
// a prefix where they fail again fails without its whole gate.
// One where they pass passes without it only when those tests are every failure the chain's gate had before any rerun.
// That gate then already passed every other test.
// Otherwise the prefix runs its whole gate.
// A gate whose call failed with no failed run blames no run and sets no outcome.
// Its log then holds the call's error envelope, and no failure report and no failing tier or build line.
// Such a call stopped before or between its runs, as on a farm that takes no run of the hub.
// A log with the gate's farm fault line counts as one too, whatever else it holds.
// The run that gates so under the lock keeps the lock and gates the same tree again until a call judges code.
// That holds for a batch's chain, a bisection prefix and a run gating alone, and it runs no fixer and spends no attempt.
// It waits before each such call, from `outagePauseBase` doubling to `outagePauseCeiling`.
// The outage therefore sends no queued run to merge and gate again, and no run lands ahead of the holder.
// The orchestrator gets one notice when it begins, since nothing halts.
// A record of the lock that no longer names the run after such a wait halts the row.
// The run's entry is held from the first such call: the queue upkeep keeps it if the run's process ends meanwhile,
// and its next join keeps the time it first joined.
// A run whose process ended frees the lock, so the runs behind it can then land first.
// A lock-free pre-verify is the exception: its gate failing so is not run again and keeps no pass.
// The run waits for the lock, where a holder's batch or its own locked gate judges it.
// A run woken with an outcome acts on it.
// A landed run finishes its landing without merging or gating.
// A failed run merges, gates and lands alone under the lock, with its own fixer.
// A run with a conflict frees the lock and merges unlocked before it lands alone.
// A run that lands alone merges the parent again and gates the merged tree under the lock.
// A pre-verified run whose merge-in brings no parent commits onto the head that pass gated gates nothing there.
// When the key has scope all, the gate runs through `gateslot.Tier0BaseCall`.
// It names the task's merge base with the parent read before that merge:
// the parent tip last merged into the task, or the fork point when no merge came before.
// tier0 then runs over the packages the run's whole change and the parent commits merged by that merge reach,
// and the key's other tiers run whole.
// A darn tree-scoped call keeps its targets, which that narrowing does not touch.
// The narrowing does not apply to a beam's landing on its parent, or when no merge base was read before the merge.
// Nor does it apply when the diff from that merge base to the task head touches an untrusted file.
// A trusted file is a source file of the scoper outside a fixture directory, or a file under `docs/`.
// A template, a skill, a config file or testdata may be read by a test the import graph does not reach.
// Nor does it apply when that diff touches a `gate.risk.high_paths` path.
// Otherwise it runs the key's call as it is.
// Bound: no such landing runs a test the import graph cannot reach from the change in tier0.
// A test that reads another package's source files is one example.
// Finalize holds the lock until every way out of its locked pass.
// It re-reads the lock record before each landing attempt.
// A record that does not name the run, or an unreadable one, is Stuck with Halt.
// Finalize merges the parent branch into the task worktree first and then merges the task branch into the parent pair.
// It lands on a parent ahead of its upstream by landing tips whose push is still owed, and on no other ahead parent.
// It never rewrites a parent, and refuses one diverged from its upstream.
// It pushes nothing: it records the landing, and the parent branch's pusher pushes it and marks the board entry done.
// It lands only on the machine that owns the run and its parent; any other owner halts behind OwnerHaltPrefix.
// An origin it cannot reach to judge that is a transient error.
// A landed run applies the changes its task declared to PATTERN entries kept out of git, which no commit carries.
// A failure there is a notice to the orchestrator and never holds the landing.
// A parent that already holds the task's work makes Finalize idempotent:
// it takes the already-landed path rather than merging again.
// A beam lands with no merge-in and no gate once the local parent holds its merged pull request.
// That is a pull request GitHub merged into the parent branch with every beam commit.
// So does a beam with none recorded whose tree equals the parent's upstream tip.
// Its local parent is fast-forwarded to the upstream, and the landing is recorded.
// A beam's merge task is held only once the parent has the task's head as an ancestor, never by an equal tree,
// so a merge that changes no file still lands its commit.
// A landing commit that the task's tip from before its first merge-in already holds is an earlier run's of the same slug,
// and it is never taken as the run's own.
// Any other landing commit of that slug is the run's own, whatever the task committed after a merge-in.
// The parent-side merge squashes by default, except a landing the resolver marks TrueMerge.
// Finalize.Call documents which of its steps is the merge critical section.
// When a pull request is wanted, Finalize merges it on GitHub under the lock instead of landing by a local push.
//
// Each row gates the merged tree through internal/verifytree under its own told gate key.
// A gate judged no code when its result is a crash, a pressure stop, a farm fault, a config refusal or a lost binary:
// the row halts with LandingStopPrefix, spawns no fixer and writes no landing failure record.
// A farm fault halts it only in the gate after a fixer's turn, since Finalize's own gate runs again instead.
// A gate call that ran no test because its gate config did not load runs once more first, on the current lym binary.
// A newer build may have reconciled the config during the first call.
// A gate call that lost its prebuilt binary runs once more first too, since its tests failed on the missing binary.
// A rerun that refuses or loses its binary again halts the same way.
// A gate whose only failures are test packages over time, cost or test count halts the same way, with no rerun:
// cutting tests to a time is the writer's design call, which the run's parent settles by sending the run back.
// Its way forward names that call or a stated cost rise, then the goto to the halted row and the resume.
// A run whose `beam.autonomy` is `full` takes one re-run of such a halt, as of a memory pressure stop, before that:
// its driver resumes the row once per visit, and a package over budget on both runs still goes to the parent.
// A failure of test runs takes one flaky rerun of its failed tests alone on the same head before any fixer.
// A package failed outside any test takes it only when its one failure there is a process its tests left running;
// the rerun then runs that package whole.
// A failure whose tests cannot run alone, such as one of a test that is not Go, takes no rerun:
// a test failure never runs the whole verify twice on one head.
// A failure beside budget findings takes the flaky rerun, and a rerun that passes halts on the findings alone.
// The queue batch gives up its batch on budget findings alone, in its chain gate or its bisection,
// so each run lands alone and its own Finalize judges its own touched set.
// A failing gate spawns the merge fixer, whose whole change is judged against the size and kind caps.
// When the parent has moved since the merge that was gated, the run first merges it and gates again.
// It does so before the fixer starts and before the fixer gets another turn, and it spends no attempt.
// It does so at most `movedMergesBeforeFixer` times in a row, so a parent that keeps moving holds back no fixer for long.
// Bound: an entry with no attempt left halts at a failing gate without that merge.
// A fixer change whose gate still fails when its turn ends for that merge is not judged then.
// The attempt record carries its commit range, and the next judging adds it to the change made since that merge,
// so the caps measure the fixer's commits alone.
// A change over the caps lands only behind the fix review's approval or the operator's acceptance.
// A move of the task branch's remote ref during a fixer session can halt the row.
// It does so only when the new tip holds commits that the task head after the session lacks,
// so the fixer's own commits, pushed by the task branch's pusher while the session runs, pass.
// The halt says the ref moved, since the writer is unknown.
// A fixer or fix review halt names the session by its engine session id.
// That id outlives the run directory removed after a done session.
// Each of these halts with LandingStopPrefix for the orch:
// a spent fixer, a fix review out of rounds, a turn without a usable result and a tree left dirty.
// A spent fixer's halt names the log of the verify the row judged last, never the landing failure record on disk.
// When that log shows the gate call ran no tier, the halt says so,
// and its way forward is to mend the cause the log names, which no commit on the task branch mends.
// It names the fixer's commits, from the entry's baseline to the head its last turn ended at, when there are some.
// A commit made on the task branch after that turn, a parent merge among them, is never named as the fixer's.
// A parent merge onto a fixer change the landing let through refills no attempt, so every fixer turn stays under one cap.
// A failure after such a merge with every attempt spent halts all the same.
// Its halt says the attempts went to an earlier failure that has since passed.
// It says so only when no fixer turn ran after that change.
// A failed verify that writes no landing failure record removes the one an earlier verify left.
// Bound: the fix review lets an over-cap change land behind one reviewer's approval of the fixer's own commits.
// A fix within the caps lands with no perch, so only the gate it passed stands behind it.
//
// HandsBack is the one predicate that names the halts the orch takes over:
// a blocked stop at Finalize whose reason opens with LandingStopPrefix.
// An escalate report halts under EscalateStopPrefix on a tapestry, arras, darn or sampler run, which is no hand-back.
// On a pawl run it halts under LandingStopPrefix.
// Every landing halt also names its cause as a HaltKind, which the run's status records as its halt kind,
// so a driver sorts a landing halt by that kind, never by its reason.
// TransientHalt names the kinds the landing gate can pass when it runs again with nothing changed:
// budget-only failures, a memory pressure stop, a lost prebuilt binary or a farm fault.
//
// Finalize checks the change after each merge of the parent, lock-free or under the parent lock.
// It halts one that adds or changes a file `internal/autorunfiles` lists:
// a file an editor or direnv runs on its own when the operator opens or enters the directory.
// The change runs from the task's branch point to the task head, and a deleted file needs nothing.
// The halt holds until the operator approves the files with `lym loom autorun-approve` from a host shell.
// The approval names its task head and the files listed there.
// It holds while it lists every such file of the change and none differs between that head and the current task head.
// The approval of a change listing a symlink or a nested repository holds at the approved head alone.
// It sits outside every worktree, so no confined session forges it.
// Before that check, Finalize halts a change that adds a path under the _lym or .lym directory.
// It halts only on such a directory at the worktree root, when the anchor is a subdirectory of that root.
// lym keeps both directories under the anchor alone, so such a path is a write that missed the anchor.
// A path is added when the task head's tree holds it and the branch point's tree does not.
// What the task worktree holds does not matter.
// The way forward is to remove the paths from the task branch and resume the run.
//
// Landing config is hub-wide.
// Finalize reads it from the board dir, never from a task worktree's `_lym/config/`.
// A task therefore cannot weaken `landing.deploy`.
// It cannot set `landing.deploy_branches` or `landing.squash` through its own tree.
//
// The landing commit carries the change description, the regression check, the run's rulings and the credit block.
// They are separated by blank lines; the credit block is plain lines, never git trailers.
// PR-Review sets the pull request's body to the same text, so the commit and its pull request carry one credit.
// The pull request's title and body are set again when GitHub holds other text than the change description yields.
// PR-Review does this at every poll.
// Finalize does it before it merges a recorded pull request that is not a beam's.
//
// DescribeTable builds the Describe session: the lead writes the change description and an assistant reviews it.
// Both sessions are told the changed tests a passing verify call left unrun and no later one ran.
// The description names them.
// The reviewer checks the text for the tooling's terms and for missing deliverables.
// It also checks for claims the diff does not bear out.
// The table's gate runs behind the row's own gates: the clean gate, then the description gate.
// The clean gate holds a lead that changed a file of the worktree until it undoes the change.
// Finalize refuses an uncommitted path, and no later row may commit or drop it.
// Its first call releases the reviewer, which waits for it before it reads the description.
// It holds the lead's turn end until the reviewer's end marker exists or the review's time runs out.
// It then hands the lead a review with findings once.
//
// DraftBeamDescription writes a starting point for a beam's change description and starts no agent.
// RecordBeamDescription validates the orch's text with the check the Describe gate runs, and commits it.
//
// This package takes told absolute paths.
// It has no direct production import of internal/lymcwd, per the Told-Geometry Invariant:
// every path it operates on is handed to it by its caller, and it derives none.
//
// This package describes one repository throughout.
// It is not in the Fabric Vocabulary Invariant's owner set.
// None of its identifiers, string literals, or comments may name either fabric-internal side.
// An AST walk over every identifier enforces that ban (internal/lymcwd's TestEnforcement_FabricVocabulary).
package landingshed
