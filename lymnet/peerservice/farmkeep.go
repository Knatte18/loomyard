// farmkeep.go keeps one farm connection open for each hub of this machine to each linked peer that farms for it.

package peerservice

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/peerengine"
)

// farmWaitFirst is the wait after a farm connection that lasted, and after a first failed try to open one.
// It doubles to farmwire.RedialBackoffCeiling while no connection lasts.
const farmWaitFirst = time.Second

// farmSettled is how long a farm connection lasts before its end counts as a loss and not as a failed try.
const farmSettled = farmwire.RedialBackoffCeiling

// farmMoveRecheck is the wait between two looks at a relayed farm connection that a direct link is to replace.
// The connection stays while a gate call uses it.
const farmMoveRecheck = 5 * time.Second

// farmTry paces the tries to open one farm connection, or one link through a relay.
type farmTry struct {
	// wait is the wait after the last try, and next when the next one may start.
	wait time.Duration
	next time.Time
	// opening says a try runs.
	opening bool
}

// failed sets the wait after a try that opened no connection that lasted.
func (t *farmTry) failed() {
	t.wait = min(max(2*t.wait, farmWaitFirst), farmwire.RedialBackoffCeiling)
	t.next = time.Now().Add(t.wait)
}

// start reports whether a try may start now, and then counts it as running.
// Otherwise it returns when the next one may, the zero time while one runs.
func (t *farmTry) start() (bool, time.Time) {
	switch {
	case t.opening:
		return false, time.Time{}
	case time.Now().Before(t.next):
		return false, t.next
	}
	t.opening = true
	return true, time.Time{}
}

// wakeFarms has the keeper look at the farm connections and the relayed links now.
func (d *Discovery) wakeFarms() {
	select {
	case d.farmWakes() <- struct{}{}:
	default:
	}
}

// farmWakes returns the channel wakeFarms sends on, made at first use.
func (d *Discovery) farmWakes() chan struct{} {
	d.farmMu.Lock()
	defer d.farmMu.Unlock()
	if d.farmWake == nil {
		d.farmWake = make(chan struct{}, 1)
	}
	return d.farmWake
}

// rereadFarmHubs has the keeper read this machine's hubs anew at its next look, and wakes it.
func (d *Discovery) rereadFarmHubs() {
	d.farmMu.Lock()
	d.farmHubsRead = false
	d.farmMu.Unlock()
	d.wakeFarms()
}

// settleFarm paces the next try of key after a farm connection that lasted for lasted, and wakes the keeper.
func (d *Discovery) settleFarm(key farmKey, lasted time.Duration) {
	d.farmMu.Lock()
	if try := d.farmTries[key]; try != nil {
		if lasted >= farmSettled {
			try.wait = 0
		}
		try.failed()
	}
	d.farmMu.Unlock()
	d.wakeFarms()
}

// keepFarms opens the farm connections this machine's hubs lack and the links relays offer it, until the loop ends.
// It looks at each wake and once the wait of a failed try has passed.
func (l *loop) keepFarms() {
	defer l.work.Done()
	wakes := l.discovery.farmWakes()
	for {
		var retry <-chan time.Time
		if next := earlier(l.openFarms(), l.openRelayed()); !next.IsZero() {
			retry = time.After(time.Until(next))
		}
		select {
		case <-l.ctx.Done():
			return
		case <-wakes:
		case <-retry:
		}
	}
}

// openFarms starts a try for each farm connection that is lacking and due.
// It returns when the next one is due, and the zero time when none waits.
// It starts none once the loop drains for a restart.
// A connection through a relay ends for one over a link that passes none, once no gate call uses it.
func (l *loop) openFarms() time.Time {
	d := l.discovery
	links := d.farmingLinks()
	if len(links) == 0 || d.draining.Load() {
		return time.Time{}
	}
	record, err := peerengine.ReadRecord(d.Dirs)
	if err != nil {
		d.warnOnce("record", "peerservice: the peer record is not read", err)
		return time.Time{}
	}
	hubs := d.farmHubs()

	var next time.Time
	d.farmMu.Lock()
	defer d.farmMu.Unlock()
	for _, open := range links {
		peer, held := heldPeer(record, open.peer, open.publicKey)
		if !held {
			continue
		}
		for _, hub := range hubs {
			key := farmKey{peer: peer.Name, origin: hub.Origin, hub: hub.Name}
			if carried := d.farms[key]; carried != nil {
				if carried.relayed && open.relay == "" && !d.moveFarm(hub, key, carried) {
					next = earlier(next, time.Now().Add(farmMoveRecheck))
				}
				continue
			}
			if !sendsTo(record, hub, peer) {
				continue
			}
			try := d.farmTries[key]
			if try == nil {
				try = &farmTry{}
				if d.farmTries == nil {
					d.farmTries = map[farmKey]*farmTry{}
				}
				d.farmTries[key] = try
			}
			if due, at := try.start(); due {
				l.work.Go(func() { l.tryFarm(open, peer, hub, key, try) })
			} else {
				next = earlier(next, at)
			}
		}
	}
	return next
}

// moveFarm ends carried, the farm connection of key through a relay, so that the next one takes the direct link.
// It reports false, and ends nothing, while a gate call of hub uses it.
func (d *Discovery) moveFarm(hub Hub, key farmKey, carried *farmConnection) bool {
	if hub.Calls != nil {
		calls, err := hub.Calls(key.peer)
		if err != nil {
			netlog.Debug("peerservice: a hub's gate calls are not counted, so its relayed farm connection stays", "hub", hub.Name, "err", err)
		}
		if err != nil || calls > 0 {
			return false
		}
	}
	d.linkWork.Go(carried.end)
	return true
}

// tryFarm tries once to open the farm connection of key, paces the next try and wakes the keeper.
func (l *loop) tryFarm(open *heldLink, peer peerengine.Peer, hub Hub, key farmKey, try *farmTry) {
	d := l.discovery
	asked, err := d.openFarm(l.ctx, open, peer, hub, key)
	d.farmMu.Lock()
	try.opening = false
	switch {
	case err != nil:
		try.failed()
	case asked:
		// The peer's session takes a while to open, and a second request would find it opening.
		try.next = time.Now().Add(farmwire.RedialBackoffCeiling)
	}
	d.farmMu.Unlock()
	d.wakeFarms()
}

// openFarm opens the farm connection of hub to peer, which the link open reaches.
// It reports true when it asked the peer to open it instead, since the peer alone holds a login between the two.
// A hub whose listener does not run gets none.
func (d *Discovery) openFarm(ctx context.Context, open *heldLink, peer peerengine.Peer, hub Hub, key farmKey) (asked bool, err error) {
	bounded, cancel := context.WithTimeout(ctx, exchangeBound)
	defer cancel()
	pairing := hub.pairing(peer.Name)
	local, err := hub.Listener.ConnectFarm(bounded, pairing)
	if err != nil {
		netlog.Debug("peerservice: a hub's farm listener takes no connection", "origin", hub.Origin, "hub", hub.Name, "err", err)
		return false, err
	}
	asks := open.ssh && peer.SSHLink.Destination == ""
	request := farmwire.PeerFarmRequest{Pairing: pairing, Dial: asks}
	if err := open.sendThroughWriter(bounded, farmwire.FramePeerFarmRequest, request); err != nil {
		_ = local.Close()
		return false, err
	}
	if asks {
		return true, local.Close()
	}
	if err := d.dialFarm(ctx, open, key, local); err != nil {
		_ = local.Close()
		d.warnOnce(key.warning(), "peerservice: a farm connection to a peer does not open", err)
		return false, fmt.Errorf("open a farm connection to peer %s: %w", peer.Name, err)
	}
	d.clearWarning(key.warning())
	return false, nil
}

// farmingLinks returns the open links whose peer hands farm connections to a farm server.
func (d *Discovery) farmingLinks() []*heldLink {
	d.linkMu.Lock()
	defer d.linkMu.Unlock()
	var links []*heldLink
	for _, open := range d.links {
		if open.latest().Farms {
			links = append(links, open)
		}
	}
	return links
}

// farmHubs returns this machine's hubs as last read, and reads them when a recheck or a kick came since.
func (d *Discovery) farmHubs() []Hub {
	d.farmMu.Lock()
	held, read := d.hubsHeld, d.farmHubsRead
	d.farmHubsRead = true
	d.farmMu.Unlock()
	if read {
		return held
	}
	hubs, err := d.Facts.Hubs()
	if err != nil {
		d.warnOnce("farm-hubs", "peerservice: this machine's hubs are not read, so none gets a new farm connection", err)
		return held
	}
	d.clearWarning("farm-hubs")
	d.farmMu.Lock()
	d.hubsHeld = hubs
	d.farmMu.Unlock()
	return hubs
}

// dialSSHFunc returns DialSSH, or a session of ssh when it is nil.
func (d *Discovery) dialSSHFunc() func(ctx context.Context, dirs peerengine.Dirs, peer peerengine.Peer) (net.Conn, error) {
	if d.DialSSH != nil {
		return d.DialSSH
	}
	return dialSSH
}
