// Package loomcli is the `lym loom` command:
// it bootstraps and drives one task's phase machine per worktree on the generic shed engine.
// It carries the verbs through which the operator and the run's parent answer its gates.
//
// The step, status, pause and goto bodies are the shared `internal/shedverbs` verbs, mounted with loom's own text.
// A run's shed and routing come from one recipe-keyed builder in `internal/loomrecipe`, pawl's recipe included.
// The wiring branches on the recipe's rows and keys, never its name, and an empty recipe reads as tapestry.
//
// No run reflects its friction notes: a run ends at its Finalize row, and no row spawns a reflection agent.
// A `blocked` or `failed` halt and an interrupted stop write their Go halt note and spawn no reflection,
// so no stop holds the driver lock for a friction session and `lym loom resume` never waits on one.
// A blocked halt's note quotes the producer's own report with its line breaks kept, such as an agent's stop report.
// An interrupted stop's note carries the `interrupted-stop` anomaly kind, never `producer-hard-failure`.
// A lym end of the run's processes, as a cancel, a teardown or a hand-over, stops a loop on purpose.
// The note of such a stop carries `deliberate-stop` instead.
// Its run still reads failed, and a driver hands the stop back.
// A failed halt carries `build-skew` when it is on a board stencil that a newer lym build wrote.
// So does one on a config refusal of a hub such a build reconciled.
// In both, the run's lym was older than a board stencil or a config it read.
// That is a binary to update and not a lym defect.
// The driver hands such a run to a fresh driver when a newer build is on disk.
// A failed halt whose status records a transient class carries `transient-stop`:
// an infrastructure failure classed transient, which a re-step can clear and which is no producer defect.
// A step loop re-steps it once, except a board-claim, agent-start or strand-lost failure.
// The driver settles those within its bound.
// It re-steps a git-transport or GitHub API stop with waits, for as long as it stays network-class.
// It sends every other class to the tackler.
//
// The `lym loom` verbs serve loom runs only.
// `armAt` refuses a recipe that does not declare the loom contract.
// It does so right after the recipe is resolved and before any wiring.
// It also refuses the plan verbs on a recipe with no Plan-Write row;
// it refuses `validate-parts` on a recipe with no Parts-Write row;
// it refuses `join-parts` on a recipe with no Parts-Plan-Write row.
// `lym loom checklist` is exempt, being a read-only pane the pre-run never arms.
//
// A run's decision record follows its recipe's rows:
// a recipe with a Beam-Await row keeps the beam's project record under the beam's slug,
// and every other recipe keeps the discussion record.
// Each status transition writes `<FSM state> · <producer>` on the run's board entry.
// At the implementer row the status also shows the implementer:`running · Weave · Weaver`.
// A finished run writes nothing when its recipe has a Finalize row, whose landing marked the entry done;
// it writes nothing with a RaddleFile row, whose filing ended the entry or turned it into its project.
// A darn run with `darn.dossier` on has made its entry a dossier in its Dossier-File row,
// and no status transition after that writes on the entry.
// A darn run whose writer hands the task back goes on under the profile `darn.switch_profile_to` names, and asks nobody.
// Its task branch goes back to the run's start commit, here and on origin, with the writer's commits kept under a tag.
// Its board entry and its local config take the new profile, and its usage record names both profiles and the reason.
// A switch that fails or is cut off is finished by the next step.
// A finished motif run makes its entry a Sketch, a note of the built-in type `sketch`, with its record stored.
// The board can refuse that as an invalid write.
// In that case the run warns, leaves the entry draft and mails its parent the refusal.
//
// A run seeded with the recipe `pawl` is a beam's life.
// It has no plan, no review round and no reroute edge.
// Its Finalize halts, behind its own prefix, while an open member or a pair forked from the beam still works.
//
// `decision add`, `replace`, `rule` and `store` copy the committed record onto the board entry.
// None copies a beam's project record.
// A failed copy is reported as `record_store_error` and never fails the verb.
// `decisionCallerRefusal` is the caller rule of `decision add` and `decision replace`:
// an orch on the run's beam chain, the run's own arbiter with `--by arbiter`,
// and a sampler run's recorded session strand with `--by operator` only while its Sampler-Session row is current.
// `decision add` also takes `--by answerer`, from the RELAY program of an orch on that chain alone.
// That call records a decision the relay's answerer settled from the run's records.
// The beam chain is read from the origin records with no regard to which orch is live:
// the orchs above the run's pair, or for a beam's project record the beam's own orch and the orchs above it.
// `decision store` admits the same orchs.
// `decision rule` takes the callers `decision add` takes with `--by parent` or `--by operator`;
// the arbiter call writes an arbiter's own rulings.
// `decision rule` posts a notice quoting the ruling to the run's live agents.
// At the Describe row, where no agent can change the work any more, it refuses a call without `--no-change`.
// That refusal names a board note for a new task as the way to change the work.
// It records one with the flag there and posts no notice.
// Both hold at that row whether or not the task's scope is closed.
// A chain that cannot be read still admits the orch the run's notices go to, here and at `parent-review answer`.
// `decision add`, `replace` and `store` refuse a raddle run, naming the goto or the filed parts.
// Some recipes write the record in a Record-Write row, or in a Record-Seed row in place of a record row.
// On those, `decision add` and `replace` refuse a record that row has not committed, and each way forward names that row.
// `decision add` with `--amends-plan` or a PATTERN change is refused while the run's drift judge session is open.
// `decision add` and `replace` refuse every caller once the task's scope is closed:
// from the recipe's first Code-Review row, or once that segment has run, until its Finalize row.
// `add` still takes a `bug` entry's call that only records why the red-first check does not apply.
// Such a call changes no scope.
// The refusal names `decision rule` for a call on how the run goes on,
// and a board note in the task's project for work outside the run.
// `decision replace` commits a whole record with a `Lym-Record-Replaced` trailer under the run's decision lock.
//
// `parent-review answer` records the parent orch's answer to the run's latest ask.
// It admits the operator's unnamed shell and the strand the ask went to.
// It also admits an orch on the run's beam chain, as the decision verbs read that chain.
// `parent-review await` is the asking agent's capped wait on the same ask, and it writes nothing but a timeout.
// The Discussion-Review parent seat reads `motif.discussion.review_ask_parent`.
// The Code-Review parent seat reads `loom.code.review_ask_parent`.
// They read them on each call, and an unreadable value reads as false.
//
// The rows `loom.notify_parent_on` names post a `[row reached]` notice once per visit.
// It and the review and drift-judge requests go straight to the parent orch, past the run relay.
// A name that is no row of the recipe refuses the shed.
// A failed read, write or post only warns: a notice never stops the run.
//
// `wire` loads the hub's `sampler.yaml` and `hardener.yaml` strictly, refusing a malformed file before any row builds.
// It fills `Env.GateFixer` through `gateFixerSeam`, so a failure at a writer's idle boundary goes to a cold fixer first.
// The seam returns the spec unchanged on the prime and outside a hub.
// A malformed `## PATTERN changes` section refuses the launch of every fixer but the discussion gate's, which mends it.
//
// # Start
//
// `lym loom start` resolves the recorded parent branch, seeds the status file when absent and commits the seed.
// A first seed clears the friction directory and pins the body hash of every installed registry stencil.
// A first start is one with no status file.
// Some recipes build only from a stored decision record.
// A first start of such a recipe refuses an entry that holds none.
// It refuses before the status file is seeded, naming the re-run as motif.
// A resume, and a start over an existing status file, pass over that check.
// It brings up the worktree's tmux session, ensures the status strand and spawns the per-hub watchdog best-effort.
// A failure of the follow-state and window selection is logged and never fails the start.
//
// Start and resume refuse, before anything else, a run whose status file another machine owns:
// the kind is `owned_elsewhere` and the message names `lym adopt <subject>`.
// A step refuses such a run with the same message and the kind `busy`, before it applies an arbiter attempt,
// and a loop stopped by that refusal does not mark the run failed.
// While a driver holds the driver lock a step judges no owner, since the start or resume that spawned the driver did.
// A run a live pause covers is refused with the retryable kind `paused`, and the message names `lym tender resume`.
// A run parked at a dependency wait row is refused with the kind `parked`, unless the dobby's resume pass starts it.
// Before spawning a driver they refuse an unfinished merge with `merge_in_progress`.
// A run at Ahead-Await, Dependency-Await or Finalize is the exception:
// each of these rows redoes its own parent merge-in.
// Ahead-Await and Dependency-Await are excepted only while their parent merge is still to come.
// A driver `start` spawned may still be alive without its driver lock when the handshake's wait ends.
// That start is refused with the retryable kind `driver_starting`, and the driver is left running.
// A halted run whose run lock or driver lock is still held is waited for, and acted on once the lock is released;
// the wait wakes at most once a second and backs off while the lock stays held.
// Each further attempt first repeats the pause, owner and act checks.
// The wait ends at the caller's keep-warm cap.
// Past the cap, or at once under `--no-wait`, the run is refused with `driver_not_parked`.
// Each attempt gives up the bootstrap lock before it pauses, so a driver's own step is never held off.
// A driver that holds its driver lock and waits out a network failure is answered at once, naming the wait.
// A driver at work on a running run is left working.
// An earlier lym drove a run from an agent session with a strand of the driver role.
// Such a strand drives nothing any more: start and resume end it before they spawn the driver.
//
// start returns once the driver has taken its driver lock, which it holds for life.
// The success envelope carries the run's driver, slug, run id and status file.
//
// # Resume
//
// `lym loom resume` takes the bootstrap lock start takes and decides by the run's state:
//
//   - no status file: refused, naming `lym loom start`.
//   - done: a no-op success.
//   - awaiting at a Bouncer row: handled as a halted run when a circling decision is recorded, otherwise refused.
//   - awaiting at any other row: refused, naming `lym loom goto` to an earlier row.
//   - running: a no-op success when a lock is held, otherwise refused, naming `lym loom start`.
//   - halted with a lock held: waited for as start waits, then refused with `driver_not_parked`.
//   - halted with the driver waiting out a network failure: answered at once, naming the wait, with nothing changed.
//   - halted with no driver: a driver is spawned and the envelope names its pid, or refused with `merge_in_progress`.
//
// As start does, a resume brings reed up and keeps, replaces or adds the status strand.
// It does so before it spawns a driver, so a run resumed after a reboot gets its status pane back.
// A failed restore never fails the resume: the envelope's `status_pane` names it and `lym loom start`.
// Resume adds no other strand.
// It moves a viewer only when the restore replaces the status strand whose window they are viewing.
// A start or resume that spawns a driver compares the run's stencil pins with the installed stencils.
// The envelope lists each changed or missing stencil under `stencils_changed`.
// When any was changed by hand, one notice to the run's parent orch gives the counts, never the names.
// Changes that a lym update alone made send no notice.
// `lym stencil changed <slug>` prints the list in either case.
// A failed compare never fails the verb.
// `lym loom circling continue` refuses at or past the review generation's hard cap.
// The refusal names `circling accept` or raising the cap.
// Its `--in-scope <finding-id>` rules in scope a finding of a decision escalation that the parent rules on:
// a decision-class finding, or a design finding the round's fixer handed over.
// The next round then carries it as fixer work; any other cause, and an id naming no such finding, is refused.
// At a Bouncer row both circling verbs admit the run's arbiter only while its in-flight marker stands.
// The marker stands until its deadline.
// At a Finalize halt they refuse the arbiter, since only the run's parent lifts a landing halt.
// The parent is the operator's unnamed shell or an orch on the run's beam chain, as the decision verbs read that chain.
// At either stop they refuse any other named session.
// The parent outranks the arbiter and is always admitted:
// its call over a standing hold records the decision, then marks the arbiter's attempt overridden and stops its strand,
// so the run's driver hands the stop on at once instead of at the arbiter's deadline.
// A decision the arbiter records is marked as its own, and its attempt's conclusion never withdraws the parent's.
// `circling accept` passes over an open BLOCKING finding, a red live gate and an unread input, at every autonomy level.
// A late `circling accept` on a round already accepted, whose run has left it, records nothing.
// It answers ok with `settled` in place of the refusal of a run not awaiting at a Bouncer row.
//
// # Plan card verbs
//
// The sanctioned way to add or drop one plan card and renumber the cards after it is these verbs:
//
//   - `lym loom insert-card <position> <slug> --intent <intent>`
//   - `remove-card <position>`
//   - `restore-renumber`
//
// A renumber rewrites card ids, headings, `Commit:` prefixes and the Card Index.
// It also rewrites bare card references and the numbers in a table's card column.
// The success envelope's `prose_mentions` lists the lines holding a bare card reference it could not rewrite,
// and the table rows holding a changed number that may or may not name a card.
// The agent checks those by hand.
// Done cards, and the overview outside its Card Index once a batch has begun, are frozen and keep their references.
// A reference there keeps the numbering it was written with.
// The envelope's `frozen_mentions` lists the lines there that the call would otherwise have rewritten or reported,
// so a line an earlier call left stale can be missing.
// `insert-card` and `remove-card` refuse a position at or before the last card of any batch the implementer has begun.
// They touch only the current generation's card files and the overview's Card Index, and never commit or approve.
// Every call writes a journal before it changes the plan directory.
// A failure undoes the call; one whose undo fails keeps the journal, and `restore-renumber` completes the undo from it.
// The restore discards any edit made to the journaled files since the interrupted call.
//
// # Format step
//
// A run that records a parent branch formats on its own:
// a row whose agents write code runs the format step once its gates have passed and none of them edits again.
// A failed gate therefore leaves the files as the agent that fixes the failure read them.
// The step reads `gate.format` at each run and formats nothing while it is false.
// The run's parent is told each language or file the step left unformatted.
// `internal/sourceformat` formats the files the task branch changed since its merge base.
// Every row of the shipped table takes part.
// The step commits the rewrite.
// While `gate.unused_imports.remove` is true, `internal/unusedimports` first removes those files' unused imports.
// It commits the removal once the build steps of those files' languages pass without them.
// Else it puts the files back and notes it.
//
// `lint-comments`, `lint-limits` and `lost-checks` run from the anchored directory or any directory below it.
// They run from the records sibling too.
// From each they act on the same worktree's code checkout.
// `lint-limits` checks a help text's byte cap and a package's test count against the merge base with the parent branch.
// It reads both from the source and runs no test.
// `lost-checks` lists the tests, skips and assertions by which the branch's commits weaken the tests.
// It fails on what the run's Lost-Checks row would hold on, from the same merge base.
// `validate-description` runs from any directory of the worktree or its records sibling, above a subdirectory anchor too.
// From each it checks the same change description.
//
// # Output paths
//
// `lym loom output-paths` prints the output files of the caller's run as absolute paths, by name.
// An agent asks it right before it writes, so no output path has to survive a context cycle in the agent's handoff.
// It reads the shuttle run records of the worktree, the caller's own by its strand name.
// A caller no record names gets the runs of the row in progress, unless it is a strand and a record does not read.
// It runs from any directory of the worktree or its records sibling, above a subdirectory anchor too.
// It arms no run and needs no loom seed.
//
// # Files a run left behind
//
// `lym loom set-aside` clears untracked files that a run's agents left in its worktree.
// It also clears one whose name an agent's `rm` is refused for.
// A run's start records the untracked and ignored paths already there in the worktree's never-tracked directory,
// and a resume records them for a worktree that has no record.
// The verb never moves one of those, nor a file ignored now, and without a record it offers none.
// Without an id it lists the paths that came later, each with an id that is safe in a shell command.
// With ids it moves those paths under `.scratch/set-aside/`, so nothing is lost by a wrong pick.
// The record cannot tell an agent's file from one the operator added while the run went on, so the caller picks.
//
// # Description rules
//
// `lym loom description-rules` prints the hub's copy of the final-summary spec.
// It holds the format and content rules every writer and reviewer of a change description follows.
// It runs from any worktree of the hub, arms no run and writes nothing.
//
// # Call rules
//
// `lym loom call-rules` prints the hub's copy of the run-calls spec:
// the causes of a review escalation, who settles a run-level call, how a call is recorded and what a closed scope takes.
// The run's parent, its forks and the arbiter settle a run's calls by it.
// It runs from any worktree of the hub, arms no run and writes nothing.
//
// # Validate plan card checks
//
// Every `lym loom validate-plan` mode but `--require-approved` also runs these card checks:
// `test-tier-unstated`, `seam-test-unlisted` and `doc-go-unlisted`.
// An absent `gate.yaml` skips the tier check.
//
// # Validate discussion
//
// `lym loom validate-discussion` on a tapestry run also tests the decision record's cited paths and symbols.
// A darn run tests no citation.
//
// # Goal interview
//
// With `motif.discussion.goal_interview` set, a run's Discussion is the interview a goal project starts with.
// It is held for the project the run's task stands in.
// A task in no project, and a project whose goal is approved already, refuse the Discussion.
// Its record states the goal, the checks, the budget and the level, and the discussion check reads their form.
// The operator approves the reviewed record in the pane of the Goal-Approval row's session.
// `lym loom goal-propose` notes the record the session puts to them.
// `lym loom goal-approve` takes only the phrase the operator typed after that, over the same record.
// It writes the goal, the checks, the budget and the approval at that level to the project.
// The run's board entry holds the record only once that row is done.
//
// # Validate plan lens review
//
// `lym loom validate-plan --lens-review` runs the flag-less check set plus one more check.
// That check is that the plan directory's `lens-review.md` holds a recorded lens review.
// `--part <name>` runs the check a part writer's own gate runs over the named part's plan.
// Both run alone, refused when combined with another mode flag.
// `lym loom validate-parts` runs the check the parts gate runs and changes nothing.
// `lym loom join-parts` joins the parts' plans into the plan directory.
// It refuses unless the run stands at the running Parts-Plan-Write row and the caller is that row's chair strand.
// A rerun within the row discards whatever the chair added after the last join.
// Its envelope's `prose_mentions` lists the lines holding a card reference it could not judge.
//
// # Validate plan overlay
//
// `lym loom validate-plan --overlay` checks the plan with proposed plan file contents laid over it in memory.
// The contents are read from stdin as JSON.
// No byte under the plan directory is written.
// It validates target-list, verify-command and card-text changes.
// It never validates a code change or an added, removed or renamed plan file.
// It is exclusive with `--lens-review` and `--require-approved`.
//
// # Arbiter
//
// `lym loom arbiter <run-id> --envelope <path> [--report <path>]` is run only by the run's driver.
// The driver runs it at a stop it cannot settle.
// It spawns a cold arbiter agent through shuttle, waits for its verdict file and prints the validated verdict.
// The arbiter's model, timeout and spawn budget come from `shed.yaml`:
// the keys `shed.arbiter`, `shed.arbiter_timeout_min` and `shed.arbiter_max_spawns`.
// A loom recipe's own values come through its profile block's `shed` object.
// The verb's body is `internal/shedarbiter`'s, and the eligibility rule lives in `internal/arbiterstop`.
// The verb refuses each of these with the hand-back to the run's parent as the way forward:
// every ineligible stop, a missing status file, an unreadable envelope and a spent budget.
// A zero `shed.arbiter_max_spawns` is refused the same way.
//
// Each spawn is an attempt, and `attempt.json` is written before it,
// so the attempt counts against the budget whatever happens next.
// The budget is counted from those records, so a restart never resets it.
// The arbiter may make one fix of its own, committed on the task branch.
//
// The prompt carries `amendment_target`:
// the recipe's key once the current generation's plan is approved, and `none` otherwise.
// It is read at each spawn, so a drive that began before approval still routes.
//
// A re-run for a stop key an attempt already arbitrated spawns nothing:
// it returns that attempt's verdict or waits on its live arbiter until its deadline.
// Once the stop was handed to the run's parent, a later stop at the same key gets a fresh arbiter within the budget.
// An applied `resume` whose stop key is unchanged is refused, since the run stopped at the same place again.
// A `resume` the verb finds unsound reads `hand-on` with cause `precondition`.
// The verb moves no run itself:
// the verdict's goto is performed by `lym loom step <run-id> --until-stop --arbiter-attempt <N>`.
// A guard refusal inside that re-launch refuses the attempt, and the driver hands back with the refusal text.
//
// The told goto guard refuses a goto onto Finalize while the parent's code checkout holds tracked dirt,
// and a goto onto a review or fix row whose verdict is settled.
// It ends every fixer role registered under the pair once a goto is admitted, before the move is written.
// Once the move is written, the goto sets aside the worktree's interrupted shuttle runs,
// so the rows it restarts start fresh sessions instead of resuming one.
//
// # Go driver
//
// `lym loom drive` is the hidden role verb that drives a run, spawned by start, resume and a hand-over.
// It mounts `internal/sheddriver` with loom's seams, whose loop, rule table, hand-back and tackler govern it.
// It holds the run's driver lock for its whole life, so a settling driver reads as live and a second driver refuses.
// Except on Windows, the step loop it starts runs in the driver's own process,
// so a run keeps no keeper or loop process beside its driver.
// The driver's detached stdout and stderr go to the driver log, never to start's output.
// As it exits over a run that is done or paused at its own pause condition, the driver closes the worktree's session.
// The session stays while a strand other than the status strand is live, held or not placed, or a pause covers the run.
// It stays at every other stop too, since someone goes on with the run or must look at it.
// The next start opens a session again, and resume does so for a paused run.
// A driver spawned by a session of another hub, as a run session of a sandbox's owning hub is, gets no strand name.
// So the driver acts as no session of that other hub; a driver spawned from the run's own hub keeps its spawner's.
//
// A step at a row waiting on the operator reads as active to the step watchdog and as a live wait to dobby.
// Those rows are Beam-Await, PR-Review and Sampler-Session.
//
// A target's background pusher runs a hidden role verb.
// Its command line is `lym loom pusher --worktree <worktree> [--slug <slug>] [--board|--landing] [--push-now]`.
// It resolves the worktree its flag names, never the cwd, and arms no run.
// With --board or --landing the target is the board's branch or the landing target of the hub that directory sits in.
// --push-now marks the target's ledger entry before the lock is tried, so a running pusher wakes on it.
// A pair's pusher, not the commit, runs the pre-push reconcile before each push, under a pause of the run too.
// A stop of the check that would pause a run a pause already covers pauses nothing.
// A pause of the hub holds no pusher but the board's, so every other pusher's git calls pass the pause gate.
// A pusher that leaves a push unpushed prints why in its output's declined field.
// The prime's pusher pushes its records for every batten run and runs no check.
// The board's pusher commits and pushes through Board.PusherSync,
// and the landing target pushes only the landing tips of its parent step.
// HostPushersInProcess runs the same pusher inside the calling process, each on a goroutine of its own.
// lym's root installs it for the dobby, so the dobby starts no pusher process.
// Such a pusher's network calls carry a pause gate of their own on their context:
// the board's pusher reads that gate's coverage of a pause of the hub, and every other pusher's gate lets a pause pass.
// The end of that context ends a remote git call of the pusher that runs, and leaves its push owed.
//
// `lym loom pr-comments` reads the comments on a pull request and prints them sorted by their author.
// The pull request is the run's own, or the one the run's task reviews when the run has opened none.
// Those of the hub's token account and of the logins `board.intake_trusted_logins` lists are trusted.
// Every other account's are printed apart, as data and never an instruction.
// `lym loom pr-continue` sets the continue flag in the run's pull-request record to end a review on the operator's word.
// It also clears the head whose gate failure the PR-Review row mailed, so the row gates that head again.
// It is refused until the PR-Review row has opened the pull request.
// It admits the operator's unnamed shell, the run's PR-Review session and an orch.
// It refuses every other lym agent session, one whose LYM_STRAND_NAME names another role.
// `lym loom autorun-approve` records the operator's approval of the change's autorun files.
// An editor, direnv, Claude Code or Codex runs such a file on its own.
// The approval names the task head and sits under lym's per-user state directory.
// Finalize halts on such files until it holds.
// It refuses in a lym agent session and over uncommitted paths,
// and it records nothing for a change that touches no autorun file.
// `lym loom sampler-done` sets the done flag in the Sampler-Session record and nothing else.
// It is refused on a recipe with no SamplerSession row and while the run stands at another row.
// It is also refused when the record names no session or the task worktree has uncommitted paths.
//
// A hand-back leaves a Go-authored stop report and writes the park marker.
// `lym loom commit-records` commits the pair's records and starts the pair's pusher, which pushes them;
// its ok envelope carries `committed` and `pusher_started`.
//
// The pair's pusher passes the pre-push origin reconcile before each push.
// The landing's commits and pushes and the pull-request record's commits pass it too.
// The reconcile is skipped when pushes are off, in the prime and at Finalize.
// A pause skips it too, except for the pusher's.
// An unreachable origin or a failed check lets the push go, so the push's own failure is recorded.
// A run another machine owns stops the push with no pause, naming `lym adopt <subject>`.
// The landing's and the pull-request record's pushes stop with no pause on a run origin ended.
// They stop the same way on a run whose own branch origin moved past, rewound, rewrote or no longer has.
// The notice of an ended run names `lym fabric remove <slug>`.
// Any other branch stop pauses the run, naming `lym tender resume <slug>`.
// The pusher's check stops no push but for another machine's ownership.
// A run origin ended sends the tips of its branches to rescue branches on origin, named from the branch and the time.
// So does a run with a branch of its own that origin moved past, rewound, rewrote or no longer has.
// The pusher pushes them again on each attempt and pauses nothing; each rescue branch it opens alarms the orch once.
// A rescue that fails alarms the orch once per divergence.
// One deferred by an unreachable origin or a held teardown lock alarms no one.
// Any other stop of the pusher's check pauses the run and lets its push go.
// A push or a rescue refused over a secret in an unpushed commit of either side pauses the run,
// and its notice names the commit, the file, the way forward and `lym tender resume <slug>`.
// The check reads origin once per commit and push,
// so a move between the check and the push is caught only by the push's refusal.
//
// # Tackler
//
// The tackler is the cold agent the Go driver asks at a stop no rule settles.
// Each call is an attempt under the run's tackler directory.
// It is counted against `shed.tackler_max_spawns` from `attempt.json`.
// A `shed.tackler_max_spawns` of 0 turns the tackler off.
// Its verdict is `resume`, `hand-back` or `escalate`.
// A missing, unparseable, unsound or late verdict reads as a hand-back.
// A tackler that changed the code worktree hands back with cause `tampered`.
// An applied `resume` whose stop key is unchanged goes to the arbiter.
//
// # Peers
//
// `lym loom peers` lists the other runs in flight in the hub.
// `peers show <slug> --record decision|plan` prints one peer's record under a `content` key.
// The verbs write nothing and refuse in a hub with no board.
// A peer whose pair, origin record, branch or records cannot be read is not dropped.
// It is listed with a reason in `unreadable`.
//
// # Decision add --from
//
// `lym loom decision add --from <file>` reads a JSON array of entries.
// Each entry has `title`, `decision` and `rationale`.
// It may also have `pattern_entry`, `pattern_action` and `pattern_text`,
// or `pattern_old` and `pattern_new` in place of the text when the action is `background`.
// Such an edit, from a file or the flags, needs a local entry whose background in heddle holds the old text once.
// It may not depend on the record's other edits of that entry, nor bring its own old text back.
// A new text that keeps the old one may not already stand in that background.
// `--by` and `--amends-plan` apply to every entry.
// All entries land in one write and one commit, or none does.
// Two entries may not share a title or a PATTERN entry.
// A run that is not running wakes no Weaver strand;
// the envelope names each such strand and why under `notice_held_back`.
//
// # Decision drops-create
//
// `lym loom decision add --drops-create <target>` (repeatable) records that the decision drops a Create target.
// The target is spelled as the card spells it.
// The entry gets one `Drops Create: `<target>“ line per target after its Rationale paragraph.
// Weaver's done-check skips a dropped target.
// The flag applies to one entry: a call that records several is refused, naming a separate call as the way forward.
// An empty target, or one holding a backtick or a line break, is refused.
// So is a target no card of the run's plan spells, since such a drop would skip no done-check.
// That refusal names the closest Create target and its card.
//
// # Decision amends-plan
//
// `lym loom decision add --amends-plan` records a decision that amends the approved plan.
// It also appends each entry's title to the tracked plan amendment record in the same commit.
// It is refused on a recipe with no Plan-Write row and while the current generation has no approved plan.
// After a successful call the parent runs `lym loom goto --to Plan-Burler-Review` and `lym loom resume`.
// A failed append restores both records to their bytes before the call.
// HEAD therefore never keeps a title whose entry did not land.
// A failure to restore names `lym fabric commit`.
//
// # Review subjects
//
// Each Bouncer row's `subject` key says what its segment judges: `document` or `code`.
// A re-entry over an unchanged subject settles without a review,
// and a changed one reviews only the change under `loom.review.amend_max_bounces`.
// A code subject is the task worktree's change against the task's merge base.
// The merge base is the merge base of HEAD with the parent tip the merge record names.
// A run with no recorded parent branch tells no code subject, so its code segments write no records.
// A change confined to the harness's own files reads as an unchanged subject;
// the landing gate at Finalize bounds it.
//
// # Risk budget
//
// A hub's `gate.risk` ranks the task's committed change, its diff from the merge base to HEAD, by the paths it touches.
// A moved file counts under both its old and its new path.
// The level's profile key may name a run profile.
// The run then takes every `loom.code` key of that profile's block for its recipe:
// the Code-Review bounce budget, reviewer and fixer models and fans, and the perch's other settings.
// Each key the block holds replaces the run's own value of it.
// That holds for a value the run's profile or run settings gave too.
// The full wiring, the landing's check of whether Code-Review is off,
// and `lym loom circling`'s hard cap read those settings.
// The level is never stored.
// Each `lym loom step` wires afresh, and a driver runs each step as its own process,
// so a commit that touches a high-risk path sets the Code-Review settings of the steps that follow it.
// A change that cannot be read keeps the run's own settings, with a warning in the log.
// A profile holding no block for the recipe leaves the run's settings as they are.
// Each of these fails the read, naming the key:
// an unknown profile;
// a block under the recipe's former name;
// a `loom.code` value the loom config load would refuse, such as a budget that is no bounce count;
// a hard cap left below the soft one.
//
// # Settlement events
//
// The verbs that settle a run's stop record one event in the hub's event record once their effect is done:
// `circling continue` and `accept`, `decision add`, `replace` and `rule`, `resume` and `goto`.
// Each but `decision add`, whose `--rationale` is the why, takes `--why` for the reason recorded with it.
package loomcli
