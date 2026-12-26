// Package envconfig owns the hub-wide env.yaml:
// the environment variables lym exports to every process it starts for the hub.
//
// The module's one key, `env.vars`, maps a variable name to its value.
// It is a per-name map classified machine.
// The hub file in the board dir holds the values every machine shares.
// The never-tracked machine file `<BoltDir>/.lym/config/env.machine.yaml` holds this machine's own.
// The machine value wins name by name.
//
// Precedence, most specific first:
// a gate tier's or build's own `env`, or a Drift step's, then this module, then the environment lym inherits.
// A strand pane exports this module's variables over the session settings of the hub's language rows.
// The .NET build-server switches lym forces stay lym's own in gate runs and strand panes.
// A module variable of such a name is dropped there.
// A gate run also forces the switch that turns off the .NET SDK's workload update check, and a strand pane does not.
//
// A hub that holds no env.yaml is no error, so a hub not yet reconciled exports nothing.
// LoadConfig never resolves cwd itself: the caller hands it the directories (see PATTERN-cwd-resolution).
package envconfig
