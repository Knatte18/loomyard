// Package shortcutcli mounts the operator shortcuts, such as `lym a` and `lym s`, declared in one embedded file.
//
// # The file
//
// shortcuts.yaml maps a shortcut name to one argv, a list of words, or to a list of argvs run in order.
// An argv names lym words only, never a shell string.
// The file is embedded in the binary, so a shortcut is added only by a commit to it;
// no hub, repo or user can add or change one.
// Any other shape of a value is a parse error naming the shortcut.
// Parsing rejects neither an empty argv nor an unknown command;
// the guard in `cmd/lym` checks the shipped file against the real root.
//
// # Mount
//
// `newRoot` in `cmd/lym` calls Mount,
// so every root it builds, the fresh roots a shortcut runs its argvs on included, carries the same shortcuts.
// Mount adds one root command per shortcut under the group GroupID, which cobra lists as `Shortcuts:` in `lym --help`.
// A file that does not parse logs one Warn and mounts nothing.
// Shortcuts are not modules: they have no `Command()`, and the module guards in `cmd/lym` skip their group.
//
// # Words
//
// A shortcut command takes every word as given, since its flag parsing is off, and routes them itself:
//
//   - A verbosity word (`-v`, `-vv`, `--verbose`, `--verbose=<n>`) goes to the front of every argv.
//   - A word that raises help (`-h`, `--help`, `--json`, `--json=true`, a shorthand run holding `h`)
//     prints the shortcut's own help, as JSON under json, and runs nothing.
//     A false-valued one (`--json=false`, `--help=false`) is dropped, and the argvs run.
//   - Every other word, and everything after `--`, goes to the end of the last argv that runs.
//
// A word a global flag spells with a value its parser refuses, such as `--json=bogus`, is not a global word.
// It goes to the last argv, and that root refuses it after the earlier argvs ran, as typing the commands in turn would.
//
// # Dispatch
//
// Mount takes a predicate that tells which argvs a shortcut runs, asked when it runs.
// `cmd/lym` keeps every argv, but over an area hub its process is outside only those lym runs there,
// so `lym s` from a host shell starts the beam inside the area and attaches, leaving its adopt out.
// Each argv that runs, runs in order on a fresh root from `newRoot`, in the shortcut's own context.
// That context carries the cwd the outer root was given, so the shortcut resolves no cwd itself.
// A non-zero exit code stops the sequence and becomes the shortcut's own;
// the inner root already printed its envelope, so the shortcut prints nothing.
// Every argv runs through a full root with its own pre-run, refusals and pause holds.
// A shortcut therefore adds no path past any command's guard.
package shortcutcli
