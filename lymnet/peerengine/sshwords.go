// sshwords.go declares the words of the SSH logins: the farm modes a login runs and the commands served.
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
// A script on the host spells it and stays there across builds, so it never changes.
const TailnetFeedMode = "tailnet-feed"

// LocalNetworkMode is the farm mode word by which a Windows host hands its WSL distribution the announcements it heard.
// The answer is the packet the host is to announce.
// A script on the host spells it and stays there across builds, so it never changes.
const LocalNetworkMode = "local-network"

// GamingMode is the farm mode word by which a Windows host says which listed program runs and reads what to look for.
// A script on the host spells it and stays there across builds, so it never changes.
const GamingMode = "gaming"

// GamingReportFlag follows GamingMode ahead of a report that also says what the host read of its CPUs.
// A script on the host spells it and stays there across builds, so it never changes.
const GamingReportFlag = "-report"

// GamingFollowMode is the farm mode word by which a Windows host learns at once that the operator chose anew.
// A script on the host spells it and stays there across builds, so it never changes.
const GamingFollowMode = "gaming-follow"

// FarmEntryMode is the farm mode word the farm user's login runs, as in `lym farm entry`.
const FarmEntryMode = "entry"

// FarmKeysMode is the farm mode word that prints the farm user's authorized keys, as in `lym farm keys <user>`.
// sshd runs it as its AuthorizedKeysCommand, given the user who logs in.
const FarmKeysMode = "keys"

// The commands the farm entry serves, each the whole command a login asks for.
const (
	// EntryStart starts the farm user's farm server unless one runs, and ends once a server serves.
	EntryStart = "start"
	// EntryStop stops the farm user's farm server, and ends once none runs.
	EntryStop = "stop"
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
