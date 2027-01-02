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
	"sync/atomic"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
)

// servedHub is one hub of a peer, whose farm connections the server serves one at a time.
type servedHub struct {
	opts Options
	// key is the hub's `<peer>/<hub>/<origin>`, which names its caller.
	key string

	// sched hands out the farm's slots, which every hub's runs share.
	sched *scheduler
	// machine is the farm machine's provisioning, which every hub shares.
	machine *machine
	// updates takes the updates of every hub's caller.
	updates *updater
	// shares keeps the runs of every hub on the CPUs each may use.
	shares *cpuShares
	// links is told of each connection served, which every hub shares.
	links *peerLinks
	// ram and disk are what the server keeps of the hub in each of its roots.
	// ram is nil when the server has no RAM root, and then sched grants nothing.
	// disk is nil when it has no disk root, and so is diskRoot, the root disk lies in.
	ram, disk *hubStores
	diskRoot  *diskRoot
	// tempsOnDisk is set once the RAM root ran short during a run of the hub whose files there held more than its share.
	// The temporary files of the hub's runs lie on disk from then on, until the server ends.
	tempsOnDisk atomic.Bool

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
	// live is the connection whose runs are served now, nil while there is none.
	live *connection
	// named are the packages the caller's last Provision asked for, its language's own included.
	// The next Hello reports on them.
	named []string
	// distributionWait is the wait after the last refused toolchain distribution, 0 when none was refused since one was kept.
	distributionWait time.Duration
}

// The waits before the farm closes the connection of a caller whose toolchain distribution it refused.
const (
	// firstDistributionWait follows the first refusal.
	firstDistributionWait = time.Minute
	// distributionWaitGrowth multiplies the wait at each further refusal in a row.
	distributionWaitGrowth = 4
	// maxDistributionWait bounds how often a lasting fault has a whole distribution sent.
	maxDistributionWait = 6 * time.Hour
)

// nextDistributionWait counts a refused toolchain distribution and returns the wait before it is asked for again.
func (h *servedHub) nextDistributionWait() time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.distributionWait = min(max(distributionWaitGrowth*h.distributionWait, firstDistributionWait), maxDistributionWait)
	return h.distributionWait
}

// forgetRefusedDistributions makes the next refused toolchain distribution count as the first.
func (h *servedHub) forgetRefusedDistributions() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.distributionWait = 0
}

// hubStores is what a server keeps of one hub in one of its roots.
type hubStores struct {
	root *storageRoot
	// trees is the hub's store of tree objects, and builds its kept builds.
	trees  *treeStore
	builds *buildStore
	// data is the hub's data files.
	data *dataStore
}

// newHubStores returns what root keeps of pairing's hub.
func newHubStores(root *storageRoot, pairing farmwire.Pairing) *hubStores {
	peer, hub := root.peerAt(pairing.Peer), hubDirName(pairing)
	return &hubStores{
		root: root, trees: newTreeStore(peer.dir, hub), builds: newBuildStore(peer.dir, hub), data: newDataStore(peer.dir, hub),
	}
}

// useData returns the digests of the files of dirs that the hub's data files lack, and marks the others used.
// No item of the root is removed meanwhile, so a file reported held stays for the lease it is reported to.
func (s *hubStores) useData(dirs []farmwire.DataDir) ([]string, error) {
	s.root.uses.Lock()
	defer s.root.uses.Unlock()
	return s.data.use(dirs)
}

// joinLease counts a newly granted lease among the tree store's users and marks the store used.
// It returns the trees the store holds whole.
func (s *hubStores) joinLease() []string {
	s.root.uses.Lock()
	defer s.root.uses.Unlock()
	return s.trees.joinLease()
}

// storageFor returns where the files of a request that wants wanted lie:
// on disk when it wants that and the machine allows it now, and in RAM otherwise.
func (h *servedHub) storageFor(wanted farmwire.Storage) farmwire.Storage {
	if wanted == farmwire.StorageDisk && h.diskRoot != nil && !h.diskRoot.settings().Off {
		return farmwire.StorageDisk
	}
	return farmwire.StorageRAM
}

// storesIn returns what the server keeps of the hub in the root of storage.
func (h *servedHub) storesIn(storage farmwire.Storage) *hubStores {
	if storage == farmwire.StorageDisk {
		return h.disk
	}
	return h.ram
}

// makeTemp makes room in the RAM root for the temporary files of a run on disk of the peer named peer.
// It returns nil when they are to lie on disk.
func (h *servedHub) makeTemp(peer string) *ramTemp {
	if h.ram == nil || h.tempsOnDisk.Load() {
		return nil
	}
	return h.ram.root.makeTemp(peer, h.sched.activeInRAM(), func() {
		if !h.tempsOnDisk.Swap(true) {
			netlog.Warn("farmserve: the RAM root ran short during a run past its share, "+
				"so the hub's temporary files lie on disk from now on", "hub", h.key)
		}
	})
}

// hubOf returns what the server keeps of pairing's hub, made at the hub's first connection.
// It shares the server's slots, roots, provisioning, updates and record of connected peers with every other hub.
func (s *server) hubOf(pairing farmwire.Pairing) *servedHub {
	key := pairingKey(pairing)
	s.mu.Lock()
	defer s.mu.Unlock()
	if known := s.hubs[key]; known != nil {
		return known
	}
	h := &servedHub{
		opts: s.opts, key: key, pairing: pairing,
		sched: s.sched, machine: s.machine, updates: s.updates, shares: s.shares, links: s.links,
	}
	if s.roots.ram != nil {
		h.ram = newHubStores(s.roots.ram, pairing)
	}
	if s.roots.disk != nil {
		h.disk, h.diskRoot = newHubStores(s.roots.disk.storageRoot, pairing), s.roots.disk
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

// setLive makes c the connection whose runs are served now, or none for a nil c.
func (h *servedHub) setLive(c *connection) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.live = c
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
	netlog.Info("farmserve: connected", "peer", pairing.Peer, "hub", h.key)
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
	h.updates.releases.hello(&state, h.updates.pendingSerial())
	hello, err := json.Marshal(state)
	if err != nil {
		panic(err)
	}
	if err = conn.Send(farmwire.Frame{Type: farmwire.FrameHello, Body: hello}); err == nil {
		err = h.serveRuns(ctx, conn, state.Toolchains)
	}
	netlog.Info("farmserve: the connection ended", "peer", pairing.Peer, "hub", h.key, "err", err)
}
