// sshwords.go declares the words a peer's SSH login speaks: the farm modes its login runs and the commands served.
// It also declares the farm mode word the Windows script runs on the farm machine.

package peerengine

// FarmWatchMode is the farm mode word that shows what the machine's server runs for its peers, as in `lym farm watch`.
// The Windows script spells it and stays on the farm machine across builds, so it never changes.
const FarmWatchMode = "watch"

// FarmEntryMode is the farm mode word the farm user's login runs for a peer's session, as in `lym farm entry <peer>`.
const FarmEntryMode = "entry"

// FarmKeysMode is the farm mode word that prints the farm user's authorized keys, as in `lym farm keys <user>`.
// sshd runs it as its AuthorizedKeysCommand, given the user who logs in.
const FarmKeysMode = "keys"

// The commands the farm entry serves, each the first word of the command a peer's session asks for.
const (
	// EntryForward holds the session open for a reverse forward, and takes no argument.
	EntryForward = "forward"
	// EntryPort prints the loopback port pinned for the hub whose origin follows it.
	EntryPort = "port"
	// EntryStart reads a hub's handoff on stdin and starts or reaches the peer's farm server.
	EntryStart = "start"
	// EntryPackages prints which of the OS packages named after it the machine lacks.
	EntryPackages = "packages"
)

// The commands the sender's forced command `lym peer link <peer>` serves, each the first word of the command asked for.
const (
	// LinkHubs prints the hubs of the sender that a peer may link to.
	LinkHubs = "hubs"
	// LinkHub takes the short name of one such hub, prints its pairing and relays the session to its listener.
	LinkHub = "hub"
)

// OriginalCommandEnv is the environment variable sshd sets to the command the client asked for.
// A forced command runs in its place, and reads the asked command from here.
const OriginalCommandEnv = "SSH_ORIGINAL_COMMAND"

// ConnectionEnv is the environment variable sshd sets to the addresses and ports of the login's connection.
// A forced command that only a login may run checks that it is set.
const ConnectionEnv = "SSH_CONNECTION"
