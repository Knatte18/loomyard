// Package sandboxcli is the `lym sandbox` verb: a run session drives a hub its own hub owns as a sandbox.
//
// `lym sandbox <shortname> <verb path> [<slug>] [<payload>] [flags]` reads its command line into a typed request.
// The request names one row of internal/sandboxhub's table.
// The verb takes the caller from its environment's strand name, as the sandbox guards of the verbs themselves do.
// That is no boundary in a session outside a tent.
// It judges the request with the table and the config write rules and runs the admitted row itself.
// It prints the child's standard output and standard error and exits with the child's status;
// a refusal prints the JSON error envelope, naming the way forward.
//
// A flag's value follows it as `--name=value` or as the next word, and a switch takes no value.
// Every word after `--` is a positional, so a payload opening with a dash follows it.
// `lym sandbox --help` prints the command's help, then every row of the table and the refused config writes.
//
// Inside a tent the verb refuses: no tented session reaches a sandbox hub's files.
package sandboxcli
