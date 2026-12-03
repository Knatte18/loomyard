# Recipe wording in the shipped board policy

```yaml
date: 2026-11-30
commit: 1aa403c9f
by: board-policy-darn-default, darn writer on claude-sonnet-5-5
status: acted-on
outcome: >-
  the board policy's Tasks section was reworded to propose tasks under the default recipe
  (`6c53acb73`, `board-policy-darn-default`).
```

## Finding

The Tasks section of `plugins/ly/skills/board-policy/SKILL.md` predated `darn` as the default recipe.
It said every task runs through loom and that `darn` needs the operator naming it,
while `plugins/ly/skills/board/SKILL.md` says an empty `recipe` takes the hub's `default_recipe`, which is `darn`.
On 2026-11-30 an orch following it set `recipe: tapestry` on tasks, which costs more than the work needs.

## Change

The section now says:

- `recipe` stays empty, and `recipe: tapestry` is never set on an entry.
- A darn task's profile is `docs` for docs, benches, studies and trials;
  else `solid` for data risk, a wide change, a bundle or several bugs; else `light`.
- Tapestry-sized work is proposed as a `motif` task.

The "loom task" versus darn wording and the rule that darn needs the operator's word are gone.

## Other places checked

No other stale wording was found in:

- the other skills under `plugins/ly/skills/`;
- the orch role files under `contracts/orchrole/`;
- the stencils under `contracts/stencils/`.
  `raddle/raddle-template-agent.md` already states `darn` as the default;
  its `solid` cases name data risk, a wide change and a bundle of unrelated changes, not several bugs, and it is unchanged.
