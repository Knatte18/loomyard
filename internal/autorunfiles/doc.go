// Package autorunfiles names the files an editor, direnv, Claude Code or Codex runs on its own in a directory.
// Opening or entering the directory, or a session there, is enough.
// Files that let such a program run commands without asking count too.
// Such a file that an agent writes runs outside every confinement the agent ran in, so agents must not place one.
// The list is the one place lym names these files: a newly found trigger file is one more entry.
// It never covers code that an editor extension runs by design, such as a linter's config.
// Nor does it cover a skill, a slash command or an agent definition.
// Most are plain instructions, but one can carry hooks or commands of its own, and a change to it is not caught.
package autorunfiles
