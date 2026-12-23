// dial.go holds the loop that keeps one connection to a pairing's caller.

package farmserve

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/peerengine"
)

// redialFloor separates the start of a lost connection's dial from the redial after it,
// so a connection that ends right after its handshake never spins the loop.
const redialFloor = time.Second

// dialer is the state of one pairing's dial loop.
type dialer struct {
	opts Options
	// hub is the pairing's hub, which never changes for one dial loop.
	hub string
	// key is the pairing's `<peer>/<hub>`, which names its caller and its dialer.
	key string
	// mu guards pairing and token, which a candidate list or a handoff of the hub's pairing replaces.
	mu      sync.Mutex
	pairing farmwire.Pairing
	token   []byte
	// proofWarned is set once a failed proof was warned about, until a handshake completes.
	proofWarned bool
	// named are the packages the caller's last Provision asked for, its language's own included.
	// The next Hello reports on them; mu guards it.
	named []string

	// sched hands out the farm's slots, which every pairing's runs share.
	sched *scheduler
	// machine is the farm machine's provisioning, which every pairing shares.
	machine *machine
	// updates takes the updates of every pairing's caller.
	updates *updater
	// links is told of each connection served, which every pairing shares.
	links *peerLinks
	// root holds the run directories; nil when the server has none, and then sched grants nothing.
	root *ramRoot
	// trees is the hub's store of tree objects in root; nil when root is.
	trees *treeStore
	// builds is the hub's kept builds in root; nil when root is.
	builds *buildStore
	// held is the connection being served, nil while none is, and heldName the farm machine's name its Hello gave.
	// mu guards both.
	held     *farmwire.Conn
	heldName string
	// connections counts the connections served.
	connections int
	// running counts the goroutines of the connections' runs, which may outlast their connection.
	running sync.WaitGroup

	// open, when set, opens each pass's connection to the caller and yields its pairing, in place of dialling candidates.
	// It is nil for a pairing the server stored.
	// The pairing it yields is kept in memory alone.
	open func(ctx context.Context) (net.Conn, farmwire.Pairing, error)
	// unlisted is set once open said the caller no longer lists the hub, which ends the loop.
	// Only the loop's goroutine reads and writes it.
	unlisted bool
	// linkWarned is set once a failed open was warned about, until one succeeds.
	linkWarned bool
}

// newDialer returns the dial loop state of pairing.
// It shares the server's slots, RAM root, provisioning, updates and record of connected peers with every other pairing.
func (s *server) newDialer(pairing farmwire.Pairing) *dialer {
	d := &dialer{
		opts: s.opts, hub: pairing.Hub, key: pairingKey(pairing), pairing: pairing, token: pairingToken(pairing),
		sched: s.sched, root: s.root, machine: s.machine, updates: s.updates, links: s.links,
	}
	if s.root != nil {
		peer := s.root.peerAt(pairing.Peer)
		d.trees = newTreeStore(peer.dir, pairing.Hub)
		d.builds = newBuildStore(peer.dir, pairing.Hub)
	}
	return d
}

// rememberPackages keeps named as the packages the next Hello reports on.
func (d *dialer) rememberPackages(named []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.named = slices.Clone(named)
}

// namedPackages returns the packages the caller's last Provision asked for, its language's own included.
func (d *dialer) namedPackages() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.named
}

// pairingToken returns the token of pairing, which the pairing parser has checked is hex.
func pairingToken(pairing farmwire.Pairing) []byte {
	token, err := hex.DecodeString(pairing.Token)
	if err != nil {
		panic(err)
	}
	return token
}

// current returns the pairing the next pass dials by and its token.
func (d *dialer) current() (farmwire.Pairing, []byte) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.pairing, d.token
}

// replace stores pairing as its hub's and makes it the one the next pass dials by.
// A connection already held goes on under the token it was made with, and so do its runs.
// The one exception is a pairing that names the farm machine otherwise than the held connection's Hello did:
// that connection is closed, so the next one names it.
func (d *dialer) replace(pairing farmwire.Pairing) error {
	token := pairingToken(pairing)
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := storePairing(d.opts.InstallDir, pairing); err != nil {
		return err
	}
	d.pairing, d.token = pairing, token
	if d.held != nil && d.heldName != pairing.Farm {
		d.held.Close()
		d.held = nil
	}
	return nil
}

// hold keeps conn as the held connection, whose Hello names the farm machine name.
func (d *dialer) hold(conn *farmwire.Conn, name string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.held, d.heldName = conn, name
}

// loop holds a connection to the pairing's caller until ctx ends, and returns once its runs have ended too.
// While no candidate completes the handshake it waits from the backoff's first value, doubling to its maximum.
func (d *dialer) loop(ctx context.Context) {
	opts := d.opts
	defer d.running.Wait()
	backoff := opts.Backoff.First
	for ctx.Err() == nil {
		conn, dialled := d.pass(ctx)
		if conn == nil {
			if ctx.Err() != nil || d.unlisted || !d.wait(ctx, backoff) {
				return
			}
			backoff = min(2*backoff, opts.Backoff.Max)
			continue
		}
		backoff = opts.Backoff.First
		d.serve(ctx, conn)
		if ctx.Err() != nil {
			return
		}
		if rest := redialFloor - opts.Now().Sub(dialled); rest > 0 && !d.wait(ctx, rest) {
			return
		}
	}
}

// wait waits out duration and reports false when ctx ended first.
func (d *dialer) wait(ctx context.Context, duration time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-d.opts.After(duration):
		return true
	}
}

// pass dials the candidates in order and returns the first connection that completes the handshake.
// It also returns the time that connection's dial started.
// It returns a nil connection when no candidate completes the handshake.
// A dialer with an open function takes its connection and pairing from it instead.
func (d *dialer) pass(ctx context.Context) (*farmwire.Conn, time.Time) {
	if d.open != nil {
		return d.passOpened(ctx)
	}
	pairing, token := d.current()
	for _, address := range pairing.Candidates {
		if ctx.Err() != nil {
			break
		}
		started := d.opts.Now()
		if host, port, err := net.SplitHostPort(address); err == nil && d.barsLoopback(host, port) {
			netlog.Debug("farmserve: a candidate is a loopback address other than the pinned port", "hub", d.hub, "address", address)
			continue
		}
		dial := d.opts.Dial
		if dial == nil {
			dial = d.dialGuarded
		}
		raw, err := dial(ctx, "tcp", address)
		if err != nil {
			netlog.Debug("farmserve: a candidate refused the dial", "hub", d.hub, "address", address, "err", err)
			continue
		}
		if d.barsRemote(raw) {
			remote := raw.RemoteAddr().String()
			raw.Close()
			netlog.Debug("farmserve: a candidate reached a loopback address other than the pinned port",
				"hub", d.hub, "address", address, "remote", remote)
			continue
		}
		conn, err := farmwire.Handshake(ctx, raw, farmwire.RoleFarm, token, rand.Reader, d.opts.Timing)
		if err != nil {
			d.logFailedHandshake(address, err)
			continue
		}
		d.proofWarned = false
		netlog.Info("farmserve: connected", "hub", d.hub, "address", address)
		d.updates.connected()
		return conn, started
	}
	return nil, time.Time{}
}

// passOpened opens the connection of one pass through d.open and returns it once the handshake completes.
// The pairing open yields replaces the dialer's, in memory alone.
// The cause of a failed open is warned about once per episode, and goes to the debug log while it repeats.
// An open that says the caller no longer lists the hub ends the loop.
func (d *dialer) passOpened(ctx context.Context) (*farmwire.Conn, time.Time) {
	started := d.opts.Now()
	raw, pairing, err := d.open(ctx)
	if err != nil {
		switch {
		case errors.Is(err, errHubUnlisted):
			d.unlisted = true
			netlog.Info("farmserve: a hub's session ends, since its caller no longer lists it", "hub", d.hub, "err", err)
		case ctx.Err() != nil:
		case d.linkWarned:
			netlog.Debug("farmserve: a hub's session is still not open", "hub", d.hub, "err", err)
		default:
			d.linkWarned = true
			netlog.Warn("farmserve: a hub's session is not open", "hub", d.hub, "err", err)
		}
		return nil, time.Time{}
	}
	token := pairingToken(pairing)
	d.mu.Lock()
	d.pairing, d.token = pairing, token
	d.mu.Unlock()
	conn, err := farmwire.Handshake(ctx, raw, farmwire.RoleFarm, token, rand.Reader, d.opts.Timing)
	if err != nil {
		d.logFailedHandshake("the session", err)
		return nil, time.Time{}
	}
	d.proofWarned, d.linkWarned = false, false
	netlog.Info("farmserve: connected over a session", "hub", d.hub)
	d.updates.connected()
	return conn, started
}

// barsLoopback reports whether the server may not dial the candidate at host and port.
// A loopback host is dialled only at the port the policy pins for the pairing's origin under its peer.
// A policy that cannot be read, an unapproved peer and an origin the peer may not send pin no port,
// so every loopback host is barred.
// A server in the test-only loopback mode bars nothing.
func (d *dialer) barsLoopback(host, port string) bool {
	if d.opts.AnyLoopback || !isLoopbackName(host) {
		return false
	}
	return port != d.pinnedPort()
}

// dialGuarded dials address over the network and never connects to a loopback address the server may not dial.
// A host name that resolves to the loopback is refused at its resolved address, before the connect.
func (d *dialer) dialGuarded(ctx context.Context, network, address string) (net.Conn, error) {
	guarded := net.Dialer{
		Timeout: dialTimeout,
		Control: func(_, resolved string, _ syscall.RawConn) error {
			host, port, err := net.SplitHostPort(resolved)
			if err == nil && d.barsLoopback(host, port) {
				return fmt.Errorf("the address %s is a loopback address other than the pinned port", resolved)
			}
			return nil
		},
	}
	return guarded.DialContext(ctx, network, address)
}

// barsRemote reports whether conn reached a loopback address at a port other than the pinned one.
// A host name that resolves to the loopback does.
// It checks a connection an injected dial made; the default dial never makes one.
func (d *dialer) barsRemote(conn net.Conn) bool {
	host, port, err := net.SplitHostPort(conn.RemoteAddr().String())
	return err == nil && d.barsLoopback(host, port)
}

// pinnedPort returns the loopback port the policy pins for the pairing's origin under its peer, as text.
// It returns "" when the policy pins none.
func (d *dialer) pinnedPort() string {
	pairing, _ := d.current()
	policy, err := peerengine.ReadPolicy(d.opts.PolicyFile)
	if err != nil {
		netlog.Warn("farmserve: the policy file pins no port", "path", d.opts.PolicyFile, "err", err)
	}
	entry, approved := policy.Accepts(pairing.Peer)
	if !approved {
		return ""
	}
	for _, hub := range entry.Hubs {
		if hub.Origin == pairing.Origin {
			return strconv.Itoa(hub.Port)
		}
	}
	return ""
}

// isLoopbackName reports whether host is `localhost` or a loopback IP address.
func isLoopbackName(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	address, err := netip.ParseAddr(host)
	return err == nil && address.Unmap().IsLoopback()
}

// logFailedHandshake logs a handshake that failed, warning once per episode about a proof that does not verify.
func (d *dialer) logFailedHandshake(address string, err error) {
	if errors.Is(err, farmwire.ErrProof) && !d.proofWarned {
		d.proofWarned = true
		netlog.Warn("farmserve: a candidate does not hold the pairing's token", "hub", d.hub, "address", address, "err", err)
		return
	}
	netlog.Debug("farmserve: a handshake failed", "hub", d.hub, "address", address, "err", err)
}

// serve says Hello over conn and serves the caller's runs over it until it ends or ctx does.
// The Hello names the machine's provisioning, with the packages the caller asked for before, its language's own included.
func (d *dialer) serve(ctx context.Context, conn *farmwire.Conn) {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	state := d.machine.state(d.namedPackages())
	d.sched.resize(readPolicy(d.opts.PolicyFile).Pool(), peerShare{})
	state.BuildID, state.Protocol, state.Slots, state.Machine = d.opts.BuildID, farmwire.ProtocolVersion, d.sched.pool(), d.opts.Machine
	state.Threads = d.opts.Threads
	pairing, _ := d.current()
	state.PeerName = pairing.Farm
	d.hold(conn, pairing.Farm)
	defer d.hold(nil, "")
	defer d.links.begin(pairing.Peer)()
	state.Releases = true
	d.updates.releases.hello(&state, d.updates.pendingSerial())
	hello, err := json.Marshal(state)
	if err != nil {
		panic(err)
	}
	if err = conn.Send(farmwire.Frame{Type: farmwire.FrameHello, Body: hello}); err == nil {
		err = d.serveRuns(ctx, conn)
	}
	netlog.Info("farmserve: the connection ended", "hub", d.hub, "err", err)
}

// replaceCandidates makes the addresses of a candidates message the pairing's own, in memory and on disk.
// A dialer whose connections come from a session dials no address, so it ignores the list.
func (d *dialer) replaceCandidates(body []byte) {
	if d.open != nil {
		return
	}
	var message farmwire.Candidates
	if err := json.Unmarshal(body, &message); err != nil || len(message.Addresses) == 0 {
		netlog.Warn("farmserve: ignored a candidate list that names no address", "hub", d.hub, "err", err)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if slices.Equal(message.Addresses, d.pairing.Candidates) {
		return
	}
	d.pairing.Candidates = message.Addresses
	if err := storePairing(d.opts.InstallDir, d.pairing); err != nil {
		netlog.Warn("farmserve: the new candidate list is used but not stored", "hub", d.hub, "err", err)
	}
}
