// sshwords.go declares the words a peer's SSH login speaks: the farm entry's mode and the commands it serves.

package peerengine

// FarmEntryMode is the farm mode word the farm user's login runs for a peer's session, as in `lym farm entry <peer>`.
const FarmEntryMode = "entry"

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
