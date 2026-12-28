// `export_test.go` exposes the unexported types, constants and functions of the package, for tests only.

package slackengine

import (
	"context"
	"path/filepath"
	"time"

	"github.com/Knatte18/lymnet/peerengine"
)

// Floor and Ceiling are the shortest and longest wait between two passes of a relay.
// WakeFloor is the shortest time between the starts of two wakes of the wake loop.
const (
	Floor     = waitFloor
	Ceiling   = waitCeiling
	WakeFloor = wakeFloor
)

// Inbound is the unexported inbound read of the hub's channels.
type Inbound = inbound

// NewInbound builds an inbound read over the seams.
func NewInbound(geom Geometry, mailbox Mailbox, slack SlackClient, hub Hub, clock Clock, keeper *ChannelKeeper) *Inbound {
	return newInbound(geom, mailbox, slack, hub, clock, keeper)
}

// Start makes every open channel owe a read.
func (in *inbound) Start() { in.start() }

// Drain makes the reads the inbox's hints ask for.
func (in *inbound) Drain(ctx context.Context) (bool, error) { return in.drain(ctx) }

// RetryOwed makes each owed read whose time has come.
func (in *inbound) RetryOwed(ctx context.Context) bool { return in.retryOwed(ctx) }

// ReportDeploys posts the result of each released deploy that has ended.
func (in *inbound) ReportDeploys(ctx context.Context) error { return in.reportDeploys(ctx) }

// Outbound is the unexported outbound read.
type Outbound = outbound

// NewOutbound builds an outbound read over the seams, with a floor of its own.
func NewOutbound(geom Geometry, mailbox Mailbox, slack SlackClient, clock Clock, keeper *ChannelKeeper, hub Hub) *Outbound {
	return newOutbound(geom, mailbox, slack, clock, newSharedFloor(), keeper, hub)
}

// Read runs one outbound read and returns the wait before the next.
func (out *outbound) Read(ctx context.Context) (time.Duration, error) { return out.read(ctx) }

// BridgeSender is the unexported sender of machine mail to the bridge channels.
type BridgeSender = bridgeSender

// NewBridgeSender builds a bridge sender over the seams.
// Until a peer link is set, it reads an empty one.
func NewBridgeSender(geom Geometry, mailbox Mailbox, slack SlackClient, clock Clock, keeper *ChannelKeeper) *BridgeSender {
	return newBridgeSender(geom, mailbox, slack, clock, keeper, func() (peerengine.Dirs, error) {
		return peerengine.UserDirs(filepath.Join(filepath.Dir(geom.BridgePostsPath), "empty-peer-link")), nil
	})
}

// SetPeerDirs makes the sender read the peer link at dirs.
func (s *BridgeSender) SetPeerDirs(dirs peerengine.Dirs) {
	s.peerDirs = func() (peerengine.Dirs, error) { return dirs, nil }
}

// Send takes the machine mail creel holds and posts it, and reports whether it posted.
func (s *BridgeSender) Send(ctx context.Context) (bool, error) { return s.send(ctx) }

// SettleAccepted marks every accepted message in the post record as delivered.
func (s *BridgeSender) SettleAccepted() error { return s.settleAccepted() }

// BridgePoll is the unexported bridge poll.
type BridgePoll = bridgePoll

// NewBridgePoll builds a bridge poll that waits on clock.
func NewBridgePoll(clock Clock) *BridgePoll { return newBridgePoll(clock) }

// Run repeats round until ctx ends.
func (p *BridgePoll) Run(ctx context.Context, round func(ctx context.Context) bool) {
	p.run(ctx, round)
}

// Wake ends the poll's current wait at once.
func (p *BridgePoll) Wake() { p.wake() }

// BridgePollBase is the wait of the bridge poll after a round that posted or delivered something new.
const BridgePollBase = bridgePollBase

// BridgeResyncHint is the name of the hint that asks a relay to look for bridge channels its bridge map lacks.
const BridgeResyncHint = bridgeResyncHint

// BridgeReader is the unexported reader of the bridge channels.
type BridgeReader = bridgeReader

// NewBridgeReader builds a bridge reader over the seams.
func NewBridgeReader(geom Geometry, mailbox Mailbox, slack SlackClient, hub Hub, liveHubs LiveHubs, clock Clock, keeper *ChannelKeeper, in *Inbound) *BridgeReader {
	return newBridgeReader(geom, mailbox, slack, hub, liveHubs, clock, keeper, in)
}

// Read reads the open bridge channels of the bridge map and reports whether it delivered or handled anything.
func (r *BridgeReader) Read(ctx context.Context) (bool, error) { return r.read(ctx) }

// Resync finds the bridge channels the bridge map lacks.
func (r *BridgeReader) Resync(ctx context.Context) error { return r.resync(ctx) }

// Starter is the unexported starter of the relay.
type Starter = starter

// NewStarter builds a starter over fake seams.
func NewStarter(spawn func(geom Geometry, args []string, wait bool) error, clock Clock, pid func() int) Starter {
	return starter{spawn: spawn, clock: clock, pid: pid}
}

// Ensure starts the relay for primeName when it is down and a start is due, and returns the outcome.
func (s starter) Ensure(geom Geometry, primeName string, whileAway bool) (StartOutcome, error) {
	return s.ensure(geom, primeName, whileAway)
}

// SpawnRelay spawns the relay for primeName.
func (s starter) SpawnRelay(geom Geometry, primeName string) error {
	return s.spawnRelay(geom, primeName)
}

// UpdateRelayState applies mutate to the relay state under the record's lock.
func UpdateRelayState(geom Geometry, mutate func(*RelayState)) error {
	return updateRelayState(geom, mutate)
}

// RelayHealthyLifetime is the lifetime a spawned relay needs for its spawn to count as healthy.
const RelayHealthyLifetime = relayHealthyLifetime

// MaxStartFailures is how many young relays in a row end the starts made while the operator is away.
const MaxStartFailures = maxStartFailures

// The timings of the socket holder, and the name of the hint that asks a relay to read every channel.
const (
	PingInterval     = pingInterval
	PongTimeout      = pongTimeout
	EnvelopeLimit    = envelopeLimit
	ReconnectFloor   = reconnectFloor
	StableConnection = stableConnection
	ResyncHint       = resyncHint
)

// SocketHolder is the unexported holder of the machine's Socket Mode connection.
type SocketHolder = socketHolder

// NewSocketHolder builds a holder over the seams.
// A nil write keeps its default hint writer.
func NewSocketHolder(geom Geometry, dial Dialer, liveHubs LiveHubs, mailbox Mailbox, slack SlackClient, clock Clock, write func(Geometry, string) error) *SocketHolder {
	holder := newSocketHolder(geom, dial, liveHubs, mailbox, slack, clock)
	if write != nil {
		holder.write = write
	}
	return holder
}

// Run runs the holder until ctx ends.
func (h *socketHolder) Run(ctx context.Context) { h.run(ctx) }

// WriteHint writes the named hint into the hub's inbox.
func WriteHint(geom Geometry, name string) error { return writeHint(geom, name) }

// ChannelKeeper is the unexported keeper of a hub's Slack channels.
type ChannelKeeper = channelKeeper

// ErrChannelRefused is the error for a refused channel.
var ErrChannelRefused = errChannelRefused

// ErrForwardingOff is the error for an orch whose slack button is off and that holds no open channel.
var ErrForwardingOff = errForwardingOff

// NewChannelKeeper builds a keeper over the seams.
func NewChannelKeeper(geom Geometry, slack SlackClient, hub Hub, liveHubs LiveHubs, mailbox Mailbox, clock Clock) *ChannelKeeper {
	return newChannelKeeper(geom, slack, hub, liveHubs, mailbox, clock)
}

// Ensure ensures the orch's channel.
func (k *channelKeeper) Ensure(ctx context.Context, orch string) (ChannelEntry, error) {
	return k.ensure(ctx, orch)
}

// Join joins the orch's open channel.
func (k *channelKeeper) Join(ctx context.Context, orch string) error { return k.join(ctx, orch) }

// InviteOperators invites the setup's operator into every open channel that lacks the operator.
func (k *channelKeeper) InviteOperators(ctx context.Context) error { return k.inviteOperators(ctx) }

// Retire retires the channels of the beams the list does not name.
func (k *channelKeeper) Retire(ctx context.Context, beams []string, retryRefused bool) error {
	return k.retire(ctx, beams, retryRefused)
}
