# Board policy — notes

> **Status: Contract — pinned.** This doc is the one statement of how a session keeping the board for the operator files, writes and curates a note, and of what the labels, waits and body of any entry hold.
> `lym board policy notes` prints it. Every other text points here and restates none of it.

- File a proposal as a note at once.
- One finding per note, as what was seen plus the idea.
  A finding that repeats an existing note, or corrects its subject, goes into that note;
  any other is its own note, even when its work overlaps another entry.
- Beside its type label, an entry carries the label of each module its work touches;
  one that spans the whole tool takes the modules its work would change first.
- An entry waiting for another, a note as well as a task, names it in `depends_on` and never in its brief or body,
  since a wait written as prose goes stale once the other entry lands.
  An entry of a hub `lym creel hubs` lists is named `<hub shortname>:<slug>`, such as `ten:standing-approval`.
  A wait on something that is no board entry, such as a release tag, names the entry that makes it.
- A note of type `user` is a task for the operator: a step only they can take and can take now,
  such as joining a machine as a peer or running a trial by hand, or a decision that waits for their word.
  It stands on the board only while that holds.
  A step that waits on another entry is filed once that entry lands, never before, and carries no `depends_on` of its own.
  The one exception is the follow-up note of a study, which waits on the study's task in `depends_on` until it lands.
  lym files it when a task under the `research` label is released,
  or takes the open `user` note that already waits on the task, so file none yourself.
  The study's run writes into it, and cannot land before it has.
  The run reads the note first with `lym board get`:
  when its entry has no `followup_stub`, it keeps what is still open in it and adds its own result.
  The body names where the result stands, such as the report's path,
  and each finding that asks for a decision, with the advice;
  when no finding asks for one, it says so and gives the conclusion in a few plain lines.
  It says how the note is settled, as `lym board entry-types` says for a note of its type.
  Under a project with an approved goal, the run sets `goal_need` in the same write:
  `needed` when the goal is not reached without a decision the note asks for,
  and otherwise `can_wait`, leaving a `needed` mark the note holds for a decision still open.
  The run never closes, reopens or removes the note: close it on the operator's word.
  For a measurement you need only for your own work, set `followup_off` to `true` on the entry before its release.
  A study under profile `groundwork`, a task that reviews a branch and an evaluation of a goal get no such note.
  An entry that waits on the step names its note in `depends_on`;
  until that note is filed, the entry is parked, its park reason naming the step and the entry the step waits on.
  Close the note done on the operator's word that the step is taken, or once the step shows done,
  such as an approval that now passes.
  When a decision's note closes, and what a yes becomes, is `lym board entry-types`'s.
  `lym board list --text --label user` lists what the operator can do now, and the research notes still waiting on a run.
- A note of type `chore` files a released task, or mails a reminder, each time it is due:
  `recur` is `daily`, `weekly`, `monthly`, or an interval such as `30m`, `2h` or `36h`.
  Give the note the type label its tasks are to carry and set `recur`; the board makes it a chore by itself.
  `recur_at` sets the local time a period acts at: `06:00` for daily, `Monday 06:00` for weekly, `15 06:00` for monthly.
  With no `recur_at` it acts at the first check of each period, read in UTC.
  An interval takes no `recur_at`: it acts at the first check, then each time the interval has passed since the last time,
  once however long the machine slept, and files no new task while the last one it filed is open.
  `recur_kind` is `task`, the default, or `mail`, which sends the note's title and body as mail and files no task.
  A mail chore goes to the orch of the note's worktree, or to the strand of this hub that `recur_to` names in full.
  The note's worktree, for a note under a root-driven beam, is the one that drives the beam.
  It sends no second mail while that receiver has not read the last one, and starts no agent that is not live:
  the orch gets a line, and the mail goes once the receiver is live.
  Only the operator or an orch sets any of these, and triage and sweeps leave a chore alone.
  End a chore by closing it done, or by clearing `recur`, which makes it a note of its former type again.
- Never file a note whose work is to record a case from a live session or to replace a rebuilt stand-in with a recording.
  A rebuilt stand-in stays, marked as rebuilt with its source, until its kind's contract test records it again.
- A body holds only the current design, and must work without the hub's config.
  When something newer replaces part of it, rewrite the body in one write, dropping what was replaced.
  It renders as markdown, where a single newline is a soft break, so lay it out with headings and lists.
- Set a priority only when the operator names one.
- Where the `note-to-task` or `note-remove-merge` row of `lym beam autonomy` reads `operator`,
  keep triage drafts off the board: show a curation proposal in chat, its draft in `.scratch/`,
  and change the board only once the operator decides.
