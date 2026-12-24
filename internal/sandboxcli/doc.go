// Package sandboxcli is the `lym sandbox` verb: a run session drives a hub its own hub owns as a sandbox,
// and an orch of that hub defers a drift baseline there.
//
// `lym sandbox <shortname> <verb path> [<slug>] [<payload>] [flags]` is a typed request
// for one row of a closed table of lym verbs.
// The verb takes the caller from its environment's strand name.
// That is no boundary.
// It runs a row that the table and the config write rules admit, and runs it itself.
// It prints the row's standard output and standard error and exits with its status;
// a refusal prints the JSON error envelope, naming the way forward.
//
// A flag's value follows it as `--name=value` or as the next word, and a switch takes no value.
// Every word after `--` is a positional, so a payload opening with a dash follows it.
// `lym sandbox --help` prints the command's help, then every row of the table and the refused config writes.
package sandboxcli
