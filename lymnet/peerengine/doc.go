// doc.go carries the package-level doc comment for lymnet/peerengine.

// Package peerengine keeps a machine's record of the peers it is linked with.
// A peer is a machine approved on both sides: a machine runs another machine's work only while each names the other.
//
// The record lives in one machine-wide file under the per-user lym state directory.
// The caller hands that directory in.
// Per peer it holds the peer's offer facts and the name of this machine's key for that peer.
// It also holds the hubs this machine accepts from the peer, with a loopback port pinned for each, and the slot cap.
// It also holds the switch that stops this machine taking new work and the serving mode.
// It also holds the language rows kept off this machine, whose gates never run here for its own hubs or its peers'.
// SetKeptOff keeps a row off or lets it run again, and the policy carries the same rows.
// Ports are pinned from one range, lowest free first, distinct across every peer.
//
// An offer token carries the public facts a machine needs to approve another.
// Those are its name, its public key for that peer, its SSH destination, the release key it trusts and its serving mode.
// It holds no secret and grants nothing until the receiving machine approves it.
//
// The policy file is what a serving process reads to decide which peer it takes work from.
// Every change to the record rewrites it in the same locked step, where the machine keeps one apart from the record.
// A machine that serves under its own user reads the record itself as the policy.
//
// On a machine with the farm user, every locked change of the record raises the record's setup revision.
// The same step rewrites the peer setup script beside the record.
// The script comes from the policy, the peers' keys and the destination the offers name.
// The operator runs that script as root.
// It also makes the directory the farm user's server keeps its status record in.
// Its last step writes the revision it carries into the policy directory.
// A revoked peer's key lines still let it listen on its ports, which are freed only for a revision the script reached.
//
// On a farm-user machine a peer's SSH login runs one forced command, the farm user's login that LoginScript renders.
// The setup script writes it owned by root, with the release key the machine trusts in it.
// A login that asks for ReleaseInstallWord installs the release WriteReleasePayload writes on its stdin, and runs no lym.
// Any other goes to `lym farm entry <peer>`, which serves the command the peer asked for.
// FarmEntryMode, the command words and OriginalCommandEnv are declared here.
// The sender, the serving machine's setup script and the entry all spell them.
// SSHCommand builds every sender's login to a peer.
// It offers this machine's key for that peer alone and asks for those words.
//
// An own-user runner's key on a sender runs `lym peer link <peer>`, which serves LinkHubs and LinkHub.
// The commands and ConnectionEnv, which only a login sets, are declared here.
// SyncLinkLine keeps that key's line in the operator's own authorized keys file matching the record.
// There is one line for each own-user peer.
// It works under a lock of its own beside the record, and leaves every other line of the file as it is.
//
// Hubs of one machine that name one origin share the port a peer pins for it.
// ClaimForward takes this machine's one claim on that port.
// The claim is a lock file with a record of the hub that holds it, under a directory of the peers directory.
package peerengine
