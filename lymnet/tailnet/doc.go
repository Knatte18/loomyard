// doc.go carries the package-level doc comment for lymnet/tailnet and the source of its recording.

// Package tailnet reads the machine's tailnet from the `tailscale` program and decides which peers discovery may use.
// It is the one package that reaches `tailscale`.
//
// Read returns a Status of this machine and its peers from `tailscale status --json`,
// and Parse returns one from the output of that command.
// Installed reports whether the program is there to run.
//
// A machine that cannot run it can be handed the status of its host instead.
// WriteFeed keeps one such status in a file, and ReadFeed reads it back while it is at most three minutes old.
// Reader chooses between the program and the file.
//
// Discovers, Dials, Admits and NodeAt are pure decisions over a Status.
// Each node carries its stable id,
// so a peer can be recorded as that node and recognised after its name or addresses change.
// Discovery runs only on an untagged machine.
// It dials only online untagged peers of the machine's own user.
// It answers only an address that an untagged peer of that user holds.
// A tagged node's user names whoever created the node, not the identity it runs as.
// A tagged peer is therefore never trusted by user.
//
// testdata/status.json is a recording of `tailscale status --json`.
// It holds the output's `Version`, `Self` and `Peer`.
// Each node is cut to its `HostName`, `TailscaleIPs`, `UserID`, `Tags` and `Online`.
// It was cut on 2026-12-18 from the output of tailscale 1.106.4 on a machine whose tailnet holds one other node.
// The `ID` of each node was added afterwards: its value is invented, in the shape tailscale prints.
// That tailnet holds no tagged node and no node of another user.
// The tag and user decisions are therefore tested over built Status values.
package tailnet
