# Board policy — benches and measurements

> **Status: Contract — pinned.** This doc is the one statement of what the board entry of a bench, spike, trial or measurement states.
> `lym board policy benches` prints it. Every other text points here and restates none of it.

- An approved bench, spike, trial or other exploration is a `research` or `driver` task in its own worktree,
  its report landing as a commit.
  Its body states an exact cap on runs, inputs, models, efforts and repeats by number,
  one or two inputs unless the operator names more.
  It states who runs each trial program from which directory, the writer from its pane or the operator from a host shell;
  each standing rule of the writer's it lifts for them, such as where scratch files go or no processes from the shell,
  the writer keeping every other rule and shell guard; and any program run with `TMUX` removed from its environment.
- A bench, trial or measurement never waits for a quiet machine, a load threshold or a count of other runs:
  its calls run at once, and its report states the load during each call, such as the other runs going and the load average.
- An entry that measures a `lym` verb its own change alters, such as the cost of a `lym gate test` call,
  plans only its before figures in its run.
- The body of a bench, trial or measurement that compares two engines states these steps for its writer:
  - Before the first call, run `lym shuttle manifest <seat>` in the hub the bench runs in, once for each seat compared,
    and commit each output beside the report.
  - Start no call while the verb fails for one of the seats: name the missing item and get it fixed first.
    The verb fails when the Codex manifest lacks an item of the Claude one.
    It matches items by name alone, so also read both manifests for an item marked `omitted` or held by one engine only.
    The verb marks each plugin context of Codex `omitted`, and lists it under `unrun`, since it runs no plugin hook:
    only the launch record settles those.
  - After the calls, read each run's launch record for whether each plugin context was delivered.
    Read the kept copy, `manifests/<run id>.json` under the directory that holds the run directories,
    by default `.lym/shuttle/` of the run's worktree;
    `<run id>` is the last element of the `runDir` that `lym shuttle run` prints;
    note it for each call, since the record does not say which call it belongs to.
    The run's own `manifest.json` goes with its directory,
    which is removed when the run ends done without keeping its pane.
    A Codex record marks each plugin context `delivered`, or `omitted` with the reason.
    A hook that ran and gave no text has no item in it.
    A Claude record marks it `native`, or `omitted` when the plugin's hooks file could not be read;
    Claude runs the hook itself, so `native` shows it was set up, not that it arrived.
  - State in the report every difference the manifests and the launch records show.
  - Compare a seat the verb does not know, such as one an operator writes in a recipe's config,
    through the launch records alone, and say so in the report.
- Put a regression scope the operator decides in discussion in the entry's `run_settings` before its run starts:
  `{"drift": {"scope": "full"}}` or `{"drift": {"scope": "off"}}`.
