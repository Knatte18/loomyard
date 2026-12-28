// channel.go holds the named channels a link to a farm carries for its consumers:
// what a channel is, what it may do with a link, and when a held link opens its channels.

package farmlisten

import (
	"fmt"
	"slices"
	"sync"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
)

// Channel is one consumer of the links to the farms: it takes the frame types it names from a link's peer.
// A later consumer adds a channel with a name and frame types of its own, numbered from 64 up.
type Channel struct {
	// Name names the consumer in the listener's log and is unique among the listener's channels.
	Name string
	// Frames are the frame types the channel takes, none of which another channel or the listener itself reads.
	Frames []farmwire.FrameType
	// Open is called once a farm of this protocol version is held and is sent no update, with the farm's Hello.
	// It runs aside from the connection's reader, in a goroutine of its own.
	Open func(link *HeldLink, hello farmwire.Hello)
	// Receive is called with each frame of Frames, from the connection's reader, so it must not block.
	// It may come before Open, or on a link Open is never called for.
	Receive func(link *HeldLink, frame farmwire.Frame)
}

// HeldLink is what a channel may do with the link to one held farm.
type HeldLink struct {
	machine string
	conn    *farmwire.Conn
	report  func(ready bool, down string)

	// mu guards withheld.
	mu sync.Mutex
	// withheld are the toolchains, by version alone, that no run on the farm may name.
	withheld []farmwire.Toolchain
}

// NewHeldLink returns the link to the farm on machine over conn, whose Report calls report.
func NewHeldLink(machine string, conn *farmwire.Conn, report func(ready bool, down string)) *HeldLink {
	return &HeldLink{machine: machine, conn: conn, report: report}
}

// Machine returns the name of the farm's machine.
func (l *HeldLink) Machine() string {
	return l.machine
}

// Conn returns the link's connection, over which a channel sends and which it may close.
func (l *HeldLink) Conn() *farmwire.Conn {
	return l.conn
}

// Report records whether the peer's farm is ready for runs, or why it is down.
func (l *HeldLink) Report(ready bool, down string) {
	l.report(ready, down)
}

// Withhold keeps the runs of toolchain's language at its version off the farm, which was sent no distribution of it.
// It is safe for concurrent use.
func (l *HeldLink) Withhold(toolchain farmwire.Toolchain) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.withheld = append(l.withheld, toolchain.VersionOnly())
}

// Withholds reports whether a run naming toolchain is kept off the farm.
// One that names no version is kept off once any version of its language is withheld.
// It is safe for concurrent use.
func (l *HeldLink) Withholds(toolchain farmwire.Toolchain) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.ContainsFunc(l.withheld, func(withheld farmwire.Toolchain) bool {
		return withheld.Language == toolchain.Language && (toolchain.Version == "" || withheld.Version == toolchain.Version)
	})
}

// listenerFrames are the frame types the listener reads from a farm itself.
var listenerFrames = []farmwire.FrameType{
	farmwire.FrameHello, farmwire.FrameHeartbeat, farmwire.FrameRunData, farmwire.FrameRunEnd,
	farmwire.FrameLeaseAnswer, farmwire.FrameQueueReport, farmwire.FrameProvisionState, farmwire.FrameResultsChunk,
	farmwire.FrameWrittenChunk, farmwire.FrameReleaseOffer, farmwire.FrameReleaseChunk,
}

// checkChannels returns an error for two channels of one name.
// It also returns one for a frame type claimed twice or read by the listener.
func checkChannels(channels []Channel) error {
	named := map[string]bool{}
	claimedBy := map[farmwire.FrameType]string{}
	for _, channel := range channels {
		if named[channel.Name] {
			return fmt.Errorf("farmlisten: two channels are named %q", channel.Name)
		}
		named[channel.Name] = true
		for _, frameType := range channel.Frames {
			if slices.Contains(listenerFrames, frameType) {
				return fmt.Errorf("farmlisten: the channel %q claims frame type %d, which the listener reads itself", channel.Name, frameType)
			}
			if other, claimed := claimedBy[frameType]; claimed {
				return fmt.Errorf("farmlisten: the channels %q and %q both claim frame type %d", other, channel.Name, frameType)
			}
			claimedBy[frameType] = channel.Name
		}
	}
	return nil
}

// openChannels opens every channel on held's link, whose farm's Hello was hello, and returns once each Open has.
// A farm that is pushed a release, or whose build differs from this hub's lym, opens none,
// and the leases that wait on it are refused with the cause it names.
// A farm of another protocol version opens none either, since every run on it is refused.
func (h *hub) openChannels(held *heldFarm, hello farmwire.Hello) {
	if h.update(held, hello) {
		// A lease relayed before the cause was recorded waits on a farm that grants nothing without a Provision.
		h.mu.Lock()
		defer h.mu.Unlock()
		refusal := causeRefusal(held.farm)
		if refusal == "" {
			return
		}
		for _, relay := range held.relays {
			select {
			case relay.answer <- farmwire.LeaseAnswer{RunID: relay.id, Machine: held.farm.Machine, Refusal: refusal}:
			default:
			}
		}
		return
	}
	if hello.Protocol != farmwire.ProtocolVersion {
		return
	}
	var opening sync.WaitGroup
	defer opening.Wait()
	for _, channel := range h.opts.Channels {
		netlog.Debug("farmlisten: opening a channel of a farm's link", "channel", channel.Name, "machine", held.handle.Machine())
		opening.Go(func() { channel.Open(held.handle, hello) })
	}
}
