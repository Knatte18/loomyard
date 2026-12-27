// Package viewcli is the CLI of `lym view` and its hub resolution.
// `lym view open` makes sure the machine's hub view server runs, hands it the hub it is run from and opens the browser.
// Open does that for a caller that names the layout the browser lands on.
// `lym view serve` is that server.
// Both take --dev for a server in dev mode, and open ends a running server of the other mode first.
// The package reads every hub on the machine and resolves each to the value the hub view shows.
// The hubs come from the machine record of hubs and from the hub paths handed to the server.
// Each hub carries a reader of the batten runs of its prime:
// a run's state, row, history, recipe and rows.
// It also reads a run's halt, parent asks, dobby notices, pull request and asking sessions.
// It says why a run's state refuses a verb such as a resume.
// Each hub also carries a reader of a run's tracked records, read from its task worktree.
// A pull request is read from the run's record alone, with no GitHub call.
// Each hub also carries a reader of the level of its prime and of each local beam with an orch of its own.
// The level follows from the worktree's auto and the operator's away, each set there or inherited.
// A setter writes the auto of any of them, and nothing here writes the away.
// Each hub also carries a reader of its farm.
// The reader lists this machine's peers, each with whether it farms for this machine and this machine for it.
// It also says of each peer whether it may send runs here, and whether it is linked now, which way and with mail.
// Each hub also carries an opener of its board, under the hub's board config and with no strand name.
package viewcli
