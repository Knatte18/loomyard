---
name: board
description: Read or write the board — create or promote an entry, find or list entries, prune done ones, take in the hub repository's GitHub issues — always through `lym board`, never by touching the board's JSON files in the Bolt checkout.
---

# board

## What it does

The board is the tracker: one entry per piece of work or idea, each with a kind and labels.
It is read and written only through `lym board`.
Never read, grep or edit the board's JSON files in the Bolt checkout or the rendered README directly.
Every verb prints JSON, except where `--text` asks for the compact listing.

## Kinds

Every entry carries a `kind`:

- `task`: concrete and claimable; only a task can run.
- `note`: an idea or observation that is not yet a task, one note per entry.
  A note may carry `depends_on` naming the entries it waits for; `promote` keeps it, and a `depends_on` in the promote payload replaces it.
- `project`: a group of entries, with the handle letter `P`.
  A task or note joins one through its `project` field, naming the project's slug,
  and a project lists the order of its members in `order`.
  A project's `beam` field marks it a beam, a long-lived pair that spawns its members from its own worktree;
  it is set only by `lym beam create`, never by a board write.
  A project's `lane` field set to `"fast"` with a board write puts it in the fast lane, and `""` clears it.
  `lym board list` and `lym board get` carry an entry's `parent_beam`:
  the slug of the nearest beam above it, `root` when the prime is its parent.
  `lym board list --text` shows the prime as the root project's `P0` row.
  A released task also carries `queue`, its place in its parent's release queue.
`lym board list` also carries `parked`, the reason of the park an entry stands under, its own or its nearest parked project's,
and `parked_by`, the entry carrying that park.
Only the operator, or an orch on the operator's word, sets or lifts `parked` with `lym board upsert`;
the board refuses every other session's change to it.

A new entry without `kind` lands as a note, so claimable work must pass `kind: "task"`.
A note stays as written until the operator decides to build it, or the orch where `lym beam autonomy`'s table gives it the call;
then suitable notes are merged into one task, promoted, and removed.

## Handles

The board gives every entry a short handle, such as `T4`, `P1`, `B2` or `E7`:
`T` for a task, `P` for a project, and for a note the first letter of its type label, upper-cased.
The number is the lowest of its letter not in use, and it stays while the entry lives;
a promote or a type change gives the entry a new handle of its new letter.
The operator names entries by handle,
and every verb that takes `slug` or `id` takes `handle` instead, or the bare handle or the bare slug as its whole argument:

```
lym board get B4
lym board get my-task
lym board set-status '{"handle":"T4","status":null}'
```

A new task is `draft`; a null status on a task releases it rather than clearing it to a plain empty status.

## Labels

Every entry carries `labels`, validated against two maps in the hub's `board.yaml`, each from label to description:

- `types`: the type labels, such as `bug` and `enhancement`.
  A note carries exactly one, and a task one or more.
  Every board also has the built-in type `sketch`, which only lym writes.
- `labels`: every other label, such as an area.

Run `lym board labels` before choosing labels: it prints both maps in file order with their descriptions.
Beside its type label, every entry carries a label for each lym module it touches;
an entry that spans the whole tool takes the modules its work would change first.
A label in neither map is refused.
Add it with `lym config board --set labels.<name>=<description>`, or edit the maps in the `lym config board` editor.
A recipe name goes in `recipe`, never in a label: `tapestry`, `darn` or `motif`.
An empty `recipe` means the hub's `default_recipe` in `board.yaml`, which is `darn` unless the hub changed it.
A `motif` task runs Discussion alone:
it stores the approved decision record on the entry, flags it `discussed`, lands no code and makes the entry a Sketch.
A Sketch is a note of the built-in type `sketch` (handle `S`) that keeps its module labels and never runs;
triage breaks a Sketch down into tasks or a project.
A run profile goes in `profile`, never in `run_settings`.
`lym board profiles` prints the hub's profiles with one settings block per recipe,
and a task without a profile takes its recipe's default profile, listed under `defaults`.
`lym board entry-types` prints the rule set for what each entry type becomes, with which recipe and profile.
`motif_reason` holds the stated reason the rule set asks for.

## Verbs

Each verb below shows one payload.
`lym board <verb> --help` lists the full key set, so this skill does not restate it.
Every verb that takes a slug states the slug length limit there too.

Create or update an entry, demotion included:

```
lym board upsert '{"slug":"my-task","title":"My Task","brief":"Short summary","kind":"task","labels":["enhancement"]}'
```

A note's optional `priority` is `high`, `normal` or `low`; absent means normal, and `"priority":"normal"` clears it.
A task carries none: a write giving a task a priority is refused, and `promote` clears a note's.

Read a long body from a file, or from stdin with `-`, instead of embedding it in the payload:

```
lym board upsert '{"slug":"my-task","title":"My Task","kind":"task","labels":["bug"]}' --body-file body.md
```

`merge` takes the same flag and sets the body of its `upsert` entry:

```
lym board merge '{"remove_slugs":["old"],"upsert":{"slug":"my-task","title":"My Task","kind":"task","labels":["bug"]}}' --body-file body.md
```

A merge carries the removed entries' issues onto the upserted entry after the numbers it already records.
It does so whether or not the payload names `issues`.

Edit a body as a file: `get --body` prints the body alone, verbatim, so write it out, edit it and read it back in:

```
lym board get '{"slug":"my-task"}' --body > body.md
lym board upsert '{"slug":"my-task"}' --body-file body.md
```

Replace an existing entry's stored decision record in the same write as its payload with `--record-file`:

```
lym board upsert '{"slug":"my-sketch","body":"New body."}' --record-file record.md
```

The file must pass the decision record's format checks, and it is read from a path only, never from stdin.
The upsert is refused, with nothing written and a way forward named, for a slug the board does not hold,
an entry with no stored record, a done entry, an entry a run holds,
an entry whose task worktree stands in the hub, and an entry whose records branch is live or cannot be probed.
A run's task session cannot use it: a run changes its own record with `lym loom decision replace`.

Promote a note to a task:

```
lym board promote '{"slug":"my-note"}'
```

Promoting a Sketch, by slug or by its handle such as `lym board promote S3`, makes it a task with recipe `raddle`.
That task splits the Sketch's decision record into tasks or a project.
A Sketch takes no other recipe.
A raddle task takes no `depends_on`, since its run only splits the record and reads the board as it stands:
a promote, `set-deps` or upsert that gives it one is refused, and the parts the run files carry the waits.
Promote a Sketch whose note carries `depends_on` with `"depends_on":[]`.
When the Sketch's body changed after its record was stored, the promote still lands and adds a `warning` key to its output.
The warning names `upsert --record-file`, which brings the record up to the body before the run starts.
An `upsert` without `--record-file` adds a `warning` key when it edits the body of an open entry whose record is stored
and was not stored against the new body.
That warning names `upsert --record-file` and `lym loom decision add`, and the write still lands.
An upsert, `upsert-batch`, `merge` or promote adds a `warning` key when it leaves a task whose body names cloning a hub,
writing hub-wide config or creating tasks on another hub, and the task is new, its body changed or it did not warn before,
as a note made a task, a task an upsert reopens or a task moved off the `hardener` recipe does not.
A reopen through `set-status` adds no warning.
A run's session is refused those steps,
except that it may write the hub-wide config and create tasks of a hub its own hub lists in `creel.sandbox_hubs`.
That exception does not cover a write of the listed hub's `creel.yaml`.
Move a refused step into the steps the operator or the hub orch takes before the run starts.
Such a write also adds a `warning` key when it leaves a task whose body asks its run for a `lym gate test` call
that the hub's gate refuses a run's agents, such as a tier 2 call that names no package, under the same new-or-changed rule.
Name the package or the one test whose run counts as the proof,
or move the call into the steps the operator or the hub orch takes.

Rename an entry, keeping every other field and rewriting the old slug in every other entry's `depends_on`:

```
lym board rename '{"slug":"old-name","to":"new-name"}'
```

Prose is never rewritten:
`mentions` lists the entries whose body or brief still name the old slug, so fix those by hand.
A claimed entry cannot be renamed.
A discussed entry's decision record file moves with it.
When that step fails the entry is still renamed, and the verb reports one of two errors:
`rename moved the entry but not its decision record` names the record file left at the old slug's name.
The entry's next Discussion approval stores that record again under the new slug.
`rename saved the entry, but the orphaned decision record ... could not be removed` names the file at the new slug's name.
Remove that file by hand.

Find entries whose slug, title, brief or body contains the text, done entries included;
`--label` narrows to entries carrying every named label and repeats:

```
lym board find --text retry backoff
lym board find --label bug retry
```

`list` names the machine that owns the hub's prime:
`prime_owner` in its JSON, and the first line of its `--text` output.
List every entry and fetch one in full.
`--text` prints one line per entry, opening with its handle and showing its age and time since its last revision.
A released task's line also shows `q<n>`, its place in its release queue.
A line ends with `parked: <reason>` for an entry's own park and `parked by <project>` for its project's.
`--text` also shows each entry's project as `project <slug>`, left out when no listed entry has one.
`--project <slug>` keeps only that project's members, open and done; `--project root` keeps the entries under no project, or whose project names no project on the board.
`get` on a project carries `members`, the open ones apart from the done ones.
`--sort age` or `--sort revised` puts the longest-lying entries first:

```
lym board list --text
lym board list --text --project my-project
lym board list --text --sort age
lym board list --label bug --label enhancement
lym board get '{"slug":"my-task"}'
```

A task whose run's Discussion was approved shows `"discussed": true` in `get`,
and `--record` prints its stored decision record alone, verbatim:

```
lym board get '{"slug":"my-task"}' --record
```

`--record` refuses an absent entry, an entry that is not discussed, and a discussed entry whose record file is missing.
It also refuses `--body` beside it.

A parent's dobby starts its released tasks in queue order: its front task first, then the oldest release first.
A fast-lane project with no run going has its ready tasks start ahead of the rest of the queue, after an open front task and never past `beam.max_runs`.
Move a released task before or after another of the same queue, or to `first` or `last`:

```
lym board queue '{"slug":"my-task","to":"first"}'
lym board queue '{"handle":"T7","before":"T4"}'
```

Only the operator moves a task, or the orch: on the operator's word, or on its own where `lym beam autonomy`'s table gives it the move.

Remove every done entry:

```
lym board prune --apply
```

## Claimed entries

An entry whose status reads `<state> · <producer>`, such as `running · Plan-Write`, is claimed by a run.
At the implementer row the status also shows the implementer, as `running · Weave · Weaver`.
A claimed entry takes no scope edits: a write that changes anything but its status, or removes it, is refused.
Record a new finding as a note of its own with `lym board upsert` and `"kind":"note"`.
The refusal names the way to unlock an abandoned run's entry.
Owners sit on root and beam projects:
a task's owner is its beam's or root's, and it moves only through `lym adopt <beam>` or `lym adopt root`;
an upsert naming another owner is refused.

## Tasks from a run session

A session whose `LYM_STRAND_NAME` carries a task slug cannot create or promote a task.
The roles `orch` and a numbered orch role such as `orch-2` are exempt.
Only the operator decides what becomes a task, or the orch where `lym beam autonomy`'s table gives it the call.
File the follow-up with `lym board upsert` and `"kind":"note"`; the operator may promote it.

## Intake

Intake takes the GitHub issues of the hub's own repository onto the board, the one list:
the repository the hub's recorded binding names, else its origin remote.
It never reads the repository `selfreport` files LoomYard bugs to, unless that is the hub's own.
Run intake only when the operator asks for it, or where `lym beam autonomy`'s table gives the orch the intake start.
The orch runs `lym board intake start`, which starts the intake agent, and only that agent runs `list --full`, `import` and `close`.
The one exception is the import of an issue the operator has vetted, below.
Take each open issue onto the board, then close it:

```
lym board intake list
lym board intake list --full
lym board intake import '{"issue":12,"slug":"retry-backoff"}'
lym board intake import '{"issue":13,"into":"retry-backoff"}'
lym board intake close '{"issue":14,"reason":"Duplicate of #12."}'
lym board intake close '{"issue":15,"reason":"Already fixed by 6fa7f1740 on main: it guards the nil fabric.","completed":true}'
```

- `list` prints the number and title of each open issue no entry records;
  `--full` adds body, labels, url, creation time and the comments, each with its body and creation time.
- `import` with `slug` records the issue as a new note; with `into` it folds the issue into an existing entry.
  Either way the entry's body carries the issue's comments, each under a heading of its own,
  and `import` comments on the issue with a pointer and closes it.
  Inside a tent `close` refuses before any GitHub call;
  `import` writes the board and leaves the comment and close to a host shell, and its error carries the `close` payload.
  `list --full` and the body leave out lym's own pointer comments.
  A new note gets its type and module labels through `import`'s `labels`.
  `import` prints the slug, issue, labels and dropped labels, not the entry; `lym board get` shows the entry.
  It adds `empty_body` for an issue with a blank body and `local_paths` for one that names files under `.lym/`;
  the entry's import note then says the named files are deleted with their worktree, so do not search for them;
  only what the entry body quotes or attaches of them is available.
  A label `upsert` on a folded entry carries the entry's whole label list, since `labels` replaces it.
  - From the intake agent's strand, `list`, `import` and `close` take only the strand's issues, a fold goes only into a note,
    and a note split from a comment names its issue in `"issues"`.
- Intake trusts the hub's own GitHub account and each login `board.intake_trusted_logins` lists, which only the operator sets.
  An issue any other account opened or commented on waits for the operator's vetting.
  It stays open and off the board: `import` refuses it, and from the intake agent's strand `close` does too.
  That strand's `list` prints only its number, under `waiting`, and `start` names it there as well.
  Vetting it is the `vet-issue` row's step in `lym beam autonomy`.
  Once the operator has vetted it, the operator, or the orch on the operator's word, imports it with `"vetted_comments":<n>`,
  the number of comments the operator read, and it becomes an ordinary note.
  That number is every comment GitHub shows on the issue, lym's own pointer comments included, which `list --full` leaves out.
  `import` refuses it when the issue now holds another number, and the operator then reads the issue again.
- `close` ends a noise issue with a stated `reason` and writes nothing to the board.
  An issue the main branch already fixed is closed with `"completed":true`, its `reason` naming the fixing commit.

## Writing a body

A `body` renders as ordinary markdown with semantic line breaks.
A single newline is a soft break, so structure a body with headings and lists rather than relying on line breaks for layout.
Never name another task as a dependency in an entry's brief or body: put it in `depends_on` with `lym board set-deps`, on a note as on a task.
The README computes each task's After column and its Ready or layer subsection from `depends_on`,
and a note's After column from its own; `lym board list --text` shows `after` and the slugs on a waiting entry's row,
followed by `q<n>` for a released task.
It drops a finished entry from After, and `prune` strips it;
a dependency written as prose goes stale once that entry lands.
Give a task `touches` when you make or release it:
the repository-relative directories or files its change is expected to touch, read from its body and the code.
Two tasks overlap when a path of one is equal to or under a path of the other.
A task whose run has started is judged by the paths its branch changed and its plan targets, over its `touches`.
Whenever you set `depends_on`, check the other tasks waiting on the same entry for overlap, not only the running ones.
Act on the `notice` that `set-deps` and the upsert verbs print:
chain the tasks it names on shared paths with `lym board set-deps`.
A notice on shared module labels alone means a task records no `touches`:
set them with `lym board upsert` and judge the pair by paths, rather than chain on the label.
`lym board deps audit` lists the `depends_on` links whose two tasks share no path.
Drop such a link with `lym board set-deps` only when the waiting task needs nothing the other makes.
A note may depend on another note, set with `lym board set-deps`.
A task waiting on a note waits until the note becomes a task and lands, or is removed.
A body holds an entry's design while it is unbuilt.
The task that builds it documents the result in the repository and never rewrites its own entry's body or scope:
the landing marks the entry done, and `lym board prune` removes it.
The landing notice is on for every task through the prime's `beam.yaml`;
a task turns its own off through `run_settings` `{"beam": {"land_notice": "off"}}`, and prune removes every done entry.
