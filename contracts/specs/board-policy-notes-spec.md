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
  The one exception is the note a research run files with the findings of its report that ask for a decision:
  it holds all of them, is filed while the run goes, and names the run's task in `depends_on` until the report lands.
  An entry that waits on the step names its note in `depends_on`;
  until that note is filed, the entry is parked, its park reason naming the step and the entry the step waits on.
  Close the note done on the operator's word that the step is taken, or once the step shows done,
  such as an approval that now passes.
  When a decision's note closes, and what a yes becomes, is `lym board entry-types`'s.
  `lym board list --text --label user` lists what the operator can do now, and the research notes still waiting on a run.
- A note of type `chore` files a released task each period: `recur` is `daily`, `weekly` or `monthly`.
  Give the note the type label its tasks are to carry and set `recur`; the board makes it a chore by itself.
  `recur_at` sets the local time it files at: `06:00` for daily, `Monday 06:00` for weekly, `15 06:00` for monthly.
  With no `recur_at` it files at the first check of each period, read in UTC.
  Only the operator or an orch sets either, and triage and sweeps leave a chore alone.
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
