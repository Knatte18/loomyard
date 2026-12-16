// dial.go holds the loop that keeps one connection to a pairing's caller.

package farmserve

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/logger"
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
}

// newDialer returns the dial loop state of pairing, whose runs take sched's slots and root's directories.
// Its caller's Provisions are met on machine, and its updates taken by updates.
func newDialer(opts Options, sched *scheduler, root *ramRoot, machine *machine, updates *updater, pairing farmwire.Pairing) *dialer {
	d := &dialer{
		opts: opts, hub: pairing.Hub, key: pairingKey(pairing), pairing: pairing, token: pairingToken(pairing),
		sched: sched, root: root, machine: machine, updates: updates,
	}
	if root != nil {
		peer := root.peerAt(pairing.Peer)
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
			if ctx.Err() != nil || !d.wait(ctx, backoff) {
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
func (d *dialer) pass(ctx context.Context) (*farmwire.Conn, time.Time) {
	pairing, token := d.current()
	for _, address := range pairing.Candidates {
		if ctx.Err() != nil {
			break
		}
		started := d.opts.Now()
		raw, err := d.opts.Dial(ctx, "tcp", address)
		if err != nil {
			logger.Debug("farmserve: a candidate refused the dial", "hub", d.hub, "address", address, "err", err)
			continue
		}
		conn, err := farmwire.Handshake(ctx, raw, farmwire.RoleFarm, token, rand.Reader, d.opts.Timing)
		if err != nil {
			d.logFailedHandshake(address, err)
			continue
		}
		d.proofWarned = false
		logger.Info("farmserve: connected", "hub", d.hub, "address", address)
		d.updates.connected()
		return conn, started
	}
	return nil, time.Time{}
}

// logFailedHandshake logs a handshake that failed, warning once per episode about a proof that does not verify.
func (d *dialer) logFailedHandshake(address string, err error) {
	if errors.Is(err, farmwire.ErrProof) && !d.proofWarned {
		d.proofWarned = true
		logger.Warn("farmserve: a candidate does not hold the pairing's token", "hub", d.hub, "address", address, "err", err)
		return
	}
	logger.Debug("farmserve: a handshake failed", "hub", d.hub, "address", address, "err", err)
}

// serve says Hello over conn and serves the caller's runs over it until it ends or ctx does.
// The Hello names the machine's provisioning, with the packages the caller asked for before, its language's own included.
func (d *dialer) serve(ctx context.Context, conn *farmwire.Conn) {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	state := d.machine.state(d.namedPackages())
	state.BuildID, state.Protocol, state.Slots, state.Machine = d.opts.BuildID, farmwire.ProtocolVersion, d.opts.Slots, d.opts.Machine
	state.Threads = d.opts.Threads
	pairing, _ := d.current()
	state.PeerName = pairing.Farm
	d.hold(conn, pairing.Farm)
	defer d.hold(nil, "")
	state.Releases = true
	d.updates.releases.hello(&state, d.updates.pendingSerial())
	hello, err := json.Marshal(state)
	if err != nil {
		panic(err)
	}
	if err = conn.Send(farmwire.Frame{Type: farmwire.FrameHello, Body: hello}); err == nil {
		err = d.serveRuns(ctx, conn)
	}
	logger.Info("farmserve: the connection ended", "hub", d.hub, "err", err)
}

// replaceCandidates makes the addresses of a candidates message the pairing's own, in memory and on disk.
func (d *dialer) replaceCandidates(body []byte) {
	var message farmwire.Candidates
	if err := json.Unmarshal(body, &message); err != nil || len(message.Addresses) == 0 {
		logger.Warn("farmserve: ignored a candidate list that names no address", "hub", d.hub, "err", err)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if slices.Equal(message.Addresses, d.pairing.Candidates) {
		return
	}
	d.pairing.Candidates = message.Addresses
	if err := storePairing(d.opts.InstallDir, d.pairing); err != nil {
		logger.Warn("farmserve: the new candidate list is used but not stored", "hub", d.hub, "err", err)
	}
}
