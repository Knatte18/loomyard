## lym's glossary

Each line names a lym term, its meaning, and the words never to use for it.
Use them with the operator, on the board and in records,
and name the term and its line to anyone using a word it rules out or the term in another sense.
Add a settled term this list lacks here, at `internal/heddleengine/glossary.md` in lym's repository.
A term in everyday use also has a one-clause line in the core every orch prompt carries,
`internal/heddleengine/glossary-core.md`: change that line with the term, and give a settled term in everyday use one.

- **account**: one Claude login on a machine, numbered `<n>`, its login in `~/.claude-account<n>`; a hub and its board name one by a letter each machine maps to a number, or `auto`. Never: profile, plan.
- **board**: the hub's list of entries. Never: backlog, tracker.
- **entry**: one item on the board, a task, a note, a project or an action. Never: card, kort, ticket, issue.
- **task**: an entry a run works; only the operator makes or promotes one, or, with auto on, the triage agent the autonomy module starts, from the notes it can build on its own. Never: card, job.
- **note**: an entry that is not work yet, such as an idea, a finding or a Sketch. Never: card, draft.
- **project**: an entry that groups tasks under one aim. Never: epic.
- **action**: an entry that runs one script named in the hub's config, in the prime, once the entries it waits on have landed; it has no run and lands no code. Never: job, script entry, deploy task.
- **intake agent**: the agent that takes the hub repository's open issues onto the board as notes or folds, or closes them, started by the autonomy module's timer with auto on or by `lym board intake start`, which the orch runs on the operator's word or where the autonomy table gives it the start. Never: intake fork.
- **triage agent**: the cold agent the autonomy module starts with auto on for a `[dobby triage]` line or a sweep line over the notes triage did not take, which bundles the notes into darn or motif tasks, releasing them where the `release-draft` row gives the release, or marks a note `triage_skip`, and hands the rest to the orch. Never: triage fork, triage bot.
- **autonomy module**: the Go module the dobby runs with auto on, which carries the board path from note to released task, intake and board tidying through `lym` verbs and mails the orch, signed `<shortname>:AUTONOMY`. Never: autopilot, autonomy agent.
- **run relay**: the core part of each dobby that takes a run's posts and the dobby's lines for the orch, starts an answerer for a question, holds a run on a `settle: operator` halt, files a user note for an operator-only step and mails the orch, signed `<shortname>:RELAY`. Never: relay alone, which is a machine between two of its peers; router; autonomy module.
- **answerer**: the cold agent the run relay starts for a run agent's question, which answers within the run's records or hands the question on. Never: question agent.
- **event record**: the hub's one rolling record, in Bolt, of every event lym, the orch and the operator made, in time order with the reason for each choice, pruned by age. Never: audit log, history, journal.
- **decision record**: what a run's change must do, from Discussion or the entry. Never: log, logg.
- **support log**: Discussion's interview, rejected alternatives and review rounds, beside the decision record.
- **Sketch**: a decision record kept on the board as a note, for an entry discussed before it runs.
- **dossier**: the report of a finished `groundwork` run, kept on the board as a note until the operator has judged whether to build what it studied; its report is kept while an entry that came from it is on the board. Never: Sketch, report for the note.
- **chore**: a note that files a released task, or mails its text as a reminder, each day, week, month or interval its `recur` names, at the time its `recur_at` names if it has one; it never runs itself. Never: recurring task, cron job.
- **recipe**: the rows a run walks in order, such as tapestry, darn or sampler. Never: profile, profil, pipeline.
- **arras**: the recipe that builds a task from its stored decision record: tapestry's rows after Discussion.
- **row**: one step of a recipe, run by one producer and checked by its gates. Never: stage.
- **run**: one recipe walked for one task in the task's worktree. Never: job, build.
- **plan**: the cards the Plan row writes for the Weave row to implement.
- **card**: one unit of a plan, which the Weave row's implementer builds in a batch. Never for an entry.
- **Weave**: the row of tapestry and arras that implements the approved plan, shown with its implementer as `Weave · Weaver`. Never: Weaver row, Weaver for the row.
- **implementer**: the engine that runs the Weave row, which is Weaver. Never: Weave for the implementer.
- **gate**: a mechanical check a row's output passes before the run moves on. Never: review.
- **change description**: the title and body a run lands under. Never: summary, log.
- **landing**: the merge of a run's task branch into its parent branch, in Finalize. Never: deploy, release.
- **landing queue**: the runs at Finalize waiting to land on one parent branch, which the parent lock's holder gates and lands as one batch. Never: merge queue, merge train.
- **language row**: one language's entry in lym's shipped language table: its files, gate, farm and plan facts and the adapter kinds behind them. Never: scoper row, language profile.
- **hub**: one repository's worktrees, Bolt checkout, board and agents on a machine.
- **hub view**: lym's browser view of every hub on the machine, served by `lym view`, laid out in panels. Never: dashboard, GUI, board viewer.
- **orch**: the operator's delegate session, which talks with the operator, writes the board and parents runs.
- **handoff**: the file the orch writes when its context is about to be cleared or compacted, and reads again right after: its work half done, the agreed next step and the questions waiting on the operator. Never: orch note.
- **parent**: the session a run's agents ask and report to, the orch or a run above them.
- **autonomy**: how far a worktree's or a task's orch and autonomy module act without the operator, at one of two levels, `off` and `on`; "auto" is fine. Never: autopilot.
- **auto off**: autonomy's default level `beam.autonomy: off`, the auto button is off: the orch settles the stops of the runs it parents, bar giving a run up or taking one over, and the board's steps wait for the operator. Never: `halts`.
- **auto on**: autonomy's level `beam.autonomy: on`, the auto button is on, which runs the autonomy module in the dobby. Never: `full autonomy`, `auto full`, full auto.
- **level**: who drives a worktree with an orch, one of manual, auto and full auto, which follow from its auto and its away; `lym board policy levels` explains them. An autonomy level, off or on, is its auto alone. Never: mode.
- **manual**: the level with auto off, away or not: the operator chooses. Never: manual mode.
- **auto**: the level with auto on while the operator is present: the orch asks nothing about what its table gives it.
- **full auto**: the level with auto on while the operator is away: the orch follows its table as at auto. Never: `full autonomy`, `auto full`, unattended mode, overnight mode, autopilot.
- **knock-off**: an item that waits for the operator's word, however long, holding only itself; one that needs a step at the machine is a user note instead; posted to Slack when the slack button is on, as a line opening `[operator]` and its kind; a step that holds a project with an approved goal is posted as one too, also at the machine, and holds the whole project. Never: severe halt, critical halt, blocker.
- **settlement table**: the one table in lym that decides, per step and autonomy level, whether the operator, the orch or the autonomy module takes it. Never: rule book, policy.
- **cell override**: an operator's `beam.autonomy_cells` value that changes one cell of the settlement table, within the verdicts the code allows for that row. Never: rule override, policy.
- **triage cadence**: when a beam's notes reach its orch for triage, at once or in batches, set by beam.triage_cadence. Never: triage interval.
- **strand**: one agent's pane, holding one session. Never: tab, window.
- **beam**: a long-lived branch that groups board work; its tasks fork from it and land back into it.
  A **root-driven** beam has no orch or dobby of its own.
  The orch and dobby of the nearest self-driven worktree above it, the prime's at the top, drive its tasks.
  It moves with that worktree's owner machine, and `lym beam create` makes one.
  A **self-driven** beam runs its own orch and dobby on its owner machine.
  `lym beam start-goal` makes one of a project whose goal is approved.
  `lym adopt <beam>` makes a root-driven beam self-driven, and `lym beam root-drive <beam>` makes it root-driven again.
- **evaluation**: the run lym files to try the result against each check of a project's approved goal. Never: judging, acceptance test.
- **network module**: the Go module in lym's repository, `lymnet`, that holds lym's machine-to-machine code, with the farm as one consumer. Never: farm module, net package.
- **pair**: a task's code worktree together with its records worktree.
- **peer**: a machine linked with this one after both were opted in, which exchanges gate tier runs with it as their roles allow. Never: node, cluster member, mesh member.
- **opt-in**: the operator's `lym peer join` on a machine, which lets it be found and link with peers. Never: approval, pairing.
- **role**: what an opted-in machine does for its peers: sends, farms, relays, any of them or none, and for whom it farms. Never: mode.
- **relay**: an opted-in machine that carries encrypted traffic between two of its peers that cannot reach each other. Distinct from the run relay. Never: proxy, gateway.
- **peer service**: the operator's process on an opted-in machine that finds peers, holds the links and carries gate runs, releases and mail over them. Never: daemon, agent.
- **farm**: a machine that runs another machine's gate tier runs through its farm server, a peer or a machine that only serves. Never: worker, build server.
- **release**: the signed build a production deploy on the machine holding the release key makes, which the farm carries to every linked machine. Never: package, bundle.
- **pusher**: the background process that brings one worktree's run commits to origin in order.
- **move note**: what a cancelled run learned, written for the fresh run that replaces it. Never: hand-back, handoff.
- **parked run**: a run held at a dependency wait row until its dependencies land, holding no run place, session or window. Never: sleeping run, suspended run, parked run for a halted run.
