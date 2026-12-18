<!-- This is the report fields every implementer's batch report holds, and what each means.
     The Webster implementer body and the Weaver batch prompt each include it where they name their report, with no pipeline,
     and follow it with the fields only their own implementer reads.
     It declares no marker and no engine block. -->

```yaml
status: OK | FAILED | NEEDS_PARENT
head_sha: <the output of git rev-parse HEAD, read as your very last read>
need: <one line naming the step only your parent can take; NEEDS_PARENT only, omitted otherwise>
renames:
  - old: <the glyph a card gave the symbol>
    new: <the glyph you gave it instead>
    reason: <one line: the symbol the planned name collides with, or the language or lint rule it breaks>
signature_changes:
  - target: <the glyph whose signature a card declared>
    declared: <the parameters and return types the card declared>
    built: <the parameters and return types you built instead>
    reason: <one line: what the declared signature could not do>
```

- `head_sha` is your worktree's HEAD commit, read with `git rev-parse HEAD` as your very last read before you write the report, so it reflects every commit you made.
- `need` names the step only your parent can take, specific enough for your parent to take it unasked.
- `renames` lists every rename the plan does not declare, and is omitted when you made none.
  Each `old` and `new` is the glyph a card would name the symbol by, such as `internal/gatecli#runGuardStep`.
- `signature_changes` lists every target you built with other parameters or return types than its card declared, because the declared signature could not do what the plan needs of it, such as a return type that leaves a caller unable to reach a value it uses; omit it when you made none.
  Later batches and the run's review trust the card's declaration for every target it does not list, so a departure from a declared signature that is left out here goes unseen.
- Write `need` and every one-line value in the report's lists, each `reason`, `declared` and `built` included, as a double-quoted YAML string, since prose and signatures often hold a colon.
