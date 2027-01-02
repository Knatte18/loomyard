---
name: board
description: Read or write the board — create or promote an entry, find or list entries, prune done ones, take in the hub repository's GitHub issues — always through `lym board`, never by touching the board's JSON files in the Bolt checkout.
---

# board

The board is the tracker: one entry per piece of work or idea.
Read and write it only through `lym board`, never through the board's JSON files or rendered README in the Bolt checkout.
`lym board --help` lists the verbs, and `lym board <verb> --help` gives a verb's keys, flags and output.

This skill holds the commands alone.
Before you file, change, promote, merge, remove or release an entry, print the rules of that step and follow them:

- `lym board policy --help` lists the topics, and `lym board policy <topic>` prints one.
  `lym board policy operator-word` prints which steps wait for the operator's go-ahead;
  read it before a promote, merge, remove or release.
- `lym board entry-types` prints what each type of entry becomes as a task, with which recipe and profile,
  and when one task waits on another over the paths both change.
- `lym board intake rules` prints the rules for taking in GitHub issues, which the `lym board intake` verbs do.

## Entries

Every entry has a `kind`:

- `task`: concrete work, the only kind that runs.
  A new task is a `draft` until a null status releases it.
- `note`: an idea or observation, and the kind of a new entry that names none.
- `project`: a group of entries, which each join it through their `project` field.

The board gives every entry a handle: `T4` for a task, `P1` for a project,
and for a note the first letter of its type label, such as `B2` for a `bug`.
The operator names entries by handle.
An entry keeps its handle until a promote or a change of its type gives it a new one;
`get` still finds it by the old one until that handle is given out again.
A new entry takes the lowest number that has been free for a day, so an old handle can name another entry:
check the title before you act on a handle from an earlier day.
`get`, `promote`, `set-status`, `set-deps`, `rename`, `remove` and `queue` take a `handle` in place of the `slug`,
and `get`, `promote` and `remove` also take either one bare as the whole argument.
`upsert`, and `merge`'s `upsert` and `remove_slugs`, name an entry by slug.

Every entry carries `labels`: a note exactly one type label, a task or project one or more, and any other labels.
Run `lym board labels` before you choose them.
A note given `recur` becomes a `chore`, such as `C1`, which files a released task or mails a reminder
each day, week, month or interval such as `2h`;
`lym board policy notes` prints how to set one.

An entry with a status such as `running · Plan-Write` is held by a run and takes no scope edit.

## Common verbs

Find and read entries:

```
lym board list --text
lym board find --text retry backoff
lym board get T4
```

Create an entry, or change the fields the payload names:

```
lym board upsert '{"slug":"my-note","title":"My note","brief":"Short summary","kind":"note","labels":["bug"]}' --body-file body.md
```

Edit a body as a file:

```
lym board get my-note --body > body.md
lym board upsert '{"slug":"my-note"}' --body-file body.md
```

Make a note a task, set what it waits on, and release it:

```
lym board promote B2
lym board set-deps '{"slug":"my-note","depends_on":["other-task"]}'
lym board set-status '{"slug":"my-note","status":null}'
```

Fold entries into one, rename an entry, and remove every done one:

```
lym board merge '{"remove_slugs":["old"],"upsert":{"slug":"my-note"}}' --body-file body.md
lym board rename '{"slug":"old-name","to":"new-name"}'
lym board prune --apply
```
