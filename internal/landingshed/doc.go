// Package landingshed owns landing's general producers: the PR-Review row and Finalize.
// Any producer list may name them.
//
// ResolvePullRequest is the one decision of whether a landing goes through a pull request.
// PR-Review and Finalize therefore cannot disagree.
// It reads no file: it is told the `beam.pull_request` mode that holds for the landing,
// the origin facts and whether the task branch has commits beyond its parent.
// A yes marked MergeAtOnce is opened if need be and squash-merged at once when the landing runs.
// A `merge-in` mode is for a beam's merge task alone, and no layer may set it.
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
// The guard also refuses it a raw read of comments.
// It reads them with `lym loom pr-comments`, which hands it the comments of accounts the hub does not trust as data.
// The wait ends on a merge on GitHub or an approval from an account that may push, or on `lym loom pr-continue`.
// The session or an orch runs that verb on the operator's word.
// A wait on the pull request has no timeout.
// A session that ends while the review is open halts the row, and `lym loom resume` resumes it.
// A commit made in the task worktree while the row waits is gated and pushed.
// A gate failure is mailed to the session; one that cannot be mailed, or in an ended review, halts the row.
// A commit pushed to the pull request's branch on GitHub by hand halts the row.
// So does a merge on GitHub at another head than the gated one, also when a fetch of the parent does not bring that head.
//
// A merge or test failure at Finalize ends in the merge fixer or a halt to the orch,
// and Finalize never sends the run back to an earlier row.
// A merge conflict the conflict session cannot settle halts to the orch with the session's account.
// Two sides that ask for different results make such a conflict, and nothing is merged.
// The resumed run merges again, and its conflict session reads the decision in the decision record.
// The task worktree must be clean before and after each merge and after the verify,
// so nothing uncommitted is merged over or reviewed.
// Every merge removes the ignored files it strands in a directory it deleted, whose ignore rules went with it.
//
// MergeParent is the parent merge step alone.
// It serves a row that merges the parent into a task holding no work of its own.
// It takes the parent's upstream tip, never an owed local one.
// It runs neither the landing gate nor the merge fixer, and it writes the merge record.
// MergeParentIntoWork is the same step for a task branch holding work of its own:
// it takes no ancestry check, and a conflict-resolution session resolves its conflicts or hands them back.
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
// Its board status shows the handle and slug of each action, and its wait record names what holds it.
// A hold that appears later, up to the move of the parent or the merge of the pull request on GitHub,
// takes the run's queue entry out, frees the lock and sends the run back to the wait.
// A batch leaves a held run out, and the batch wait waits for no held run.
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
// The run then queues in the parent branch's landing queue for the parent lock.
// A `lym loom pause --after` naming the row that waits for the lock ends the wait and halts the row,
// and a resume waits in the queue again.
// A run that a batch has landed ends its wait and finishes without taking the lock.
// What is left to do writes only records that have locks of their own.
// Bound: a member may settle its test packages' cost baselines before the batch's leader settles the batch's,
// so a baseline the leader then sets afresh may not name the rise it was set under.
// Bound: a beam with a recorded pull request still waits, as the lock covers the decision about that record.
//
// Runs on one parent can land in one batch under one gate run.
// Before it takes the lock, a run waits up to `landing.batch_wait_min` for such runs that are due at Finalize.
// While a batch is not full, `landing.batch_restart_min` sets how long its gate restarts to take a joining run.
// A batch builds one chain of landing commits, gates it,
// and moves the parent over the passing runs with one fast-forward.
// What that gate changes in tracked files, such as a lock file a package restore rewrites, is discarded.
// While another live run holds the parent lock, Finalize also gates the task worktree with no lock held.
// A run whose task head and parent head still match that pass gates nothing under the lock,
// unless it leads a batch of runs waiting in the queue.
// A run whose own such gate fails while the lock holder's batch holds it leaves the failure to that batch:
// it merges nothing, starts no fixer, halts nothing over that failure and waits for the lock.
// A check of that failure that errors, or leaves the worktree off its branch, still ends the call.
// The batch holds its runs from before it builds its chain until it has landed them, left them out or given up.
// A run that answers a failure by merging a moved parent is in no batch until it joins the queue again.
// Bound: a batch can take a run in right after that run found itself in none and before its queue entry says so.
// The batch is then gated again without the run.
// Bound: the pass is kept in the process alone, so a Finalize resumed in another process gates under the lock.
// A run can only land alone when it holds a fixer change no gate pass judged,
// or when its landing merges or drops a pull request.
// Such a run does not land ahead of runs already queued.
// Bound: a run whose failed outcome came with no fixer change, or with a conflict, lands alone without that wait.
// The run's landing wait record holds its batch wait, parent lock waits and waits behind queued runs.
// It sits in the run's tracked records directory, so it outlives the worktree.
// Finalize writes, under the lock, the ledger landings that a move still owes because its mover ended early.
// Such a mover led a batch or landed alone, and marked its move in the landing queue before it made it.
//
// A gate under the lock that judged no code, such as on a farm that takes no run of the hub,
// keeps the lock and gates the same tree again until a call judges code.
// It runs no fixer and spends no attempt, and no run lands ahead of the holder.
// The orchestrator gets one notice after the first pause of the outage, since nothing halts.
// A notice that cannot be sent is tried again after the next pause.
// After a wake of the machine that notice waits out a grace, since the farm may only be reconnecting.
// A record of the lock that no longer names the run after such a wait halts the row.
// So does a `lym loom pause --after` naming Finalize, which is read all through the wait.
// A run whose process ended frees the lock, so the runs behind it can then land first.
//
// When the key has scope all, tier0 in the gate of a run landing alone
// runs over the packages that the run's whole change and the parent commits merged by its merge-in reach,
// and the key's other tiers run whole.
// A darn tree-scoped call keeps its targets, or its guard tests alone, which that narrowing does not touch.
// The narrowing does not apply to a beam's landing on its parent, or when no merge base was read before the merge.
// Nor does it apply when the diff from that merge base to the task head touches an untrusted file.
// A trusted file is a file under `docs/`,
// or a source file of one of the hub's languages that narrows, outside a fixture directory.
// A template, a skill, a config file or testdata may be read by a test the import graph does not reach.
// Nor does it apply when that diff touches a `gate.risk.high_paths` path.
// Bound: no such landing runs a test the import graph cannot reach from the change in tier0.
// A test that reads another package's source files is one example.
//
// Finalize holds the lock until every way out of its locked pass.
// Finalize merges the parent branch into the task worktree first and then lands the task branch on the parent pair.
// A run landing alone lands only the parent commit and the task commit its gate passed on together.
// It fetches the parent again after the gate and writes one landing commit on the gated parent commit.
// It moves the parent onto the landing commit only from that gated commit.
// When either branch has moved, it merges the parent and gates again, once each time it holds the parent lock.
// Bound: a push to the parent between that fetch and the move is met only when the landing is pushed.
// Bound: a merge on GitHub cannot name the parent commit it expects, so a push right before it is not gated.
// It lands on a parent ahead of its upstream by landing tips whose push is still owed, and on no other ahead parent.
// It never rewrites a parent.
// It pushes nothing: it records the landing, and the parent branch's pusher pushes it and marks the board entry done.
// It lands only on the machine that owns the run and its parent; any other owner halts behind OwnerHaltPrefix.
// A task branch gone from origin stops the landing, unless GitHub reports the recorded pull request merged.
// GitHub can delete the branch it merged.
// A landed run applies the changes its task declared to PATTERN entries kept out of git, which no commit carries.
// A failure there is a notice to the orchestrator and never holds the landing.
// A parent that already holds the task's work makes Finalize idempotent:
// it takes the already-landed path rather than merging again.
// A parent whose later commits changed what the run landed still counts as holding it, by the run's landing commit.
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
// Each row gates the merged tree under its own told gate key.
// A gate judged no code when verifytree gives its result the verdict VerdictUnjudged.
// On such a result, the row halts with LandingStopPrefix, spawns no fixer and writes no landing failure record.
// A farm fault halts it only in the gate after a fixer's turn and in the run of failed tests on the parent commit.
// Finalize's own gate runs again instead.
// A gate call that ran no test because its gate config did not load runs once more first, on the current lym binary.
// A newer build may have reconciled the config during the first call.
// A gate call that lost its prebuilt binary runs once more first too, since its tests failed on the missing binary.
// A rerun that refuses or loses its binary again halts the same way.
// PR-Review's gate of a new task head takes that one rerun too.
// A gate whose only failures are test packages over time, cost or test count halts the same way, with no rerun:
// cutting tests to a time is the writer's design call, which the run's parent settles by sending the run back.
// Its way forward names that call or a stated cost rise, then the goto to the halted row and the resume.
// A run whose `beam.autonomy` is `on` takes one re-run of such a halt, as of a memory pressure stop, before that:
// the row is resumed once per visit, and a package over budget on both runs still goes to the parent.
// A failure of test runs takes one flaky rerun of its failed tests alone on the same head before any fixer.
// A package failed outside any test takes it only when its one failure there is a process its tests left running;
// the rerun then runs that package whole.
// The rerun also runs what the failure kept from running, so its pass covers every test of the gate:
// a package whose test binary ended early runs whole, and so do the targets a tier run did not get to.
// A failure whose tests cannot run alone, such as one of a test that is not Go, takes no rerun:
// a test failure never runs the whole verify twice on one head.
// A failure beside budget findings takes the flaky rerun, and a rerun that passes halts on the findings alone.
// The queue batch gives up its batch on budget findings alone,
// so each run lands alone and its own Finalize judges its own touched set.
// Before a run is blamed for a failing gate, its failed tests run alone on the parent commit it was gated on.
// Those of the gate's first run that its rerun did not reach are among them, and each tier runs on its own.
// When every one of them fails there too, subtests included, the row halts with HaltParentFails:
// no run gets a failed outcome, no fixer runs and no attempt is spent.
// A run on the parent commit that gets no verdict halts the row the same way, under the kind of that stop.
// Bound: tests that cannot run alone, and a timeout or build failure on the parent, leave the run to blame.
// Any other failing gate spawns the merge fixer, whose whole change is judged against the size and kind caps.
// When the parent has moved since the merge that was gated, the run first merges it and gates again.
// It does so before the fixer starts and before the fixer gets another turn, and it spends no attempt.
// It does so only a limited number of times in a row, so a parent that keeps moving holds back no fixer for long.
// Bound: an entry with no attempt left halts at a failing gate without that merge.
// A fixer change whose gate still fails when its turn ends for that merge is not judged then.
// It is judged later with the change made since that merge, so the caps measure the fixer's commits alone.
// The same holds when a run halted out of fix review rounds resumes and merges a parent that moved since the halt.
// A change over the caps lands only behind the fix review's approval or the operator's acceptance.
// An acceptance stands over a merge of the parent onto the accepted head, and any other new commit voids it.
// A move of the task branch's remote ref during a fixer session can halt the row.
// It does so only when the new tip holds commits that the task head after the session lacks,
// so the fixer's own commits, pushed by the task branch's pusher while the session runs, pass.
// The halt says the ref moved, since the writer is unknown.
// A fixer or fix review halt names the session by its engine session id.
// That id outlives the run directory removed after a done session.
// Each of these halts with LandingStopPrefix for the orch:
// a spent fixer, a fix review out of rounds, a turn without a usable result and a tree left dirty.
// So does a failure the parent has too.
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
// An escalate report halts under EscalateStopPrefix when Deps.EscalateJudgedFirst is set, as it is for a beam's run too.
// That halt is no hand-back, since the arbiter judges it first.
// Without that decision, the report halts under LandingStopPrefix.
// Every landing halt also names its cause as a HaltKind, which the run's status records as its halt kind.
// Sort a landing halt by that kind, never by its reason.
// TransientHalt names the kinds the landing gate can pass when it runs again with nothing changed:
// budget-only failures, a memory pressure stop, a shortage of temporary space, a lost prebuilt binary or a farm fault.
// A used-up quota of an outside service is one too, and so is such a service that is down.
//
// Finalize checks the change after each merge of the parent, lock-free or under the parent lock.
// It halts one that adds or changes a file that an editor, direnv, Claude Code or Codex runs on its own
// when it opens or enters the directory or starts a session there, such as a `.claude/settings.json` with a hook.
// A skill, agent or command file is judged by its content, so one that holds plain instructions lands.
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
// The change description is written before any merge fixer runs.
// The landing commit therefore also lists the fixer's changes, with their reasons, from its kept reports.
// Bound: a fixer commit that its report leaves out is not listed.
// PR-Review sets the pull request's body to the change description, regression check, rulings and credit block.
// The commit and its pull request so carry one credit.
// Finalize adds the fixes when it merges on GitHub.
// The pull request's title and body are set again when GitHub holds other text than the change description yields.
// PR-Review does this while it waits.
// Finalize does it before it merges a recorded pull request that is not a beam's.
// A title or body that holds a secret of a known form is never sent to GitHub, in a merge's commit message either:
// both rows halt naming its kind and where it stands, and a waiting PR-Review keeps the review open until it is gone.
// Bound: the commit message of a landing without a pull request is not searched.
//
// DescribeTable builds the Describe session: the lead writes the change description and an assistant reviews it.
// A lead told of a WriterStart starts from the description the change's writer left.
// It reads the diff of the commits after it, and another part of the task's diff only to check a statement it doubts.
// Otherwise it reads the task's whole diff, as the reviewer always does.
// Both sessions are told the changed tests a passing verify call left unrun and no later one ran.
// The description names them.
// For facts the diff cannot show, both may read the archived earlier description and the board notes the run filed.
// The reviewer checks the text for the tooling's terms and for missing deliverables.
// It also checks for claims the diff does not bear out.
// The table's gate runs behind the row's own gates: the clean gate, then the description gate.
// The clean gate holds a lead that changed a file of the worktree until it undoes the change.
// Finalize refuses an uncommitted path, and no later row may commit or drop it.
// The lead's turn does not end until the reviewer's end marker exists or the review's time runs out.
// The lead is then handed a review with findings once.
//
// DraftBeamDescription writes a starting point for a beam's change description and starts no agent.
// RecordBeamDescription validates the orch's text with the check the Describe gate runs, and commits it.
//
// This package takes told absolute paths.
// It has no direct production import of internal/lymcwd, per the Told-Geometry Invariant:
// every path it operates on is handed to it, and it derives none.
//
// This package describes one repository throughout.
// It is not in the Fabric Vocabulary Invariant's owner set.
// None of its identifiers, string literals, or comments may name either fabric-internal side.
package landingshed
