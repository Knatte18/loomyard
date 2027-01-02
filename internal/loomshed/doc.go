// Package loomshed owns loom's producer constructors and its durable row names.
// It also owns loom's status seeder.
// Loom's producer lists live in the recipe files under contracts/recipes.
// Tapestry's is composed from the motif and arras recipes through block rows.
//
// The stops its gate rows halt on each name a way forward, as contracts/specs/refusal-spec.md defines one.
//
// Its plan gates and the discussion gate's citation check resolve refs and symbols through a told planindex.Index,
// so the package links no tree-sitter grammar.
//
// NewDiscussionGate maps ValidateDiscussion onto the gate contract and commits nothing.
// ValidatePlan is the plan check, and ValidatePlanLensReview is its lens-review form.
// Cards of batches the run record holds done are history, so their tree-dependent checks are skipped.
// A done card is also frozen:
// ValidatePlan appends a blocking `done-card-edited` finding when its file's hash differs from the one its batch stored.
// Once a batch has begun, 00-overview.md outside its Card Index is frozen as well.
// An overview whose frame differs from the one the run recorded gets a blocking `overview-frame-edited` finding.
//
// A split plan has checks of its own.
// NewPartsGate is the Parts-Write row's gate over the parts.
// ValidatePart is the check of one part's plan.
// JoinParts re-runs it on every part before joining the parts' plans.
//
// Every plan gate and every `validate-plan` mode also takes a PlanContext.
// It adds the blocking checks beyond the plan format's own,
// and the PATTERN checks that read `PATTERN.md` and the base overview from PlanContext.PatternBase.
// contracts/specs/loom-plan-checks-spec.md defines each finding.
// The zero PlanContext skips the checks whose context field it leaves unset.
// PlanContext.Progress, when set, is told the name of each stage of the checks as it starts.
// A worktree with no `PATTERN.md`, or a nil PatternBase, runs no PATTERN check and reads no base.
//
// ValidatePlan and the part check read what the dependencies' snapshot plans create as present,
// while the run's plan-ahead record exists and is not marked merged.
// PlanContext.SkipAheadSnapshots sets that aside.
// AheadSnapshotDirs names the snapshot directories, which are design context for Plan-Write.
//
// A plan gate that passes on informational findings alone writes them to a file under the run's told scratch directory.
// The file is `<gate>-informational-findings.txt`.
// The gate keeps them inline in the log line when it has no such directory or cannot write.
//
// The clean gate (NewCleanGate) fails while the worktree holds any uncommitted path, untracked and not ignored included.
// It asks the session to commit what belongs to its change and delete the rest.
// The run is not halted at a later row.
// NewUndoCleanGate fails on the same paths for a session that must never commit, and asks it to undo each change instead.
//
// The verify gate (NewVerifyGate) runs the verify command it is told.
// The command is the row's own `lym gate test --wait --gate <key>` call,
// so each fix row and writer runs its own key and shares no pass with Weaver's plan-level verify.
// The gate judges the files as the row's agent wrote them, and no step rewrites them while that agent may still edit.
// WithFormatStepOnDone formats and commits the changes since the merge base once a row's producer reports Done.
// WithFormatStepOnFix does so once a fix row hands on a finished fix, which it does as a budget-exempt Stuck.
// A failed step is logged and changes neither verdict.
// Told a tree scope reader, it takes the darn form; otherwise it takes the round form.
// Both forms lint headroom, notebooks and comments before any test, then run the told command.
// The notebook lint fails a Jupyter notebook the branch changed that still holds outputs.
// It never judges another notebook.
// The gate runs no flake rerun, and the key lists the tiers it runs.
// Publish reruns both verifies in full regardless, and stays the guard.
// A watchdog quit of a healthy package has no code fix:
// the way forward is raising `gate.busy_quit_sec` through `lym config gate` from the prime, then re-stepping the row.
// The darn form requires the merge base reader and has no skip path.
// A tree-scoped diff is one wholly under the hub's configured non-production trees.
// For one, an empty tree-scoped command runs nothing and passes, so an empty tree scope never falls back.
// An impact-scoped pass lets through a break only the whole module shows;
// Finalize's whole run catches it for every diff touching production code.
// In the darn form a failed run naming failed tests alone keeps them, and the next arrival runs them alone first.
// A told VerifyBudget notices the run's parent once the gate has run past its limit, and stops nothing.
// The pauses for the farm are not counted against that limit.
// Told a farm wait, the verify and red-first gates run a command the farm gave no verdict again, until the wait is spent.
// A gate call that ended on its own error before any run failed fails terminally, unless it refused its scope.
// So does a command whose shell could not start.
// Told a parent merge, a budget-only result behind its cost baselines merges the parent once and arrives again.
// Bound: a restarted driver starts the kept tests and the budget's clock afresh.
//
// The red-first gate (NewRedFirstGate) holds a darn writer's handoff on a bug fix until its test is shown red first.
// An entry without the `bug` label (gateslot.BugLabel) passes at once and runs nothing.
// So does a decision record holding an added entry whose title opens gateslot.NoTestSeamTitle.
// So does one whose title opens gateslot.NoBugFixedTitle, for a change that only adds tests pinning existing behaviour.
// So does a committed diff from the merge base that changes only prose, as gateslot.ProseOnly judges its paths.
// The check judges each test by the red-first kind of its own language's row, and one red test is enough.
// Tests of a row that names the kind none pass too, since no check can show them red.
// So do tests their row's kind cannot select or run.
// A diff that adds or changes no test holds the run without spending an attempt.
// One whose tests the check cannot tell is unjudged instead, and passes.
// The hold lasts until a new commit or the parent's record.
// Every other failure names its cause and its way forward, such as a test package over its time budget.
// It is terminal only for a run that no change to the code mends:
// that is one whose shell could not start, or an unjudged run.
// Such a run shows no test package over a budget, no signal and no refusal of another step.
// A refusal beside a refused config or a farm fault is not told apart from that cause's own, so it does not count.
//
// The follow-up gate (NewFollowupGate) holds a handoff while the entry's follow-up note waits for the run's text.
//
// The Plan-Write rotation archives the prior plan and the run record,
// so the next Weaver run starts over the new plan instead of refusing the old record's plan drift.
// `_lym/plan/`'s top-level files hold exactly one plan generation.
// A retired generation lives in the rotation's archive, with its run record in a subdirectory beside the plan files.
//
// The Darn-Write row's producer (NewDarnWrite) wraps the gated darn writer session.
// The decision record Record-Write wrote is the writer's scope.
// A call that finds it or its support log missing halts the run Stuck before any session.
// A record the committed history holds but the working copy lacks is restored from that history.
// It is never written again from the board entry.
// A stop marker the session wrote halts the run Stuck after the commit, with the parent's answer as the way forward.
// A condition stop marker beside it marks a stop on a condition the task body names;
// the stop report's own way forward then stands instead.
// A profile switch marker hands the task back, on a run whose settings name another profile to go on under.
// The run then switches to it with its branch back at its start commit, and reroutes to a new writer that is told why.
// A gate-failed Stuck keeps its record and gains the resume way forward.
// It gains only the resume step when the gate's reason already names a way forward.
// When the parent settles the failed gate, the way forward names the drift amendment ahead of the resume.
// Prior work told to a spawn is the latest recorded outcome, the branch's commits beyond base and the scratch entries.
// A spawn interrupted before it recorded an outcome is still named by those commits.
// A profile switch takes earlier work off the branch, so no outcome is told until a writer session returns.
// Scratch entries with no commit and no outcome are listed with no claim of who wrote them.
// Every agent of the task shares the scratch directory.
// DarnDeps.RecordWriterCommit keeps the commit the writer first ended its turn on with a clean tree.
// The commits after it are the ones its change description may not cover.
// A Done session is then guarded by DarnDeps.CheckRecord, and findings halt the run Stuck with no re-prompt.
// Every restore keeps each `Added after Discussion` entry the record held.
//
// The Dossier-File row's producer (NewDossierFile) ends a darn run whose writer wrote a report and no code.
// It makes the run's board entry a dossier whose body is the report, with no agent.
// A missing or blank report, a task branch that changes any path, and a board refusal each halt the run Stuck.
// The report's file stays committed with the run's records, so no halt loses it.
//
// The No-Change-Check row's producer (NewNoChangeCheck) guards a darn run that may change no file of the repository.
// It halts the run Stuck before it lands when the task branch changes any path, and spawns no agent.
//
// The Lost-Checks row's producer (NewLostChecks) judges the whole committed change once its review is over,
// so the commits of the review's fixer count too, and spawns no agent.
// It halts the run Stuck on a removed test or a new skip that no `Loosened-Check:` trailer names.
// A moved or renamed test and a dropped assertion never halt it.
//
// The Sampler-Session row's producer (NewSamplerSession) keeps one interactive agent session in the run's worktree.
// It waits, with no timeout, for the done flag `lym loom sampler-done` writes into the sampler record.
// Judging a flag stops the session, then reads the code checkout:
// uncommitted paths clear the flag and bring the session back;
// a decision record with findings is Stuck with Halt; an intact record on a clean checkout is Done.
// A strand that dies unstopped is Stuck with Halt, and so is a start failure that is not transient.
// Every verdict, Stuck or error stops a live session, but a cancelled context leaves it running.
//
// OperatorWaitRows lists the rows at which a running child waits on something outside it with no agent working.
// WaitsOnOperator reports whether a row is one of them.
// A step at a listed row counts as active, so no watchdog ends a wait on the operator.
// A wedged step there is ended only by `lym batten cancel` or the row's own halts.
//
// The Record-Write row's producer (NewRecordWrite) writes a darn run's decision record and support log with no agent.
// It holds the lock every writer of the record holds, from its first look at the files through the commit.
// BoardRecord renders the record with the entry's body verbatim in one fenced block under `## Goal`.
// The block of an entry with a blank body holds its title and brief instead.
// A board with no entry for the run is reported as Stuck.
// So is an entry body holding a CLI error envelope, which a failed verb's captured output leaves there.
// So is an entry whose title, brief and body are all blank.
//
// The Record-Seed row's producer (NewRecordSeed) is Record-Write in a stored-only mode.
// It writes a missing record only from the entry's stored record, so it never clobbers a record a Discussion approved.
// A missing record with no stored record is Stuck with nothing written.
// Its way forward depends on whether the recipe holds a Discussion row.
//
// The Ahead-Check row's producer (NewAheadCheck) runs before any plan is written.
// It decides whether a run plans ahead of its unlanded dependencies or waits for them.
// Its record is PlanAheadRecord, read and rewritten only through ReadPlanAhead and UpdatePlanAhead,
// so a key it does not declare survives a rewrite.
// ParsePlanAhead reads the record's bytes as a commit stores them.
// On entry a record holding a verdict is removed with the snapshots and the verdict file,
// and the board's mark is cleared.
// A record holding only the first yield's time is a re-call after a yield and is kept.
// A dependency that no longer counts as planned gives the verdict wait with no session.
// Each other unlanded dependency's decision record and plan are snapshotted from its records branch.
// A tip that cannot be read is Stuck, and its way forward is a pull from the hub's prime worktree, then a resume.
// An unapproved snapshot plan yields until the snapshot wait has passed since the first yield.
// Each such yield rewrites the record, so the record's modification time shows the run is still being called.
// It then gives the verdict wait.
// Otherwise one check session judges the snapshots and writes the verdict file, which ParseAheadVerdict reads strictly.
// Every verdict sets the board's mark to the unlanded dependencies.
//
// The Ahead-Await and Dependency-Await rows share one producer (NewDependencyAwait), told the phase it runs in.
// Ahead-Await, before any plan, acts on a wait verdict alone; Dependency-Await, after the plan's approval, acts on any.
// While a dependency of the run's board entry is pending, the row yields, and its park mark in the record says so.
// The mark names the row.
// It is committed before the first such yield, since a yield persists nothing of its own.
// Once none is pending, the row commits the mark's clear alone and merges the parent.
// Ahead-Await then sets the merge record's aligned tip to the merged tip and clears the board's mark.
// Last, it marks the record merged and settled.
// Dependency-Await instead re-aligns the plan onto what landed.
// It takes the drift baseline capture again on the merged tip.
// It then runs the plan gate over the merged tree with the snapshot exemption set aside (PlanGateFindings).
// The re-align fixer proposes decision entries over the gate's findings.
// Go records them as plan amendments while the cards they change stay within arras.plan_ahead.realign_cap.
// Over that cap Go records none, and each pass returns the Stuck until the run's status history holds it.
// The row then sets the aligned tip, marks the record merged, and routes the run.
// A plan amendment record reroutes the run to the plan review.
// A clean gate settles the record and clears the board's mark.
// Findings with no amendment are Stuck for the parent.
// The board's mark stays set until the row's Done, so a reroute keeps it until the re-aligned plan is approved.
// Each mark is committed with its step, and a re-entry skips each step whose mark the record holds.
// A realigned mark whose recording did not land is cleared instead, and the fixer runs again.
//
// A raddle run's state is RaddleState, the run's `state.json`.
// It is read and updated under one lock, and a key it does not declare survives a rewrite.
// CheckRaddleProposal is the one check of a proposal on disk,
// and RecheckRaddleBoard is the one re-check of it against the board as it is now.
// NewRaddleGate maps the check onto the gate contract.
// StoreColdProposal stores the run's first passing proposal as the cold proposal once and never overwrites it.
//
// The Raddle-Write row's producer (NewRaddleWrite) wraps the raddle session.
// The run's first call records its mode, and every later call and Raddle-File read it from the state.
// The Raddle-File row's producer (NewRaddleFile) is a Go row with no agent.
// A proposal that fails its checks goes back to Raddle-Write, and the failure after two returns halts the run.
// It releases every task it files, bar one under a park, which the board releases once that park lifts.
// So the parent's dobby starts each once its waits have landed;
// the beam shape releases its tasks once the project is a beam, and no lifted park releases one before that.
// Its notice to the parent names each filed task that stands under a park, and claims no park when none does.
// A step whose outputs carry the hash of the proposal now approved is skipped,
// so a retry after a crash finishes the steps it missed.
//
// NewGoalApproval, the Goal-Approval row's producer, wraps the session that puts a goal's record to the operator.
// It is Done only while the record is the one the operator approved, and it then settles the record on the board entry.
// A record approved before the row runs needs no session.
// OwnsDecisionRecord names the rows whose session writes the decision record while the row runs.
//
// InterruptPolicies also names the pawl recipe's Beam-Up, Beam-Await and Beam-Down rows as reinvoke:
// each spawns no agent and is idempotent.
// The agent Drift rows are reinvoke too: each probes for a live chair and reattaches to it.
//
// Every producer written here honours two obligations that Shed cannot enforce:
// it returns exactly Done, Stuck or Awaiting, and it surfaces context cancellation as a non-nil error, never as Stuck.
package loomshed
