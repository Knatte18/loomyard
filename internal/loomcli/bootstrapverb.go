// bootstrapverb.go declares BootstrapVerb, the name of loom's bootstrap verb.

package loomcli

// BootstrapVerb names loom's own bootstrap verb:
// the command that reads this worktree's run seed at startup and decides who drives.
//
// Only a recipe with such a command, one that reads its own run's seed at startup, can honour driver: llm.
// The value must equal the `Use` string of loom's bootstrap command.
const BootstrapVerb = "start"
