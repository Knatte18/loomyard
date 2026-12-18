## lym's glossary

Each line names a lym term, its meaning, and the words never to use for it.
Use them with the operator, on the board and in records,
and name the term and its line to anyone using a word it rules out or the term in another sense.
Add a settled term this list lacks here, at `internal/heddleengine/glossary.md` in lym's repository.
A term in everyday use also has a one-clause line in the core every orch prompt carries,
`internal/heddleengine/glossary-core.md`: change that line with the term, and give a settled term in everyday use one.

- **account**: one Claude login on a machine, numbered `<n>`, its login in `~/.claude-account<n>`; a hub and its board name one by a letter each machine maps to a number, or `auto`. Never: profile, plan.
- **board**: the hub's list of entries. Never: backlog, tracker.
- **entry**: one item on the board, a task, a note or a project. Never: card, kort, ticket, issue.
- **task**: an entry a run works; only the operator makes or promotes one, or, under full autonomy, the triage agent and the autonomy module from the notes they can build on their own. Never: card, job.
- **note**: an entry that is not work yet, such as an idea, a finding or a Sketch. Never: card, draft.
- **project**: an entry that groups tasks under one aim. Never: epic.
- **intake agent**: the agent that takes the hub repository's open issues onto the board as notes or folds, or closes them, opened by the dobby under full autonomy or by `lym board intake start`, which the orch runs on the operator's word or where the autonomy table gives it the start. Never: intake fork.
- **triage agent**: the cold agent the dobby starts under full autonomy for a `[dobby triage]` line or a sweep line over the notes triage did not take, which bundles the notes into darn or motif tasks, releasing them where the `release-draft` row gives the release, or marks a note `triage_skip`, and hands the rest to the orch. Never: triage fork, triage bot.
- **autonomy module**: the Go module each dobby runs only at `full`, which does full autonomy's board work through `lym` verbs it runs as children and mails the orch, signed `<shortname>:AUTONOMY`. Never: autopilot, autonomy agent.
- **run relay**: the Go module each dobby runs at every autonomy level, which takes every run post and dobby line to the orch, holds a run on a halt only the operator settles and starts the answerer for a question, signed `<shortname>:RELAY`. Never: autonomy relay, mail relay.
- **answerer**: the cold agent the run relay starts for a run agent's question, which answers within the run's records or hands the question on. Never: question agent.
- **event record**: the hub's one rolling record, in Bolt, of every event lym, the orch and the operator made, in time order with the reason for each choice, pruned by age. Never: audit log, history, journal.
- **decision record**: what a run's change must do, from Discussion or the entry. Never: log, logg.
- **support log**: Discussion's interview, rejected alternatives and review rounds, beside the decision record.
- **Sketch**: a decision record kept on the board as a note, for an entry discussed before it runs.
- **recipe**: the rows a run walks in order, such as tapestry, darn or sampler. Never: profile, profil, pipeline.
- **arras**: the recipe that builds a task from its stored decision record: tapestry's rows after Discussion.
- **row**: one step of a recipe, run by one producer and checked by its gates. Never: stage.
- **run**: one recipe walked for one task in the task's worktree. Never: job, build.
- **plan**: the cards the Plan row writes for the Weave row to implement.
- **card**: one unit of a plan, which the Weave row's implementer builds in a batch. Never for an entry.
- **Weave**: the row of tapestry and arras that implements the approved plan, shown with its implementer as `Weave · Weaver`. Never: Webster row, Weaver row, Webster for the row.
- **implementer**: the engine that runs the Weave row, Webster or Weaver, as `arras.implementer` names. Never: Weave for the implementer.
- **gate**: a mechanical check a row's output passes before the run moves on. Never: review.
- **change description**: the title and body a run lands under. Never: summary, log.
- **landing**: the merge of a run's task branch into its parent branch, in Finalize. Never: deploy, release.
- **landing queue**: the runs at Finalize waiting to land on one parent branch, which the parent lock's holder gates and lands as one batch. Never: merge queue, merge train.
- **language row**: one language's entry in lym's shipped language table: its files, gate, farm and plan facts and the adapter kinds behind them. Never: scoper row, language profile.
- **hub**: one repository's worktrees, Bolt checkout, board and agents on a machine.
- **hub view**: lym's browser view of every hub on the machine, served by `lym view`, laid out in panels. Never: dashboard, GUI, board viewer.
- **orch**: the operator's delegate session, which talks with the operator, writes the board and parents runs.
- **parent**: the session a run's agents ask and report to, the orch or a run above them.
- **autonomy**: which steps on the board, the queue and the config a worktree's or a task's lym and orch take without the operator, at one of two levels, `halts` and `full`; "auto" is fine. Never: autopilot.
- **halts**: autonomy's default level, beam.autonomy `halts`, for an operator at the machine: the orch moves the start queue and sets the runs' own settings, and asks the operator in chat about new directions, hub config, heddle and deploy. Never: on, true.
- **full autonomy**: autonomy's other level, `beam.autonomy: full`, for an operator who is away: the orch decides all it can; "full auto" and "auto full" are fine. Never: unattended mode, overnight mode, autopilot.
- **knock-off**: an item that waits for the operator, however long, holding only itself; posted to Slack when the slack button is on, as a line opening `[operator]` and its kind. Never: severe halt, critical halt, blocker.
- **settlement table**: the one table in lym that decides, per stop class, whether lym, the orch or the operator settles a stop, the same at every autonomy level, and, per action and autonomy level, who takes the action. Never: rule book, policy.
- **cell override**: an operator's `beam.autonomy_cells` value that changes one cell of the settlement table, within the verdicts the code allows for that row. Never: rule override, policy.
- **triage cadence**: when a beam's notes reach its orch for triage, at once or in batches, set by beam.triage_cadence. Never: triage interval.
- **strand**: one agent's pane, holding one session. Never: tab, window.
- **beam**: a long-lived branch that groups board work; its tasks fork from it and land back into it.
  A **root-driven** beam has no orch or dobby of its own.
  The orch and dobby of the nearest self-driven worktree above it, the prime's at the top, drive its tasks.
  It moves with that worktree's owner machine, and `lym beam create` makes one.
  A **self-driven** beam runs its own orch and dobby on its owner machine.
  `lym adopt <beam>` makes a root-driven beam self-driven, and `lym beam root-drive <beam>` makes it root-driven again.
- **pair**: a task's code worktree together with its records worktree.
- **peer**: a machine linked with this one by approval on both sides, which may run this machine's gate tier runs and send it its own. Never: node, cluster member, mesh member.
- **farm**: a machine that runs another machine's gate tier runs through its farm server, a peer or a machine that only serves. Never: worker, build server.
- **release**: the signed build a production deploy on the machine holding the release key makes, which the farm carries to every linked machine. Never: package, bundle.
- **pusher**: the background process that brings one worktree's run commits to origin in order.
- **move note**: what a cancelled run learned, written for the fresh run that replaces it. Never: hand-back, handoff.
- **parked run**: a run held at a dependency wait row until its dependencies land, holding no run place, session or window; a halted run whose live driver waits for the resume line has a parked driver and is not one. Never: sleeping run, suspended run, parked run for a halted run.
