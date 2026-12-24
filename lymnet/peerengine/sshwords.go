// sshwords.go declares the words a peer's SSH login speaks: the farm modes its login runs and the commands served.
// It also declares the words the farm window's script runs on the farm machine.

package peerengine

// FarmWatchMode is the farm mode word of `lym farm watch`.
// Its view shows whether the machine's farm runs, which peers are connected and what it runs for them.
// The farm window's script spells it and stays on the farm machine across builds, so it never changes.
const FarmWatchMode = "watch"

// FarmWindowFlag follows FarmWatchMode in the farm window, whose first line then also says what closing it does.
// The farm window's script spells it and stays on the farm machine across builds, so it never changes.
const FarmWindowFlag = "-window"

// FarmWindowWarning is the sentence by which the farm window tells the operator what closing it does.
const FarmWindowWarning = "Keep this window open: closing it stops the farm."

// TailnetFeedMode is the farm mode word by which a Windows host hands its WSL distribution the tailnet status.
// The host's scheduled task spells it and stays on that host across builds, so it never changes.
const TailnetFeedMode = "tailnet-feed"

// FarmEntryMode is the farm mode word the farm user's login runs for a peer's session, as in `lym farm entry <peer>`.
const FarmEntryMode = "entry"

// FarmKeysMode is the farm mode word that prints the farm user's authorized keys, as in `lym farm keys <user>`.
// sshd runs it as its AuthorizedKeysCommand, given the user who logs in.
const FarmKeysMode = "keys"

// The commands the farm entry serves, each the first word of the command a peer's session asks for.
const (
	// EntryStart starts the machine's farm server unless one runs, and takes no argument.
	EntryStart = "start"
	// EntryPackages prints which of the OS packages named after it the machine lacks.
	EntryPackages = "packages"
)

// LinkPeer is the command that the forced command `lym peer link <peer>` serves.
// It relays the session to the running peer service, for a peer this machine admitted over SSH.
const LinkPeer = "peer"

// OriginalCommandEnv is the environment variable sshd sets to the command the client asked for.
// A forced command runs in its place, and reads the asked command from here.
const OriginalCommandEnv = "SSH_ORIGINAL_COMMAND"

// ConnectionEnv is the environment variable sshd sets to the addresses and ports of the login's connection.
// A forced command that only a login may run checks that it is set.
const ConnectionEnv = "SSH_CONNECTION"
