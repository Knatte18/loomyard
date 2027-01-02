// Package boardcli is the `lym board` command: the task-tracker board's verbs over one `board.json` store.
// Entries carry a kind and labels.
//
// Every verb prints JSON, one object per line, errors included, except `entry-types`, `policy` and `intake rules`,
// which print markdown, and `raddle`, `dossier`, `get --body` and `get --record`, which print a stored text verbatim.
// `list` and `find` take `--text` for a compact listing instead.
//
// `open` opens the Board layout of the hub view in the default browser, and starts the hub view server when none runs.
//
// Configuration is read from the Bolt checkout's `_lym/config/board.yaml`.
// The hidden `--board-path` flag sets the data dir itself and skips the configuration.
// Each verb names its calling strand from the `LYM_STRAND_NAME` environment variable.
//
// A payload command's `Use` line names its keys.
// The verbs that address an entry take exactly one of `slug`, a numeric `id` or a `handle` such as `B4`.
// A bare argument that is a handle reads as `{"handle":…}`, and any other bare slug as `{"slug":…}`.
// A slug such as `404-x` reads so too, though no new entry takes it.
//
// Only lym sets `front`, `on_land` and `discussed`, so `upsert` takes them only as the entry's stored values.
// They mark a front task, its land action and an approved Discussion.
// Only `lym beam` sets `beam`, a project's beam flag.
// `upsert` takes `owner_machine` from the effective owner alone, and `lym adopt` moves it.
// `upsert` takes `parked`, the operator's reason for a park, from the operator or an orch strand alone.
// `list` carries the park each entry stands under as `parked` and the entry carrying it as `parked_by`;
// `--text` shows both.
// `upsert` takes `triage_skip` on a note, the reason the triage with auto on leaves it out, from any session.
// `list` carries it too.
// `upsert` takes `motif_reason`, why a bug or enhancement task runs the motif recipe; a run's agent may not set it.
//
// `upsert` takes `recur` on a note: `daily`, `weekly`, `monthly` or an interval such as `2h`.
// The note is then a chore, and its type label goes to its tasks.
// A write that sets an interval shorter than the gap between two of the dobby's checks says so in its `notice`.
// `recur_at` beside a period is the local day and clock time it acts at: `06:00`, `Monday 06:00` or `15 06:00`.
// `recur_kind` is `task`, the default, or `mail`, which sends the note as mail and files no task.
// `recur_to` is the strand of this hub that mail goes to, the orch that serves the note when it is not set.
// Only the operator or an orch strand sets or changes any of them, or reopens a done note that has them;
// any session clears `recur`, which clears them all.
// `upsert` takes `script` on an action: the name of the configured script it runs.
// `upsert` takes `origin_branch`, a string, and `review_pull_request`, an integer: what a sampler task reviews;
// `lym review` files a task with them.
// `list` carries `recur`, `recur_text`, `chore` and `script`.
// `--text` shows the last three, the chores in a group of their own after every other entry.
// `recur_text` is what a chore does and when, and `chore` the slug of the chore that filed a task.
// `get` carries a chore's `recur_text` too, and as `recur_next` when it next files a task or sends its mail.
//
// `upsert` takes `budget` on a project, the limits its goal is worked under, and `evaluation` on a task.
// `goal` prints the goal and checks a project's body states, what is used of the budget and what is accepted.
// `approve-goal` records the operator's approval, and with `--withdraw` takes it back; it refuses every lym session.
// `upsert` also takes `end_pull_request` on a project:
// whether its beam lands through a pull request the operator approves.
// Once the goal is approved, only the operator changes it, its checks, its budget or its `end_pull_request`.
// `accept-check` records a should accepted as good enough, from the operator or an orch strand alone.
// `answer-goal` records an evaluation's answer to each check, from the run of that evaluation alone.
// `goal` also prints what the answers settle, the polish round and the notes that can wait.
// `list` carries where a goal project's goal stands as `goal_mark`, and `--text` shows it.
// `upsert` takes `goal_need` on a note, `needed` or `can_wait`, and `list --text` shows it.
//
// The release of a task under the `research` label files its follow-up note, a `user` note its run then writes.
// `upsert` takes `followup_off` on the task, or on the note it is made of: `true` before the release files none.
// `get` carries the note's slug as `followup`, and `followup_written` once the run has written it.
//
// A payload's `run_settings` is checked before the store is written.
// `profile` names a run profile in the hub's `profiles.yaml`, and `""` clears it.
// A write onto the profile `lean` gives `lean_quotes` too, a list of `{"where":…,"what":…}` quoted from the body.
// `account` is `auto` or a hub letter, stored as text, and `""` clears it.
// An older build's `default`, and its account number from 1 to 26 as text or a JSON number, still pass.
// A plain project's `run_settings` hold only the `beam` module's per-task keys other than `account`.
// A session whose `LYM_STRAND_NAME` carries a slug cannot change `run_settings`, `profile` or `account`;
// the exception is a beam's orch, on an entry that belongs to its beam both as stored and after the write.
// A run session of a hub that lists this board's hub in `creel.sandbox_hubs` may change `profile` alone,
// to a profile none of whose blocks sets `beam.autonomy`.
// The triage agent's session may set the profile of a task it makes.
//
// An entry whose status has the run-status form is held by a run.
// Do not change a held entry's scope, since its run holds it, through `upsert`, `upsert-batch`, `remove`, `merge`,
// `set-deps`, `promote` or `intake import` with `into`.
// `rename` refuses to rename a held entry.
// `set-status` and `prune` never change scope.
// A run agent's session does not create or promote tasks through `upsert`, `upsert-batch`, `merge` or `promote`,
// except the triage agent's, and one of another hub that lists this board's hub in `creel.sandbox_hubs`.
// With the same exceptions, it takes no task out of draft and changes no run status but to done.
// Nor does it give a done task or project another status or kind.
// That holds for `set-status` too.
// A note it adds through `upsert`, `upsert-batch` or `merge` with no `project` key goes into the project of its run,
// and the `notice` names that project and how to choose another.
// The guards stop a mistaken write, not a determined one.
//
// Only the intake verbs need the hub's GitHub repository; every other verb works offline.
// `intake import` prints the slug of the entry it wrote, which for a fold is the entry folded into.
// It adds `empty_body` for an issue whose body is blank, and `local_paths` for one that names files under `.lym/`;
// the entry's body carries an import note for each.
// An outsider is any account other than the hub's token account and the logins `board.intake_trusted_logins` lists.
// An outsider's issue waits until the payload's `vetted_comments` gives the number of comments the operator read.
// Only the operator or an orch's session gives it.
// A comment added after the vetting needs vetting again.
// So does an edit of the title, the body or a comment since the operator can have read them.
// That time is when the issue was first named as waiting.
// After an import refused for an edit, the operator's own import counts from that refusal,
// and an agent session's does so only when its payload's `reread_since` gives the refusal's time.
// An edit made after the naming but before the reading is refused too.
// The times are GitHub's and lie in the prime, and with no time recorded every edit is refused.
//
// `intake start` starts the intake agent over every open issue that no entry records.
// It never starts while another machine owns the prime, or while an intake strand is live.
// Its payload may list issues to leave out; it prints each left-out issue that is open, marked untrusted where it is.
// With more untrusted open issues than the flood threshold, left-out ones included, it starts no agent at all:
// it prints `flood` with the first few of the untrusted ones and a summary of them all.
//
// `triage start` starts the triage agent over the notes of one triage line, in the prime or a beam.
// It leaves out, and names, the notes the triage agent may not take.
// `release-offers` prints, and writes nothing, the draft releases the worktree's autonomy module offers the orch.
//
// `list --text` shows, on each row of an entry that waits on an unmet dependency, `after` and the names it waits on:
// a slug of this board, or another hub's entry as its hub's shortname and slug, such as `ten:standing-approval`.
// It shows the entry's project after the labels, as `project <slug>`, then its lane as `lane <lane>`,
// then the account a running task runs on, as `account <letter> [<number>]`.
// The number comes from the task's worktree row on this machine, and the letter is the hub's letter for that number now.
// With no such letter the cell reads `account [<number>]`.
// A task with no row on this machine, and an entry that is no task, show no account.
// A failed read shows `account not read`.
// `find --text` and a run under `--board-path` show no account column.
//
// Without `--label` or `--project`, `list --text` shows the root project, the prime, as a P0 row with slug `root`.
// The row stands before the first project, note or done entry, and last under `--sort`.
// The JSON `tasks` array holds no root row.
// `get` on a project carries its `members`, open apart from done.
// `list --project <slug>` keeps only that project's members;
// `root` names the entries under no project, and those whose project names no project on the board.
// Do not remove a project while a member that is not done names it.
//
// `get` and `list` carry an entry's `parent_beam`, `root` when the prime is the parent.
// `list` names the machine that owns the hub's prime as `prime_owner`.
// `list` carries each released task's place in its parent's release queue as `queue`,
// and `queue` moves a task in it.
// The release queue is the order in which its parent starts tasks.
//
// `upsert --body-file <path>` reads `body` from a file, or from stdin when the path is `-`.
// `upsert --record-file <path>` also replaces an existing entry's stored decision record, in the same two ways.
// A file that fails the record checks writes nothing.
//
// `get --body` writes the entry's body alone, and `get --record` its stored decision record alone, both verbatim.
// Keys in `board.json` that this build does not know are kept,
// and `get`, `list-full` and the task envelopes of `upsert`, `promote` and `merge` print them.
//
// `raddle <slug>` prints, verbatim and with no envelope, the approved raddle proposal the raddle store holds for the slug.
// It only reads, and works after a landing has pruned the Sketch.
// `prune` removes the raddle store once neither the Sketch nor any entry it filed is on the board.
//
// `upsert` takes `dossiers`, the slugs of the dossiers an entry came from, on every entry but an action.
// A task or a project that names an open dossier closes it in the same write.
// `dossier <slug>` prints a dossier's whole report, also once the dossier has left the board.
// `prune` removes the report once neither the dossier nor any entry that names it is on the board.
//
// `promote` takes `--recipe <name>`, `--account <value>` and an optional `depends_on`, all set in the promotion's write.
// The promoted task keeps the note's own `depends_on` unless the payload gives one.
// A Sketch, or a discussed note with a stored decision record, becomes a task only with recipe raddle.
// A Sketch whose body changed after its record was stored still promotes, with a warning naming
// `lym board upsert --record-file`, which brings the record up to the body before its run starts.
// A null status from `set-status` releases a draft project's draft member tasks in the same write.
// It also releases a draft or failed action, and `draft` makes a released action a draft again.
//
// `touches` lists the repository-relative paths an entry's change is expected to touch.
// Where they hold a directory, a write's notice lists the files inside it the body names, and asks for them instead.
// `deps audit` lists each open task's `depends_on` link whose two tasks name no file in common, and writes nothing.
// It marks a link whose two tasks still overlap, on a directory alone, with `by_directory`.
//
// A write closes an entry by a done or abandoned status, or by its removal.
// Its notice then lists the open entries whose body still names the closed slug, so the answer can be written there.
package boardcli
