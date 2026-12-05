## lym's glossary

Each line names a lym term, its meaning, and the words never to use for it.
A term in everyday use also has a one-clause line in the core glossary every orch prompt carries,
in lym's repository at `internal/heddleengine/glossary-core.md`.
A change to a term that has a core line changes that line too, and a settled term in everyday use also gets a core line.
Use these terms with the operator, on the board and in records.
When someone uses a word a line rules out, or a term in another sense than its line gives, name the term and its line.
A term settled that this list lacks is added here, in lym's repository at `internal/heddleengine/glossary.md`.

- **account**: one Claude login on a machine, its number `<n>`, the login in `~/.claude-account<n>`; a hub and its board name one by a letter that each machine maps to a number, or `auto`. Never: profile, plan.
- **board**: the hub's list of entries. Never: backlog, tracker.
- **entry**: one item on the board, a task, a note or a project. Never: card, kort, ticket, issue.
- **task**: an entry a run works; only the operator makes or promotes one, or the orch under full autonomy from the notes it can build on its own. Never: card, job.
- **note**: an entry that is not work yet, such as an idea, a finding or a Sketch. Never: card, draft.
- **project**: an entry that groups tasks under one aim. Never: epic.
- **intake agent**: the agent the dobby under full autonomy, or `lym board intake start` on the operator's word, opens to take the hub repository's open issues onto the board as notes or folds, or close them. Never: intake fork.
- **triage agent**: the cold agent the dobby starts under full autonomy for a `[dobby triage]` line, which bundles the line's notes into draft darn tasks, or marks a note `triage_skip`, and hands the rest to the orch. Never: triage fork, triage bot.
- **event record**: the hub's one rolling record, in Bolt, of every event lym, the orch and the operator made, in time order with the reason for each choice, pruned by age. Never: audit log, history, journal.
- **decision record**: what a run's change must do, from Discussion or the entry. Never: log, logg.
- **support log**: Discussion's interview, rejected alternatives and review rounds, beside the decision record.
- **Sketch**: a decision record kept on the board as a note, for an entry discussed before it runs.
- **recipe**: the rows a run walks in order, such as tapestry, darn or sampler. Never: profile, profil, pipeline.
- **jacquard**: the recipe that builds a task from its stored decision record: tapestry's rows after Discussion.
- **row**: one step of a recipe, run by one producer and checked by its gates. Never: stage.
- **run**: one recipe walked for one task in the task's worktree. Never: job, build.
- **plan**: the cards the Plan row writes for the Weave row to implement.
- **card**: one unit of a plan, which the Weave row's implementer builds in a batch. Never for an entry.
- **Weave**: the row of tapestry and jacquard that implements the approved plan; its implementer, Webster or Weaver, shows beside it, as `Weave · Weaver`. Never: Webster row, Weaver row, Webster for the row.
- **implementer**: the engine that runs the Weave row, Webster or Weaver, as `jacquard.implementer` names. Never: Weave for the implementer.
- **gate**: a mechanical check a row's output passes before the run moves on. Never: review.
- **change description**: the title and body a run lands under. Never: summary, log.
- **landing**: the merge of a run's task branch into its parent branch, in Finalize. Never: deploy, release.
- **landing queue**: the runs at Finalize waiting to land on one parent branch, which the parent lock's holder gates and lands together as one batch. Never: merge queue, merge train.
- **language row**: one language's entry in lym's shipped language table, its files, gate, farm and plan facts and the adapter kinds behind them. Never: scoper row, language profile.
- **hub**: one repository's worktrees, Bolt checkout, board and agents on a machine.
- **area**: a hub's closed area: one Landlock domain around its tmux server and every process under it, its supervisor outside. Never: jail, container.
- **orch**: the operator's delegate session, which talks with the operator, writes the board and parents runs.
- **parent**: the session a run's agents ask and report to, the orch or a run above them.
- **autonomy**: how far a worktree's or a task's orch settles halts and run-level calls without the operator, at one of three levels, `off`, `halts` and `full`; "auto" is fine for it. Never: autopilot.
- **halts**: autonomy's middle level, beam.autonomy `halts`, in which the orch settles every halt and run-level call and the operator still makes and releases tasks from notes, bar a motif run's Sketch. Never: on, true.
- **full autonomy**: autonomy's highest level, `beam.autonomy: full`, above `off` and `halts`, in which the orch never asks the operator and only a knock-off reaches them, on Slack; "full auto" and "auto full" are fine for it. Never: unattended mode, overnight mode, autopilot.
- **knock-off**: a stop that waits for the operator, posted to Slack when the slack button is on; under autonomy, a halt in one of autonomy's closed classes, which the settlement table or the orch classifies. Never: severe halt, critical halt, blocker.
- **settlement table**: the one table in lym that decides, per stop class or action and autonomy level, whether lym, the orch or the operator settles the stop or takes the action. Never: rule book, policy.
- **triage cadence**: when a beam's notes reach its orch for triage, at once or in batches, set by beam.triage_cadence. Never: triage interval.
- **strand**: one agent's pane, holding one session. Never: tab, window.
- **beam**: a long-lived branch that groups board work; its tasks fork from it and land back into it.
- **pair**: a task's code worktree together with its records worktree.
- **farm**: a machine outside the hub that runs the hub's gate tier runs, through a farm server paired with the hub. Never: worker, build server.
- **pusher**: the background process that brings one worktree's run commits to origin in order.
- **move note**: what a cancelled run learned, written for the fresh run that replaces it. Never: hand-back, handoff.
- **parked run**: a run held at a dependency wait row until its dependencies land, holding no run place, session or window; a halted run whose live driver waits for the resume line has a parked driver and is not a parked run. Never: sleeping run, suspended run, parked run for a halted run.
