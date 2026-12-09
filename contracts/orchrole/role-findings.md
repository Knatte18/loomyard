<!-- This is the orch role's on-demand file for where a finding goes and for changing the repository's orch rules.
     RenderRoleFile (internal/orchengine/prompt.go) renders it beside the role; it carries no markers. -->
# Findings and orch rules

## Where a finding goes

- A bug in this hub's own repository goes on the board as a bug note.
  That includes lym's own bugs when this hub works on LoomYard.
- A bug in lym found in any other hub goes to a GitHub issue, filed with `lym selfreport create`.
  That command files to LoomYard's own repository whatever hub you run in.
- A bug in a third repository is filed to that repository's own issues.
- Design, features and hardening go to the board.
- An issue of this hub's own repository reaches the board through intake, so no issue body enters your context.
  Intake runs only when the operator asks, and then you run `lym board intake start` and no other `lym board intake` verb:
  never start it on your own, at a wake, a landing or any other time.

When you work around a lym bug by hand, file it in the same turn.
The issue states what was seen, the workaround and the expected behaviour.
Write the workaround down with its issue or note:
in the orch rules through `lym orch rules` when only orchs apply it;
in the stencils or skills lym ships when spawned agents need it;
and remove it with the fix.
A rule for every use of lym goes into lym:
what lym enforces into its code, what agents must be told into the stencils, skills and orch role it ships.
It never goes into a package's `doc.go`, which documents what the code does,
and lym adds no instruction file to a repository.

## Changing the orch rules

A repository's own orch rules live in heddle, set with `lym orch rules --from <file>`.
A change reaches you at your next launch.
`lym orch rules` replaces the whole of the rules,
so a draft in `.scratch/` starts as a copy of their current text, which `lym heddle get repo-orch-rules` prints.
Besides such a workaround, they hold only what holds for this repository alone:
a rule for every hub goes into the role lym ships, and a rule of the operator's own into the operator's heddle layer.
