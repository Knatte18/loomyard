// Package viewcli is the CLI of `lym view` and its hub resolution.
// `lym view open` makes sure the machine's hub view server runs, hands it the hub it is run from and opens the browser.
// `lym view serve` is that server.
// The package reads every hub on the machine and resolves each to the value the hub view's engine is handed.
// The hubs come from the machine record of hubs and from the hub paths handed to the server.
package viewcli
