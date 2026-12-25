// servedhub.go holds what the server keeps of one hub of a peer, and serves the hub's farm connection.

package farmserve

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"sync"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
)

// servedHub is one hub of a peer, whose farm connections the server serves one at a time.
type servedHub struct {
	opts Options
	// hub is the hub's short name, and key its `<peer>/<hub>`, which names its caller.
	hub, key string

	// sched hands out the farm's slots, which every hub's runs share.
	sched *scheduler
	// machine is the farm machine's provisioning, which every hub shares.
	machine *machine
	// updates takes the updates of every hub's caller.
	updates *updater
	// links is told of each connection served, which every hub shares.
	links *peerLinks
	// root holds the run directories; nil when the server has none,
	// and then sched grants nothing.
	root *ramRoot
	// trees is the hub's store of tree objects in root; nil when root is.
	trees *treeStore
	// builds is the hub's kept builds in root; nil when root is.
	builds *buildStore

	// serving is held while a connection is served, and guards connections and proofWarned.
	serving sync.Mutex
	// connections counts the connections served.
	connections int
	// proofWarned is set once a failed proof was warned about, until a handshake completes.
	proofWarned bool
	// running counts the goroutines of the connections' runs, which may outlast their connection.
	running sync.WaitGroup

	// mu guards the fields below.
	mu sync.Mutex
	// pairing is that of the connection served now, or of the last one.
	pairing farmwire.Pairing
	// newest is the connection that arrived last, nil before the first.
	newest net.Conn
	// named are the packages the caller's last Provision asked for, its language's own included.
	// The next Hello reports on them.
	named []string
}

// hubOf returns what the server keeps of pairing's hub, made at the hub's first connection.
// It shares the server's slots, RAM root, provisioning, updates and record of connected peers with every other hub.
func (s *server) hubOf(pairing farmwire.Pairing) *servedHub {
	key := pairingKey(pairing)
	s.mu.Lock()
	defer s.mu.Unlock()
	if known := s.hubs[key]; known != nil {
		return known
	}
	h := &servedHub{
		opts: s.opts, hub: pairing.Hub, key: key, pairing: pairing,
		sched: s.sched, root: s.root, machine: s.machine, updates: s.updates, links: s.links,
	}
	if s.root != nil {
		peer := s.root.peerAt(pairing.Peer)
		h.trees = newTreeStore(peer.dir, pairing.Hub)
		h.builds = newBuildStore(peer.dir, pairing.Hub)
	}
	s.hubs[key] = h
	return h
}

// rememberPackages keeps named as the packages the next Hello reports on.
func (h *servedHub) rememberPackages(named []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.named = slices.Clone(named)
}

// namedPackages returns the packages the caller's last Provision asked for, its language's own included.
func (h *servedHub) namedPackages() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.named
}

// current returns the pairing of the connection served now, or of the last one.
func (h *servedHub) current() farmwire.Pairing {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.pairing
}

// take serves raw as the hub's farm connection under pairing until it ends or ctx does, and closes it.
// It ends an earlier connection first, whose runs then end by themselves.
func (h *servedHub) take(ctx context.Context, raw net.Conn, pairing farmwire.Pairing) {
	defer raw.Close()
	h.mu.Lock()
	if h.newest != nil {
		_ = h.newest.Close()
	}
	h.newest = raw
	h.mu.Unlock()

	h.serving.Lock()
	defer h.serving.Unlock()
	h.mu.Lock()
	replaced := h.newest != raw
	if !replaced {
		h.pairing = pairing
	}
	h.mu.Unlock()
	if replaced {
		return
	}
	token, err := hex.DecodeString(pairing.Token)
	if err != nil {
		// A parsed pairing's token is in hex alone.
		panic(err)
	}
	conn, err := farmwire.Handshake(ctx, raw, farmwire.RoleFarm, token, rand.Reader, h.opts.Timing)
	if err != nil {
		h.logFailedHandshake(err)
		return
	}
	h.proofWarned = false
	netlog.Info("farmserve: connected", "peer", pairing.Peer, "hub", h.hub)
	h.updates.connected()
	h.serve(ctx, conn, pairing)
}

// logFailedHandshake logs a handshake that failed, warning once per episode about a proof that does not verify.
func (h *servedHub) logFailedHandshake(err error) {
	if errors.Is(err, farmwire.ErrProof) && !h.proofWarned {
		h.proofWarned = true
		netlog.Warn("farmserve: a hub's listener does not hold the pairing's token", "hub", h.key, "err", err)
		return
	}
	netlog.Debug("farmserve: a handshake failed", "hub", h.key, "err", err)
}

// serve says Hello over conn and serves the caller's runs over it until it ends or ctx does.
// The Hello names the machine's provisioning, with the packages the caller asked for before, its language's own included.
func (h *servedHub) serve(ctx context.Context, conn *farmwire.Conn, pairing farmwire.Pairing) {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	state := h.machine.state(h.namedPackages())
	h.sched.resize(readPolicy(h.opts).Pool(h.opts.Now()))
	state.BuildID, state.Protocol, state.Slots, state.Machine = h.opts.BuildID, farmwire.ProtocolVersion, h.sched.pool(), h.opts.Machine
	state.Threads = h.opts.Threads
	state.PeerName = pairing.Farm
	defer h.links.begin(pairing.Peer)()
	state.Releases = true
	h.updates.releases.hello(&state, h.updates.pendingSerial())
	hello, err := json.Marshal(state)
	if err != nil {
		panic(err)
	}
	if err = conn.Send(farmwire.Frame{Type: farmwire.FrameHello, Body: hello}); err == nil {
		err = h.serveRuns(ctx, conn)
	}
	netlog.Info("farmserve: the connection ended", "peer", pairing.Peer, "hub", h.hub, "err", err)
}
