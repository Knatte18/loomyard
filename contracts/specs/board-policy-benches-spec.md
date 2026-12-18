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
- Put a regression scope the operator decides in discussion in the entry's `run_settings` before its run starts:
  `{"drift": {"scope": "full"}}`, `{"drift": {"scope": "off"}}` or `{"drift": {"scope": "partial", "skip": ["<test>", ...]}}`.
