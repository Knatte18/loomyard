// Package claudecli builds the `lym claude` group.
// It holds the account verbs, the operator's own sessions and the status line verb.
//
// `account set <account>` and `account show` run from a worktree of a hub, since accounts belong to a hub.
// `set` and `show` carry the operator audience and print their result in the standard envelope.
// `set` takes `auto` or a letter of the hub.
// In a task worktree it writes the worktree's row only, and takes effect at the worktree's next fresh launch.
// In the prime or a beam it writes beam.account in the worktree's beam.yaml and commits it.
// When that worktree's own files set no beam.task_account,
// it first writes there the account its tasks resolved to, so the tasks keep their account.
// It then starts the orch's relaunch and returns.
// The relaunch waits for the calling session to exit, which is the orch itself when the orch runs the verb.
// It reports what it wrote under `set`, with when it takes effect.
// `show` reports its lines under `lines`; with `--explain` they are the machine's latest account picks, newest first.
//
// `statusline <account>` runs anywhere, since an account's usage is the machine's.
// It takes a registered account number, or the `default` a session an older build launched names.
// Its `--kind`, `--model`, `--launch` and `--activity` flags name the launch it stamps in the machine's session ledger,
// and the stamp carries the hub the working directory lies in, or none outside every hub.
// It is hidden, carries the internal audience, and reads the provider's status line payload on standard input.
// It prints one short line to standard output for the provider to show.
//
// The machine-wide verbs run anywhere; in a worktree of a hub they read that hub's claude.yaml.
// `lym claude account register <n>` and `unregister <n>` change the machine-wide registry.
// Each adds or removes the account's desktop launcher.
// A launcher that does not write or go is a warning in the envelope, and the registry change stands.
// So it is under a dev build, which leaves every launcher as it stands.
//
// `lym claude login [<account>]` and `lym claude run [<account>] [-- <args>]` start Claude on one account.
// The account is a letter or a number.
// A letter is the hub's and stands for this machine's number; a number names the account itself.
// The session runs in the foreground of the operator's terminal, and the verb exits with the session's exit code.
// It takes that terminal itself as its standard output, never the readable summary's writer,
// since Claude takes an output that is no terminal for its print mode.
// login starts an account with no login, and run passes the words after `--` to claude.
// Given no account, either verb lists the registered accounts and their hub letters on standard error.
// It then reads a letter or a number from standard input.
// The session is the operator's own, never an agent lym drives: its spawn and end are logged and it is waited on.
//
// The module is not standalone-capable.
package claudecli
