// listener.go decides the farm listener's life.
// It decides whether a gate call may start the listener.
// It also decides whether the listen verb serves and whether a running listener drains.
// It decides as well what a replacing start does with the listener.

package farmcore

import "slices"

// ListenerFacts are the facts about a gate call that MayStartListener reads.
type ListenerFacts struct {
	// InHub says the call runs in a hub.
	InHub bool
	// Plain says the call runs in a plain git worktree of a hub's repository, whose tier runs stay on this machine.
	Plain bool
	// FarmEnabled says the hub's farm is turned on.
	FarmEnabled bool
	// Paired says the hub holds a farm token.
	Paired bool
}

// MayStartListener reports whether a gate call may start the hub's farm listener.
// Only a call in a hub's own worktree with the farm turned on and paired may.
func MayStartListener(facts ListenerFacts) bool {
	return facts.InHub && !facts.Plain && facts.FarmEnabled && facts.Paired
}

// ReplaceFacts are the facts about a hub's farm listener that ReplaceListener reads.
// Every field but FarmOn matters only with the farm on, and the listener's own only while it is live.
type ReplaceFacts struct {
	// FarmOn says the hub's farm is turned on and paired.
	FarmOn bool
	// Live says a listener is running and bound.
	Live bool
	// ServesConfig says the live listener serves the hub's token and the hub's live peers.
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
	// ListenTokenUnreadable says the farm token, which a pairing makes, cannot be read.
	ListenTokenUnreadable
	// ListenTokenInvalid says the farm token's file holds no token.
	ListenTokenInvalid
)

// ListenRefusal returns why `lym gate farm listen` does not serve, or ListenServes when it does.
// It serves only in a hub whose gate config is whole, with the farm turned on and the token readable.
// An empty config file loads as its template, which reads as the farm off, so it refuses rather than serve that.
func ListenRefusal(facts ListenFacts) ListenBar {
	switch {
	case !facts.InHub:
		return ListenOutsideHub
	case facts.ConfigEmpty:
		return ListenConfigEmpty
	case !facts.FarmEnabled:
		return ListenFarmOff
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
	// Peers are the hub's live peers as the config and the peer record name them now, in order.
	// BoundPeers are the ones whose farms the listener holds, empty when it holds any farm.
	Peers, BoundPeers []string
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
	// DrainPeerMoved says the live peers of the hub are other names, or in another order, than the listener holds.
	DrainPeerMoved
	// DrainTokenChanged says the farm token changed.
	DrainTokenChanged
	// DrainToolchainUnread says the anchor worktree resolves a toolchain the listener did not read as it started.
	DrainToolchainUnread
	// DrainToolchainMoved says the anchor worktree resolves its toolchain to another version than the one provisioned.
	DrainToolchainMoved
)

// ListenerDrain returns why a running farm listener drains, or DrainNone when it keeps serving.
// It drains once anything it serves under changes: its binary, the farm's switch, the hub's live peers, the token,
// or the toolchain the hub's anchor worktree resolves to.
// An anchor toolchain not read yet drains nothing.
// So does a hub with no live peer, whose calls send the farm no run.
func ListenerDrain(facts DrainFacts) Drain {
	switch {
	case facts.Replaced:
		return DrainReplaced
	case !facts.FarmEnabled:
		return DrainFarmOff
	case len(facts.Peers) > 0 && !slices.Equal(facts.Peers, facts.BoundPeers):
		return DrainPeerMoved
	case facts.TokenDigest != facts.BoundTokenDigest:
		return DrainTokenChanged
	case facts.Anchor.Language != "" && facts.Anchor != facts.Provisioned && facts.Provisioned.Version == "":
		return DrainToolchainUnread
	case facts.Anchor.Language != "" && facts.Anchor != facts.Provisioned:
		return DrainToolchainMoved
	}
	return DrainNone
}
