// Package autorunfiles names the files an editor, direnv, Claude Code or Codex runs on its own in a directory.
// Opening or entering the directory, or a session there, is enough.
// Files that let such a program run commands without asking count too.
// Such a file that an agent writes runs outside every confinement the agent ran in, so agents must not place one.
// The list is the one place lym names the files known by their path: a newly found trigger file is one more entry.
// It never covers code that an editor extension runs by design, such as a linter's config.
//
// A skill, a slash command or an agent definition is mostly plain instructions, so it counts by its content.
// It counts when it declares hooks or MCP servers, holds an inline command, or grants tools or a permission mode.
// A grant counts unless it covers reading alone, or names a mode that still asks before a command runs.
// Claude Code asks for no approval of such hooks and commands beyond trust in the folder.
// A definition whose content cannot be judged counts too: a link, a nested repository or a header that does not parse.
// Codex documents no hooks in an agent file and does not rule them out, so one that declares them counts.
// Every file in the folder of a skill that counts, or of a skill that is a plugin, counts with it:
// a hook or an inline command there can run it.
// A script elsewhere that a landed hook or command names is not caught.
// Neither is a definition reached through a link that landed earlier, to a file or to a directory.
package autorunfiles
