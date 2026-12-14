// Package viewcli is the CLI of `lym view` and its hub resolution.
// `lym view open` makes sure the machine's hub view server runs, hands it the hub it is run from and opens the browser.
// `lym view serve` is that server.
// Both take --dev for a server in dev mode, and open ends a running server of the other mode first.
// The package reads every hub on the machine and resolves each to the value the hub view's engine is handed.
// The hubs come from the machine record of hubs and from the hub paths handed to the server.
// Each hub carries a reader of its batten runs, which resolves the records from the hub's prime:
// a run's state and row, and its halt, parent asks, dobby notices, pull request and asking sessions.
// A pull request is read from the run's record alone, with no GitHub call.
package viewcli
