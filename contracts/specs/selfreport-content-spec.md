# What a report to LoomYard may hold

> `lym selfreport content-rule` prints it.
> It is the rule for every text given to `lym selfreport create` or `lym selfreport propose`:
> the title, the body, the labels and the attachments.

The repository the reports go to is public, and anyone can read an issue at once.
What one has held stays readable in its history after an edit.
So the rule on private repositories,
which `lym heddle get lym-private-names` prints when run in a worktree's anchor directory,
holds for every report, and these points add to it:

- A report describes the fault in lym in general terms: what lym did, why that is wrong and what it should do.
- It may quote lym's own output, its verb names, and paths in lym's own repository.
- It names no project, repository, hub, run, branch, file or path of the hub the fault was seen in,
  also when that hub's repository is public.
  Write "a run", "the repository" or "a source file" instead.
- It holds none of that hub's source, diffs, plan text, credentials or environment values.
- A quote follows the rule like the rest: cut the private part, or put a word such as `<path>` in its place.

Both commands search the report for secrets, home paths, the user's login name and the names of the hub's repository,
its owner and its board entries, and refuse an agent's report that holds one.
The search knows only those forms.
Private content in other words passes it, so read the text against this rule before you run the command.
