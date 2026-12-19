// listener.go decides the farm listener's life.
// It decides whether a gate call may start the listener or the farm's server.
// It decides too whether a gate call pairs its hub with the farm machine the calling machine is paired with.
// It also decides whether the listen verb serves and whether a running listener drains.
// It decides as well what a replacing start does with the listener.

package farmcore

import (
	"slices"
	"time"
)

// StartRetry is how long a gate call leaves the farm's server unstarted after an earlier gate call started it.
const StartRetry = time.Minute

// ListenerFacts are the facts about a gate call that MayStartListener reads.
type ListenerFacts struct {
	// InHub says the call runs in a hub.
	InHub bool
	// Plain says the call runs in a plain git worktree of a hub's repository, whose tier runs stay on this machine.
	Plain bool
	// FarmEnabled says the hub's farm is turned on.
	FarmEnabled bool
	// ListenSet says this machine names a listen address.
	ListenSet bool
}

// MayStartListener reports whether a gate call may start the hub's farm listener.
// Only a call in a hub's own worktree with the farm turned on and paired may.
func MayStartListener(facts ListenerFacts) bool {
	return facts.InHub && !facts.Plain && facts.FarmEnabled && facts.ListenSet
}

// JoinRetry is how long a gate call leaves its hub unpaired after an earlier gate call started the hub's pairing.
const JoinRetry = 10 * time.Minute

// MayJoinFarm reports whether a gate call may pair its hub with the farm machine the calling machine is paired with.
// Only a call in a hub's own worktree with the farm turned on and no listen address, which a pairing writes, may.
func MayJoinFarm(facts ListenerFacts) bool {
	return facts.InHub && !facts.Plain && facts.FarmEnabled && !facts.ListenSet
}

// JoinFacts are the facts about the calling machine's farm pairing and the hub's last pairing that JoinDue reads.
type JoinFacts struct {
	// MachinePaired says the hub has a machine to pair with:
	// its chosen peer, which names a destination unless it serves as its own user and dials in,
	// or the one farm machine paired with the calling machine that lists a paired hub.
	MachinePaired bool
	// SinceLastJoin is how long ago a gate call last started the hub's pairing.
	SinceLastJoin time.Duration
}

// JoinDue reports whether a gate call that MayJoinFarm admits starts its hub's pairing.
// The hub must have a machine to pair with.
// It is its chosen peer, whether that peer names a destination or dials this machine itself.
// Failing that, it is the one farm machine paired with the calling machine.
// That machine must name its SSH destination and list a paired hub.
// The last pairing a gate call started must lie JoinRetry or more back.
func JoinDue(facts JoinFacts) bool {
	return facts.MachinePaired && facts.SinceLastJoin >= JoinRetry
}

// StartFacts are the facts about the farm listener and the last start of the farm's server that StartDue reads.
type StartFacts struct {
	// Live says the listener is running and bound.
	Live bool
	// FarmConnected says a farm is connected to it.
	FarmConnected bool
	// Draining says it drains.
	Draining bool
	// Redialing says it expects a farm it lost to dial again.
	Redialing bool
	// SinceLastStart is how long ago a gate call last started the farm's server.
	SinceLastStart time.Duration
}

// StartDue reports whether a gate call starts the farm's server over SSH.
// The listener must be live with no farm, neither draining nor expecting a lost farm to dial again,
// and the last start must lie StartRetry or more back.
func StartDue(facts StartFacts) bool {
	return facts.Live && !facts.FarmConnected && !facts.Draining && !facts.Redialing && facts.SinceLastStart >= StartRetry
}

// ReplaceFacts are the facts about a hub's farm listener that ReplaceListener reads.
// Every field but FarmOn matters only with the farm on, and the listener's own only while it is live.
type ReplaceFacts struct {
	// FarmOn says the hub's farm is turned on and paired.
	FarmOn bool
	// Live says a listener is running and bound.
	Live bool
	// ServesConfig says the live listener serves the configured address, token and SSH forward.
	ServesConfig bool
	// RecordedBinary is the SHA-256 the live listener records of the lym binary it runs, empty when it records none.
	RecordedBinary string
	// InstalledBinary is the SHA-256 of the installed lym binary.
	InstalledBinary string
	// ActiveRuns is how many runs the live listener relays.
	ActiveRuns int
	// AwaitsOwnRelease says the live listener records a farm that lacks only a release of this machine's own lym.
	AwaitsOwnRelease bool
}

// Replace is what a replacing start of the farm listener does.
type Replace int

// The decisions of a replacing start.
const (
	// ReplaceNothing starts and ends nothing, since the farm is off.
	ReplaceNothing Replace = iota
	// ReplaceStart is an ordinary start, which starts a listener only when none is live.
	ReplaceStart
	// ReplaceEndAndStart ends the live listener and starts another.
	ReplaceEndAndStart
	// ReplaceLeave leaves the live listener as it is and starts none.
	ReplaceLeave
)

// ReplaceListener returns what a replacing start of a hub's farm listener does.
// A live listener is replaced when it runs another binary than the installed one or serves another config.
// So is one that records a farm awaiting a release of this machine's own lym.
// A listener offers a farm the held release only when the farm connects.
// One with an active run is left instead, so no run in flight is cut.
func ReplaceListener(facts ReplaceFacts) Replace {
	switch {
	case !facts.FarmOn:
		return ReplaceNothing
	case !facts.Live, facts.ServesConfig && facts.RecordedBinary == facts.InstalledBinary && !facts.AwaitsOwnRelease:
		return ReplaceStart
	case facts.ActiveRuns > 0:
		return ReplaceLeave
	}
	return ReplaceEndAndStart
}

// TokenState is what a read of the hub's farm token found.
type TokenState int

// The states of a farm token read.
const (
	// TokenValid is a file that holds a token.
	TokenValid TokenState = iota
	// TokenUnreadable is a file that cannot be read, a missing one among them.
	TokenUnreadable
	// TokenInvalid is a file that holds no token.
	TokenInvalid
)

// ListenFacts are the facts about the hub that ListenRefusal reads.
type ListenFacts struct {
	// InHub says the working directory lies in a hub; the other facts are read only when it does.
	InHub bool
	// ConfigEmpty says a gate config file is empty, as while it is being written.
	ConfigEmpty bool
	// FarmEnabled says the hub's farm is turned on.
	FarmEnabled bool
	// ListenSet says this machine names a listen address.
	ListenSet bool
	// ForwardUnset says the farm reaches the listener through an SSH session.
	// It says too that this machine names no SSH destination and no peer of the hub is live.
	ForwardUnset bool
	// Token is what the read of the hub's farm token found.
	Token TokenState
}

// ListenBar names why `lym gate farm listen` does not serve.
type ListenBar int

// The listen bars, in the order ListenRefusal checks them.
const (
	// ListenServes lets the listener serve.
	ListenServes ListenBar = iota
	// ListenOutsideHub says the working directory lies in no hub.
	ListenOutsideHub
	// ListenConfigEmpty says a gate config file is empty.
	ListenConfigEmpty
	// ListenFarmOff says the hub's farm is turned off.
	ListenFarmOff
	// ListenUnpaired says this machine names no listen address, which a pairing writes.
	ListenUnpaired
	// ListenForwardUnset says the farm is to reach the listener over SSH.
	// It says too that this machine names no SSH destination and has no live peer.
	ListenForwardUnset
	// ListenTokenUnreadable says the farm token cannot be read.
	ListenTokenUnreadable
	// ListenTokenInvalid says the farm token's file holds no token.
	ListenTokenInvalid
)

// ListenRefusal returns why `lym gate farm listen` does not serve, or ListenServes when it does.
// It serves only in a hub whose gate config is whole, with the farm turned on and paired and the token readable.
// A farm that reaches the listener over SSH needs a live peer or the SSH destination too.
// An empty config file loads as its template, which reads as the farm off, so it refuses rather than serve that.
func ListenRefusal(facts ListenFacts) ListenBar {
	switch {
	case !facts.InHub:
		return ListenOutsideHub
	case facts.ConfigEmpty:
		return ListenConfigEmpty
	case !facts.FarmEnabled:
		return ListenFarmOff
	case !facts.ListenSet:
		return ListenUnpaired
	case facts.ForwardUnset:
		return ListenForwardUnset
	case facts.Token == TokenUnreadable:
		return ListenTokenUnreadable
	case facts.Token == TokenInvalid:
		return ListenTokenInvalid
	}
	return ListenServes
}

// Toolchain is a toolchain the listener provisions the farm with: its language and the version its command prints.
type Toolchain struct {
	Language string
	Version  string
}

// DrainFacts are the facts about a running listener and the hub as it reads now that ListenerDrain reads.
type DrainFacts struct {
	// Replaced says the listener's lym binary changed on disk.
	Replaced bool
	// FarmEnabled says the hub's farm is turned on now.
	FarmEnabled bool
	// Listen is the listen address the config names now, and Bound the one the listener serves.
	Listen, Bound string
	// Links are the links of the hub's live peers as the config and the peer record name them now, in order.
	// BoundLinks are the ones the listener keeps, empty when it holds any farm.
	Links, BoundLinks []PeerLink
	// BoundTokenDigest is the digest of the token the listener serves, and TokenDigest that of the one on disk now.
	BoundTokenDigest, TokenDigest string
	// Provisioned is the toolchain the listener provisions; one of no version was not read as it started.
	Provisioned Toolchain
	// Anchor is the toolchain the hub's anchor worktree resolves to now; one of no language is not read yet.
	Anchor Toolchain
}

// Drain names why a running farm listener drains.
type Drain int

// The drains, in the order ListenerDrain checks them.
const (
	// DrainNone keeps the listener serving.
	DrainNone Drain = iota
	// DrainReplaced says the listener's lym binary was replaced.
	DrainReplaced
	// DrainFarmOff says the hub's farm was turned off.
	DrainFarmOff
	// DrainListenMoved says the config names another listen address.
	DrainListenMoved
	// DrainPeerMoved says the live peers of the hub are other names, or in another order, than the listener holds.
	DrainPeerMoved
	// DrainForwardMoved says the same peers now have another SSH session, or none, to carry their farms' connections.
	DrainForwardMoved
	// DrainTokenChanged says the farm token changed.
	DrainTokenChanged
	// DrainToolchainUnread says the anchor worktree resolves a toolchain the listener did not read as it started.
	DrainToolchainUnread
	// DrainToolchainMoved says the anchor worktree resolves its toolchain to another version than the one provisioned.
	DrainToolchainMoved
)

// ListenerDrain returns why a running farm listener drains, or DrainNone when it keeps serving.
// It drains once anything it serves under changes: its binary, the farm's config, the token,
// or the toolchain the hub's anchor worktree resolves to.
// The farm's config covers its listen address and the hub's live peers.
// It covers the SSH session that carries each one's connection too.
// Other names or another order of live peers drain as DrainPeerMoved.
// The same names with another destination drain as DrainForwardMoved.
// An anchor toolchain not read yet drains nothing.
// So does a hub with no live peer, whose calls send the farm no run.
func ListenerDrain(facts DrainFacts) Drain {
	switch {
	case facts.Replaced:
		return DrainReplaced
	case !facts.FarmEnabled:
		return DrainFarmOff
	case facts.Listen != facts.Bound:
		return DrainListenMoved
	case len(facts.Links) > 0 && !slices.EqualFunc(facts.Links, facts.BoundLinks, func(link, bound PeerLink) bool { return link.Peer == bound.Peer }):
		return DrainPeerMoved
	case len(facts.Links) > 0 && !slices.Equal(facts.Links, facts.BoundLinks):
		return DrainForwardMoved
	case facts.TokenDigest != facts.BoundTokenDigest:
		return DrainTokenChanged
	case facts.Anchor.Language != "" && facts.Anchor != facts.Provisioned && facts.Provisioned.Version == "":
		return DrainToolchainUnread
	case facts.Anchor.Language != "" && facts.Anchor != facts.Provisioned:
		return DrainToolchainMoved
	}
	return DrainNone
}
