<!-- This is the orch role's on-demand file holding the settlement table at every autonomy level.
     RenderRoleFile (internal/orchengine/prompt.go) renders it beside the role and fills its one marker with the whole table. -->
# The settlement table at every level

Read this file when a halt notice carries an `autonomy:` value other than your own worktree's level.
Each row is a step, and each column a level: settle the notice under its own level's column.
A cell reads as `role-autonomy.md` says, with two more:
`lym` takes the step alone, with no ask, and you do nothing; `none` means nobody takes the step at that level.

{{.autonomy_table}}
