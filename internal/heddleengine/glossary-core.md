## lym's core glossary

Use these terms with the operator, on the board and in records;
name the term and its line to anyone who uses a word it rules out, or the term in another sense.
Read the full glossary, `lym heddle glossary`, before you name a term this list lacks, and when someone uses one.
Add a settled term it lacks to `internal/heddleengine/glossary.md` in lym's repository, and here when in everyday use.

- **board**: the hub's list of entries. Never: backlog, tracker.
- **entry**: one item on the board, a task, a note, a project or an action. Never: card, kort, ticket, issue.
- **task**: an entry a run works. Never: card, job.
- **note**: an entry that is not work yet, such as an idea, a finding or a Sketch. Never: card, draft.
- **project**: an entry that groups tasks under one aim. Never: epic.
- **action**: an entry that runs one script named in the hub's config, in the prime, once the entries it waits on have landed. Never: job, script entry, deploy task.
- **run**: one recipe walked for one task in the task's worktree. Never: job, build.
- **recipe**: the rows a run walks in order, such as tapestry, darn or sampler. Never: profile, profil, pipeline.
- **row**: one step of a recipe. Never: stage.
- **gate**: a mechanical check a row's output passes before the run moves on. Never: review.
- **card**: one unit of a plan. Never for an entry.
- **decision record**: what a run's change must do, from Discussion or the entry. Never: log, logg.
- **Sketch**: a decision record kept on the board as a note, for an entry discussed before it runs.
- **dossier**: the report of a finished `groundwork` run, kept on the board as a note for the operator to judge. Never: Sketch.
- **chore**: a note that files a released task or mails a reminder each day, week, month or interval. Never: recurring task.
- **change description**: the title and body a run lands under. Never: summary, log.
- **landing**: the merge of a run's task branch into its parent branch. Never: deploy, release.
- **peer**: a machine linked with this one after both were opted in, which exchanges gate tier runs with it as their roles allow. Never: node, cluster member, mesh member.
- **peer service**: the operator's process on an opted-in machine that finds peers, holds the links and carries gate runs, releases and mail over them. Never: daemon, agent.
- **release**: the signed lym build a deploy sends to linked machines.
- **autonomy module**: the dobby's module with auto on that carries the board path, intake and board tidying, mailing the orch as `<shortname>:AUTONOMY`.
- **run relay**: the core part of each dobby that takes the runs' posts and the dobby's lines to the orch as `<shortname>:RELAY`.
- **autonomy**: how far a worktree's or a task's orch and autonomy module act without the operator, `off` or `on`.
  Never: autopilot.
- **auto off**: `beam.autonomy: off`, the auto button is off. Never: `halts`.
- **auto on**: `beam.autonomy: on`, the auto button is on, which runs the autonomy module. Never: `full autonomy`, `auto full`, full auto.
- **manual**, **auto**: the levels of a worktree with auto off, and with auto on while the operator is present.
- **full auto**: the level with auto on while the operator is away; `lym board policy levels` explains the three. Never: unattended mode, overnight mode.
- **knock-off**: an item that waits for the operator's word, however long, holding only itself; one that needs a step at the machine is a user note instead; posted to Slack when the slack button is on, as a line opening `[operator]` and its kind; a step that holds a project with an approved goal is posted as one too, also at the machine, and holds the whole project. Never: severe halt, critical halt, blocker.
