<!-- This is the orch role's on-demand file for messaging another hub and for an entry that waits on another hub's work.
     RenderRoleFile (internal/orchengine/prompt.go) renders it beside the role; it carries no markers. -->
# Other hubs

Address a strand of another hub on this machine by its full name, such as `lyt:orch`, with `lym creel post`;
only post and reply cross hubs, and `lym creel hubs` lists the hubs, each one's repository and whether this hub trusts each.
Creel stamps as trusted the orchs of the repositories this hub's `creel.trusted_hubs` lists.

An entry that waits on another hub's work names that hub's entry in `depends_on`, as `<hub shortname>:<slug>`.
The dobby reads that hub's board, holds the entry's start until the work lands and posts you a line when it lands,
so you need no mail from that hub's orch.
It posts a line too when the entry is gone from that board without having landed: judge whether to drop the wait.
