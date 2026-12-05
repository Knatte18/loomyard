## lym's core glossary

Each line names a lym term in everyday use, its meaning, and the words never to use for it.
Use these terms with the operator, on the board and in records.
When someone uses a word a line rules out, or a term in another sense than its line gives, name the term and its line.
The full glossary holds every lym term and its full meaning; `lym heddle glossary` prints it.
Read it before you name a term this list lacks, and when someone uses one.
A term settled that the full glossary lacks is added to it, in lym's repository at `internal/heddleengine/glossary.md`,
and to this list too when it is in everyday use.

- **board**: the hub's list of entries. Never: backlog, tracker.
- **entry**: one item on the board, a task, a note or a project. Never: card, kort, ticket, issue.
- **task**: an entry a run works. Never: card, job.
- **note**: an entry that is not work yet, such as an idea, a finding or a Sketch. Never: card, draft.
- **project**: an entry that groups tasks under one aim. Never: epic.
- **run**: one recipe walked for one task in the task's worktree. Never: job, build.
- **recipe**: the rows a run walks in order, such as tapestry, darn or sampler. Never: profile, profil, pipeline.
- **row**: one step of a recipe. Never: stage.
- **gate**: a mechanical check a row's output passes before the run moves on. Never: review.
- **card**: one unit of a plan. Never for an entry.
- **decision record**: what a run's change must do, from Discussion or the entry. Never: log, logg.
- **Sketch**: a decision record kept on the board as a note, for an entry discussed before it runs.
- **change description**: the title and body a run lands under. Never: summary, log.
- **landing**: the merge of a run's task branch into its parent branch. Never: deploy, release.
- **autonomy**: how far the orch settles halts and run-level calls without the operator, `off`, `halts` or `full`.
  Never: autopilot; for `full`, never unattended mode or overnight mode.
- **knock-off**: a stop that waits for the operator. Never: severe halt, critical halt, blocker.
