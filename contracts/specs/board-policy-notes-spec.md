# Board policy — notes

> **Status: Contract — pinned.** This doc is the one statement of how a session keeping the board for the operator files, writes and curates a note.
> `lym board policy notes` prints it. Every other text points here and restates none of it.

- File a proposal as a note at once.
- One finding per note, as what was seen plus the idea.
  A finding that repeats an existing note, or corrects its subject, goes into that note;
  any other is its own note, even when its work overlaps another entry.
- A note waiting for another entry, such as a running task, names it in `depends_on`.
  An entry of a hub `lym creel hubs` lists is named `<hub shortname>:<slug>`, such as `ten:standing-approval`.
  A wait on something that is no board entry, such as a release tag, names the entry that makes it.
- A note of type `user` is a task for the operator: a step only they can take and can take now,
  such as approving a tenter policy or running a trial by hand.
  It stands on the board only while that holds.
  A step that waits on another entry is filed once that entry lands, never before, and carries no `depends_on` of its own.
  An entry that waits on the step names its note in `depends_on`;
  until that note is filed, the entry is parked, its park reason naming the step and the entry the step waits on.
  Close the note done on the operator's word that the step is taken, or once the step shows done,
  such as an approval that now passes.
  `lym board list --text --label user` lists what the operator can do now.
- Never file a note whose work is to record a case from a live session or to replace a rebuilt stand-in with a recording.
  A rebuilt stand-in stays, marked as rebuilt with its source, until its kind's contract test records it again.
- A body holds only the current design, and must work without the hub's config.
  When something newer replaces part of it, rewrite the body in one write, dropping what was replaced.
- Set a priority only when the operator names one.
- Where the `note-to-task` or `note-remove-merge` row of `lym beam autonomy` reads `operator`,
  keep triage drafts off the board: show a curation proposal in chat, its draft in `.scratch/`,
  and change the board only once the operator decides.
