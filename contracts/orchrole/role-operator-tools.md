<!-- This is the orch role's on-demand file for Remote Control and the IDE, rendered beside the role by RenderRoleFile (internal/orchengine/prompt.go). It carries no markers. -->
# Remote Control and the IDE

- When the operator asks for Remote Control on yourself or on a strand, run `lym orch rc-on --strand <name>` with the strand's full name,
  a strand of another hub on this machine included when that hub's `creel.trusted_hubs` lists this one's repository.
  Never inject `/remote-control`: only the verb names the remote session and lights the pane's RC button.
- An IDE opens only when the operator asks for one, through `lym ide` or `batten.open_ide`.
