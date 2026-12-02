// Package claudecli builds the `lym claude` group.
// It holds the account verbs, the operator's own sessions and the status line verb.
// The package reaches the provider only through shuttleengines.AccountKeeper.
//
// `account set <account>`, `account show` and `statusline <account>` run from a worktree of a hub.
// Each refuses anywhere else, naming that accounts belong to a hub.
// Their keeper is built over the worktree's config directories and the worktree geometry hubgeom tells.
// `set` and `show` carry the operator audience and print their result in the standard envelope.
// `set` takes `default`, `auto` or a registered account number, and writes a task worktree's row only.
// It refuses a session whose strand name, read from agentname.StrandNameEnv, carries a task's slug.
// The refusal names the operator's or the hub orch's `env -C <worktree>` route.
// It reports the account it wrote under `set`, with the note that it takes effect at the worktree's next launch.
// `statusline` takes `default` or a registered account number.
// `show` reports its lines under `lines`.
// `statusline` is hidden, carries the internal audience, and reads the provider's status line payload on standard input.
// It prints one short line to standard output for the provider to show, and a refusal goes through output.Err.
//
// The machine-wide verbs run anywhere; in a worktree of a hub their keeper reads that hub's claude.yaml.
// `lym claude account register <n>` and `unregister <n>` change the machine-wide registry.
// Each adds or removes the account's desktop launcher through internal/desktoplauncher.
// A launcher that does not write or go is a warning in the envelope, and the registry change stands.
// `lym claude login [<n>]` and `lym claude run [<n>] [-- <args>]` start Claude on the account's directory.
// The session runs in the foreground of the operator's terminal, and the verb exits with the session's exit code.
// login starts an account with no login; run refuses one, and passes the words after `--` to claude.
// Given no account, either verb lists the registered accounts on standard error.
// It then reads the number from standard input.
// It refuses a standard input that is no terminal, naming the forms that pass an account.
// The session is the operator's own, never an agent lym drives: its spawn and end are logged and it is waited on.
// The module is not standalone-capable, so internal/cliwire does not serve it.
package claudecli
