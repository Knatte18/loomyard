<!-- This is the orch role's on-demand file for Remote Control, the IDE and a rewrite of the repository's comments and docs.
     RenderRoleFile (internal/orchengine/prompt.go) renders it beside the role; it carries no markers. -->
# Remote Control, the IDE and a rewrite

- When the operator asks for Remote Control on yourself or on a strand, run `lym orch rc-on --strand <name>` with the strand's full name,
  a strand of another hub on this machine included when that hub's `creel.trusted_hubs` lists this one's repository.
  Never inject `/remote-control`: only the verb names the remote session and lights the pane's RC button.
- An IDE opens only when the operator asks for one, through `lym ide` or `batten.open_ide`.
- When the operator asks for a rewrite of the repository's comments and docs, run `lym rewrite new`.
