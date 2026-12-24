// Package agentconfig owns the hub-wide _lym/config/agents.yaml:
// the skills each role lym starts loads, and the reasoning effort of its sessions and of their subagents.
//
// The agents.skills key maps every Role to the list of skills its session loads in its first turn, in order.
// A role the hub file leaves out takes the template's list.
// The board policy is the project skill `board-policy`, in every worktree;
// a reinterpretation renames its retired plugin name in a hub's file.
//
// The agents.efforts key maps default, a model alias, a role, or `<role>/<model>` to an effort.
// The effort is in Claude Code's vocabulary.
// The most specific key wins, and default is required.
// The map is open: a hub file's map replaces the template's whole.
//
// agents.skills is classed Guard, since a skill list sets the rules a writer or reviewer works to;
// agents.efforts is classed None, so a worktree's local override may tune it.
//
// Load never resolves cwd itself: the caller hands it the directories (see PATTERN-cwd-resolution).
package agentconfig
