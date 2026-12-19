// discovery.go runs the discovery loop:
// it binds this machine's tailnet addresses, answers its own user's peers and dials them.

package peerservice

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/tailnet"
)

// statusRecheck is the wait between two reads of the tailnet status, and the wait between two rounds of dials.
const statusRecheck = time.Minute

// statusRetry is the wait before a status read that failed is read again.
const statusRetry = 10 * time.Second

// dialBound bounds the connect to one peer.
const dialBound = 10 * time.Second

// acceptRetry is the wait before a listener whose accept failed accepts again.
const acceptRetry = time.Second

// maxExchanges is the most offer exchanges that run at once.
const maxExchanges = 16

// Discovery finds the peers of this machine on its tailnet and exchanges offers with them.
// It grants nothing: it never approves a peer and never writes the peer record or the policy.
// It holds a link open to each peer that approves this machine and that this machine approves.
// Discovery must not be copied once Run has started.
type Discovery struct {
	// Dirs are the directories of this machine's peer link.
	Dirs peerengine.Dirs
	// Facts reads this machine's hubs at each exchange.
	Facts HubFacts
	// Machine is this machine's name.
	Machine string
	// FarmUser reports that this machine serves its peers under a farm user.
	FarmUser bool
	// Operator is the login name of the operator, which an own-user machine's offer names as its login.
	Operator string
	// WSL reports that this machine is a WSL distribution.
	// It listens on WSLAddress alone, dials no one and reads no status.
	WSL bool
	// Status reads the tailnet status; it may be nil in WSL.
	Status func(ctx context.Context) (tailnet.Status, error)
	// WSLAddress returns the distribution's address that the Windows host's port proxy reaches; it is read in WSL alone.
	// Nil means the first IPv4 address of a non-loopback interface that is up.
	WSLAddress func() (netip.Addr, error)
	// Listen listens on address, a host and port; nil listens on TCP.
	Listen func(ctx context.Context, address string) (net.Listener, error)
	// Dial connects to address, a host and port; nil dials TCP within a bound.
	Dial func(ctx context.Context, address string) (net.Conn, error)
	// Port is the port discovery listens and dials on; 0 means netdirs.PeerDiscoveryPort.
	Port int
	// After returns a channel that receives once the duration has passed; nil means time.After.
	After func(time.Duration) <-chan time.Time
	// Now returns the current time; nil means time.Now.
	Now func() time.Time
	// Release is the machine that installs the releases peers push and whose held release they are pushed.
	// The zero value installs none and pushes none.
	Release lymrelease.Machine
	// Mail is the host's mail between the orchs of this machine and those of its peers, which the links carry.
	// Nil carries none, and tells each peer so.
	Mail MachineMail

	// roundEnded, when set, is called once a round of dials has ended and the next one can start.
	roundEnded func()

	mu        sync.Mutex
	status    tailnet.Status
	warnings  map[string]bool
	kicks     chan struct{}
	installed chan struct{}

	// linkMu guards links and orders the writes of the meeting record.
	linkMu   sync.Mutex
	links    map[string]*heldLink
	linkWork sync.WaitGroup
	// frames is read-locked while an exchange or a link is mid-frame, and locked to end every link between frames.
	frames sync.RWMutex
}

// Kick wakes the loop of Run for a pass that checks each open link and dials each peer of the current status at once.
// It does not wait out the recheck, and the pass dials only when the peer record approves any peer.
// It never blocks and dials nothing itself.
// A kick while a pass runs is kept for the next pass, and kicks that arrive before it runs count as one.
func (d *Discovery) Kick() {
	select {
	case d.kickChannel() <- struct{}{}:
	default:
	}
}

// kickChannel returns the channel Kick sends on, made at first use.
func (d *Discovery) kickChannel() chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.kicks == nil {
		d.kicks = make(chan struct{}, 1)
	}
	return d.kicks
}

// installedChannel returns the channel that takes a signal once a release is installed, made at first use.
func (d *Discovery) installedChannel() chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.installed == nil {
		d.installed = make(chan struct{}, 1)
	}
	return d.installed
}

// loop is the state of one Run: the listeners it holds and the work its goroutines do.
type loop struct {
	discovery *Discovery
	ctx       context.Context
	// cancel ends ctx, and with it every link.
	cancel    context.CancelFunc
	listeners map[netip.Addr]net.Listener
	work      sync.WaitGroup
	slots     chan struct{}

	// dialMu guards dialling and redial.
	dialMu sync.Mutex
	// dialling reports that a round of dials runs.
	dialling bool
	// redial reports that a dial request came in while a round ran, so the round runs once more.
	redial bool
}

// Run runs discovery until ctx ends and then returns nil, ending every link.
// Once it installed a release a peer pushed, it waits until no exchange or link is mid-frame.
// It then ends every link and returns ErrInstalled.
// Each recheck and each Kick also wakes every open link.
// Off WSL it reads the tailnet status at its start and again every minute,
// and every ten seconds after a read that failed.
// It listens on the discovery port of each tailnet address of this machine and on no other address.
// At each minute's read it dials that port on each online, untagged peer of this machine's own user.
// A connection from any other address is closed before a byte is read or written.
// A machine with no tailscale, no tailnet address or a tag runs no discovery,
// and the log says once per episode that the token flow is the way forward.
// In WSL it listens on WSLAddress alone and answers every connection.
// The Windows host's port proxy hands it each one from the host's address.
// Off WSL it returns an error at once when Status is nil.
func (d *Discovery) Run(ctx context.Context) error {
	if !d.WSL && d.Status == nil {
		return errors.New("peerservice: discovery has no Status; this is a wiring fault")
	}
	loopCtx, cancel := context.WithCancel(ctx)
	running := &loop{
		discovery: d,
		ctx:       loopCtx,
		cancel:    cancel,
		listeners: map[netip.Addr]net.Listener{},
		slots:     make(chan struct{}, maxExchanges),
	}
	defer running.stop()
	after := d.afterFunc()
	kicks := d.kickChannel()
	installed := d.installedChannel()
	timer := after(running.refresh())
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-timer:
			d.wakeLinks()
			timer = after(running.refresh())
		case <-kicks:
			d.wakeLinks()
			running.kicked()
		case <-installed:
			d.frames.Lock()
			cancel()
			d.frames.Unlock()
			return ErrInstalled
		}
	}
}

// kicked dials each online peer of the current status at once when the peer record approves any peer.
// A kick never changes the wait for the next read, and a machine in WSL dials no one.
func (l *loop) kicked() {
	d := l.discovery
	if d.WSL {
		return
	}
	record, err := peerengine.ReadRecord(d.Dirs)
	if err != nil {
		d.warnOnce("kick-record", "peerservice: the peer record is not read; a kick dials no one", err)
		return
	}
	d.clearWarning("kick-record")
	if len(record.Peers) == 0 {
		return
	}
	l.dialAll(d.currentStatus().Dials(), true)
}

// refresh reads what discovery listens and dials on, acts on it and returns the wait until the next read.
func (l *loop) refresh() time.Duration {
	d := l.discovery
	if d.WSL {
		readAddress := d.WSLAddress
		if readAddress == nil {
			readAddress = distroAddress
		}
		address, err := readAddress()
		if err != nil {
			d.warnOnce("wsl-address", "peerservice: the distribution's address is not read; discovery listens on nothing", err)
			return statusRetry
		}
		d.clearWarning("wsl-address")
		l.bind([]netip.Addr{address})
		return statusRecheck
	}

	status, err := d.Status(l.ctx)
	switch {
	case err != nil && !errors.Is(err, tailnet.ErrNoTailscale):
		d.warnOnce("status", "peerservice: the tailnet status is not read; discovery reads it again in ten seconds", err)
		return statusRetry
	case err != nil || !status.Discovers():
		d.setStatus(tailnet.Status{})
		d.closeLinksNotAdmitted(func(netip.Addr) bool { return false })
		l.bind(nil)
		d.warnOnce("idle", "peerservice: this machine runs no discovery, since it has no tailscale, no tailnet address or a tag; "+
			"way forward: run `lym peer offer <machine> --ssh …` on the other machine and `lym peer approve <machine> --offer <token>` here", nil)
		return statusRecheck
	}
	d.clearWarning("status")
	d.clearWarning("idle")
	d.setStatus(status)
	d.closeLinksNotAdmitted(status.Admits)
	l.bind(status.Self.Addresses)
	l.dialAll(status.Dials(), false)
	return statusRecheck
}

// bind closes the listeners on addresses that are no longer wanted and listens on each wanted address that has none.
func (l *loop) bind(wanted []netip.Addr) {
	d := l.discovery
	for address, listener := range l.listeners {
		if !slices.Contains(wanted, address) {
			_ = listener.Close()
			delete(l.listeners, address)
		}
	}
	for _, address := range wanted {
		if _, bound := l.listeners[address]; bound {
			continue
		}
		key := "listen " + address.String()
		listener, err := d.listenFunc()(l.ctx, net.JoinHostPort(address.String(), strconv.Itoa(d.portNumber())))
		if err != nil {
			d.warnOnce(key, fmt.Sprintf("peerservice: discovery does not listen on %s; it tries again at the next read", address), err)
			continue
		}
		d.clearWarning(key)
		l.listeners[address] = listener
		l.work.Add(1)
		go l.accept(listener)
	}
}

// accept answers the connections of one listener until it closes.
func (l *loop) accept(listener net.Listener) {
	defer l.work.Done()
	d := l.discovery
	for {
		conn, err := listener.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			d.warnOnce("accept", "peerservice: discovery's listener failed to accept", err)
			select {
			case <-l.ctx.Done():
				return
			case <-time.After(acceptRetry):
			}
			continue
		}
		if !l.admits(conn) {
			_ = conn.Close()
			continue
		}
		select {
		case l.slots <- struct{}{}:
		default:
			_ = conn.Close()
			continue
		}
		l.work.Add(1)
		go func() {
			defer l.work.Done()
			defer func() { <-l.slots }()
			remote, _ := remoteAddress(conn)
			d.noteExchange(remote, d.exchange(l.ctx, conn, netip.Addr{}))
		}()
	}
}

// admits reports whether discovery answers conn: in WSL every connection, elsewhere one from a peer of the status.
func (l *loop) admits(conn net.Conn) bool {
	if l.discovery.WSL {
		return true
	}
	address, ok := remoteAddress(conn)
	return ok && l.discovery.currentStatus().Admits(address)
}

// dialAll starts a round of dials to the addresses no link is open to.
// While a round runs, a call with again set asks that round to run once more with the current status's addresses.
// The timed read never sets again, so unreachable peers cost one round a minute at most.
func (l *loop) dialAll(addresses []netip.Addr, again bool) {
	if len(addresses) == 0 {
		return
	}
	l.dialMu.Lock()
	if l.dialling {
		l.redial = l.redial || again
		l.dialMu.Unlock()
		return
	}
	l.dialling = true
	l.dialMu.Unlock()

	d := l.discovery
	l.work.Add(1)
	go func() {
		defer l.work.Done()
		for {
			l.dialRound(addresses)
			l.dialMu.Lock()
			if !l.redial || l.ctx.Err() != nil {
				l.dialling, l.redial = false, false
				l.dialMu.Unlock()
				if d.roundEnded != nil {
					d.roundEnded()
				}
				return
			}
			l.redial = false
			l.dialMu.Unlock()
			addresses = d.currentStatus().Dials()
		}
	}()
}

// dialRound dials each of addresses that no link is open to and runs the offer exchange on each connection.
func (l *loop) dialRound(addresses []netip.Addr) {
	d := l.discovery
	for _, address := range addresses {
		if l.ctx.Err() != nil {
			return
		}
		if d.linkedAt(address) {
			continue
		}
		conn, err := d.dialFunc()(l.ctx, net.JoinHostPort(address.String(), strconv.Itoa(d.portNumber())))
		if err != nil {
			netlog.Debug("peerservice: a peer does not answer discovery", "address", address.String(), "err", err)
			continue
		}
		d.noteExchange(address, d.exchange(l.ctx, conn, address))
	}
}

// stop ends every link, closes every listener and waits for the work that ran.
func (l *loop) stop() {
	l.cancel()
	for _, listener := range l.listeners {
		_ = listener.Close()
	}
	l.work.Wait()
	// Only the work just waited for opens links, so no link is added meanwhile.
	l.discovery.linkWork.Wait()
}

// remoteAddress returns the IP address a TCP connection came from.
func remoteAddress(conn net.Conn) (netip.Addr, bool) {
	tcp, ok := conn.RemoteAddr().(*net.TCPAddr)
	if !ok {
		return netip.Addr{}, false
	}
	address, ok := netip.AddrFromSlice(tcp.IP)
	return address.Unmap(), ok
}

// noteExchange logs a failed exchange with the peer at remote once per episode of that address.
// A successful exchange ends the episode.
func (d *Discovery) noteExchange(remote netip.Addr, err error) {
	key := "exchange " + remote.String()
	if err != nil {
		d.warnOnce(key, "peerservice: an offer exchange with a peer failed", err)
		return
	}
	d.clearWarning(key)
}

// warnOnce logs msg at Warn when no warning under key is open, and at Debug while one is.
func (d *Discovery) warnOnce(key, msg string, err error) {
	d.mu.Lock()
	first := !d.warnings[key]
	if d.warnings == nil {
		d.warnings = map[string]bool{}
	}
	d.warnings[key] = true
	d.mu.Unlock()
	args := []any{}
	if err != nil {
		args = append(args, "err", err)
	}
	if first {
		netlog.Warn(msg, args...)
		return
	}
	netlog.Debug(msg, args...)
}

// clearWarning ends the episode of the warning under key.
func (d *Discovery) clearWarning(key string) {
	d.mu.Lock()
	delete(d.warnings, key)
	d.mu.Unlock()
}

// setStatus keeps status as the one admission and offers are decided by.
func (d *Discovery) setStatus(status tailnet.Status) {
	d.mu.Lock()
	d.status = status
	d.mu.Unlock()
}

// currentStatus returns the status last set.
func (d *Discovery) currentStatus() tailnet.Status {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.status
}

// portNumber returns the port discovery listens and dials on.
func (d *Discovery) portNumber() int {
	if d.Port == 0 {
		return netdirs.PeerDiscoveryPort
	}
	return d.Port
}

// afterFunc returns After, or time.After when it is nil.
func (d *Discovery) afterFunc() func(time.Duration) <-chan time.Time {
	if d.After == nil {
		return time.After
	}
	return d.After
}

// nowFunc returns Now, or time.Now when it is nil.
func (d *Discovery) nowFunc() func() time.Time {
	if d.Now == nil {
		return time.Now
	}
	return d.Now
}

// listenFunc returns Listen, or a TCP listen when it is nil.
func (d *Discovery) listenFunc() func(ctx context.Context, address string) (net.Listener, error) {
	if d.Listen != nil {
		return d.Listen
	}
	return func(ctx context.Context, address string) (net.Listener, error) {
		var config net.ListenConfig
		return config.Listen(ctx, "tcp", address)
	}
}

// dialFunc returns Dial, or a TCP dial within dialBound when it is nil.
func (d *Discovery) dialFunc() func(ctx context.Context, address string) (net.Conn, error) {
	if d.Dial != nil {
		return d.Dial
	}
	return func(ctx context.Context, address string) (net.Conn, error) {
		dialer := net.Dialer{Timeout: dialBound}
		return dialer.DialContext(ctx, "tcp", address)
	}
}
