// Package viewcli is the CLI of `lym view` and its hub resolution.
// `lym view open` makes sure the machine's hub view server runs, hands it the hub it is run from and opens the browser.
// Open does that for a caller that names the layout the browser lands on, such as the board's own open.
// `lym view serve` is that server.
// Both take --dev for a server in dev mode, and open ends a running server of the other mode first.
// The package reads every hub on the machine and resolves each to the value the hub view's engine is handed.
// The hubs come from the machine record of hubs and from the hub paths handed to the server.
// Each hub carries a reader of its batten runs, which resolves the records from the hub's prime:
// a run's state, row, history, recipe and rows.
// It also reads a run's halt, parent asks, dobby notices, pull request and asking sessions.
// It says why a run's state refuses a verb such as a resume.
// Each hub also carries a reader of a run's tracked records, read from its task worktree.
// A pull request is read from the run's record alone, with no GitHub call.
// Each hub also carries a reader of its farm.
// The reader lists this machine's peers, each with whether it farms for this machine and this machine for it.
// Each hub also carries an opener of its board, built from the hub's board config with no strand name.
// A hub also carries a reader of its costs, which runs the cost report of its prime.
// One cache of the server keeps each answer for a short while per hub and window.
// The report asks origin for archive tags and walks the window's history.
// A run's record says whether one of its sessions still lives.
package viewcli
