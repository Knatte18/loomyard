// Package sandboxcli is the `lym sandbox` verb: a run session drives a hub its own hub owns as a sandbox,
// and an orch of that hub defers a drift baseline there.
//
// `lym sandbox <shortname> <verb path> [<slug>] [<payload>] [flags]` reads its command line into a typed request.
// The request names one row of internal/sandboxhub's table.
// Outside a tent the verb takes the caller from its environment's strand name, as the verbs' own sandbox guards do.
// That is no boundary there.
// It judges the request with the table and the config write rules and runs the admitted row itself.
// Inside a tent it sends the request to the strand broker of its own hub's creel daemon.
// The broker places the caller by its pane's identity record.
// It judges the request with the same table and runs the row on the host.
// Either way the verb prints the child's standard output and standard error and exits with the child's status;
// a refusal prints the JSON error envelope, naming the way forward.
//
// A flag's value follows it as `--name=value` or as the next word, and a switch takes no value.
// Every word after `--` is a positional, so a payload opening with a dash follows it.
// `lym sandbox --help` prints the command's help, then every row of the table and the refused config writes.
package sandboxcli
