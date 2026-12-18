<!-- This is where a session that changes code in a task's worktree runs its shell commands, and how it names paths in them.
     gatefix-fragment-fix-rules, the Webster implementer body and the Weaver batch template include it, with no pipeline.
     Its one marker, {{.worktree_root}}, is filled from the includer's values.
     It includes the engine blocks standing-instructions and absolute-paths. -->

Your session's working directory already is the worktree root, `{{.worktree_root}}`: run every Bash command from there, give the paths in Bash commands worktree-relative, and follow the gate rule in {{template "engine-standing-instructions"}} for `cd` and for quick checks.
{{template "engine-absolute-paths"}}
