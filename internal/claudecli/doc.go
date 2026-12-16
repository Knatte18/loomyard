// Package claudecli builds the `lym claude` group.
// It holds the account verbs, the operator's own sessions and the status line verb.
// The package reaches the provider only through shuttleengines.AccountKeeper.
//
// `account set <account>` and `account show` run from a worktree of a hub.
// Each refuses anywhere else, naming that accounts belong to a hub.
// Their keeper is built over the worktree's config directories and the worktree geometry hubgeom tells.
// `set` and `show` carry the operator audience and print their result in the standard envelope.
// `set` takes `auto` or a letter of the hub.
// In a task worktree it writes the worktree's row only, and takes effect at the worktree's next launch.
// In the prime or a beam it writes beam.account in the worktree's beam.yaml through the config verb, which commits it.
// It refuses a worktree whose local override file holds a key it would write, which would win over that write.
// When that worktree's own files set no beam.task_account, it first writes there the account its tasks resolved to.
// It reads that account through dobbyengine's lookup, and writing it lets the tasks keep their account.
// It then starts the orch's relaunch through orchcli.StartAccountMove and returns.
// The relaunch waits for the calling session to exit, which is the orch itself when the orch runs the verb.
// It refuses a session whose strand name carries a task's slug with a role other than orch.
// The name is read from agentname.StrandNameEnv.
// The refusal names the operator's or the hub orch's `env -C <worktree>` route.
// It reports what it wrote under `set`, with when it takes effect.
// `show` reports its lines under `lines`; with `--explain` they are the machine's latest account picks, newest first.
// `statusline <account>` runs anywhere, since an account's usage is the machine's.
// It takes a registered account number, or the `default` a session an older build launched names.
// Its `--kind`, `--model`, `--launch` and `--activity` flags name the launch it stamps in the machine's session ledger,
// and it passes the hub the working directory lies in, or none outside every hub.
// It is hidden, carries the internal audience, and reads the provider's status line payload on standard input.
// It carries the stencil seed skip, since it reads no stencils, and resolves the working directory once.
// It prints one short line to standard output for the provider to show, and a refusal goes through output.Err.
//
// The machine-wide verbs run anywhere; in a worktree of a hub their keeper reads that hub's claude.yaml.
// `lym claude account register <n>` and `unregister <n>` change the machine-wide registry.
// Each adds or removes the account's desktop launcher through internal/desktoplauncher.
// A launcher that does not write or go is a warning in the envelope, and the registry change stands.
// `lym claude login [<account>]` and `lym claude run [<account>] [-- <args>]` start Claude on one account.
// The account is a letter or a number.
// A letter is the hub's, resolved to this machine's number through the keeper; a number names the account itself.
// The session runs in the foreground of the operator's terminal, and the verb exits with the session's exit code.
// It takes that terminal itself as its standard output, never the readable summary's writer.
// Claude takes an output that is no terminal for its print mode.
// login starts an account with no login; run refuses one, and passes the words after `--` to claude.
// While tenting is on for the working directory's worktree, run's session starts under `lym tenter run`.
// It runs there on the account's confined config directory, which holds a stand-in login.
// A run asked for from inside a tent is then refused, since that login is out of reach there.
// With no tenter to run it starts without tenter after a warning.
// login always starts outside tenter, since the login it stores belongs in the account's own directory.
// In a hub it reads the policy in `_tenter/` in the Bolt checkout that every agent of the hub reads.
// This machine's paths fill the placeholders that policy declares.
// A policy lym cannot read or resolve refuses the start.
// So does a shuttle config that does not load, since the switch may be on in the hub's default layer.
// Under tenter, Claude is looked up on the operator's PATH,
// and its account's variables are set through `env`, which the policy must let the session run.
// Given no account, either verb lists the registered accounts and their hub letters on standard error.
// It then reads a letter or a number from standard input.
// It refuses a standard input that is no terminal, naming the forms that pass an account.
// The session is the operator's own, never an agent lym drives: its spawn and end are logged and it is waited on.
// The module is not standalone-capable, so internal/cliwire does not serve it.
package claudecli
