// discovery.go runs the discovery loop:
// it binds this machine's tailnet addresses, answers its own user's peers and dials them.

package peerservice

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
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

// maxExchanges is the most connections that are opened at once.
const maxExchanges = 16

// Discovery finds the peers of this machine on its tailnet, links with them and records what each says of itself.
// It grants no role of this machine.
// It holds a link open to each peer the record holds.
// Discovery must not be copied once Run has started.
type Discovery struct {
	// Dirs are the directories of this machine's peer link.
	Dirs peerengine.Dirs
	// Facts reads this machine's hubs at each round.
	Facts HubFacts
	// Machine is this machine's name.
	Machine string
	// FarmUser reports that this machine serves its peers under a farm user.
	FarmUser bool
	// Operator is the login name of the operator, which an own-user machine names to its peers as its login.
	Operator string
	// HiddenSource reports that a port proxy hides the source of each connection this machine accepts.
	// That is the case in a WSL distribution that reads its host's status.
	// It listens on WSLAddress alone, and an accepted connection never vouches for its caller.
	HiddenSource bool
	// Status reads the tailnet status, this machine's own or, with HiddenSource, its host's.
	Status func(ctx context.Context) (tailnet.Status, error)
	// WSLAddress returns the distribution's address that the Windows host's port proxy reaches;
	// it is read with HiddenSource alone.
	// Nil means the first IPv4 address of a non-loopback interface that is up.
	WSLAddress func() (netip.Addr, error)
	// Listen listens on address, a host and port; nil listens on TCP.
	Listen func(ctx context.Context, address string) (net.Listener, error)
	// Dial connects to address, a host and port; nil dials TCP within a bound.
	Dial func(ctx context.Context, address string) (net.Conn, error)
	// DialSSH opens the session to a peer this machine logs in to over SSH; nil runs ssh.
	DialSSH func(ctx context.Context, dirs peerengine.Dirs, peer peerengine.Peer) (net.Conn, error)
	// Local carries the announcements by which joined machines on one local network find each other.
	// Nil announces nothing and hears nothing.
	Local LocalNetwork
	// HostKey returns the SHA-256 fingerprint of the host key this machine's sshd shows; nil reads its ed25519 key.
	HostKey func() (string, error)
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
	// FarmServer is this machine's farm server, which takes the farm connections of its linked peers.
	// Nil takes none, and tells each peer so.
	FarmServer FarmEnd
	// HoldFarmRuns has this machine's farm server grant no new run, and returns once no run holds its slots.
	// The server grants runs again once resume is called.
	// Nil holds none.
	HoldFarmRuns func(ctx context.Context) (resume func(), err error)
	// Build is the SHA-256 in hex of the lym this program runs.
	// Run ends for a restart once the lym at Release.Lym is another; empty never does.
	Build string

	// roundEnded, when set, is called once a round of dials has ended and the next one can start.
	roundEnded func()
	// mailAfter, when set, times the wait after each round of mail on a link in place of time.After.
	mailAfter func(time.Duration) <-chan time.Time
	// mailFloor, when above zero, is the least time between two rounds of mail on a link, in place of mailRoundFloor.
	mailFloor time.Duration

	mu     sync.Mutex
	status tailnet.Status
	// host is the first IPv4 address of this machine in the last status that gave it one.
	host      string
	warnings  map[string]bool
	kicks     chan struct{}
	installed chan struct{}

	// linkMu guards links and orders the writes of the meeting record.
	linkMu   sync.Mutex
	links    map[string]*heldLink
	linkWork sync.WaitGroup
	// frames is read-locked while an exchange or a link is mid-frame, and locked to end every link between frames.
	frames sync.RWMutex

	// farmMu guards the fields below.
	farmMu sync.Mutex
	// farms are the farm connections this machine carries, and farmsOpening those it opens at a peer's request.
	farms        map[farmKey]*farmConnection
	farmsOpening map[farmKey]bool
	// pairings are the pairings the linked peers sent, held in memory alone.
	pairings map[farmKey]farmwire.Pairing
	// farmTries paces the farm connections this machine's hubs need.
	farmTries map[farmKey]*farmTry
	farmWake  chan struct{}
	// farmTryFloor is the least wait after a failed try, for each farm connection first tried from now on.
	farmTryFloor time.Duration
	// hubsHeld are this machine's hubs as last read for its farm connections,
	// and farmHubsRead says that reading still stands.
	hubsHeld     []Hub
	farmHubsRead bool

	// localMu guards the fields below and orders the writes of the record of the machines heard.
	localMu sync.Mutex
	// heard holds when each machine last announced itself; the Heard of each key is zero.
	heard map[LocalMachine]time.Time
	// tried holds when this machine last chose each heard address to log in at.
	tried map[netip.AddrPort]time.Time
	// cannotAnnounce and cannotListen are why this machine does not do so, empty when it does.
	cannotAnnounce, cannotListen string
	// announced is the packet that last announced this machine, nil while it has none to send.
	announced []byte
	// answers counts the questions answered in the second that began at answersSince.
	answers      int
	answersSince time.Time

	// relaying, when set, is handed each piece of bytes this machine relays, before it is passed on.
	relaying func(piece []byte)

	// relayMu guards the fields below and which legs this machine relays.
	relayMu sync.Mutex
	// legs are the connections this machine holds that carry a relayed one, as the relay or as an end.
	legs map[*relayLeg]bool
	// legsAwaited are the legs this machine asked a peer to open, by the request each answers.
	legsAwaited map[string]*awaitedLeg
	// relayTries paces the links this machine opens through relays.
	relayTries map[relayedKey]*farmTry
	// relayedBy counts, by peer name, the relayed connections each peer holds through this machine.
	relayedBy map[string]int

	// draining says that Run is about to end for a restart, so no farm connection opens.
	draining atomic.Bool
}

// Kick has Run make a pass that checks each open link and dials each peer of the current status at once.
// It never blocks and dials nothing itself.
// A kick while a pass runs is kept for the next pass, and kicks that arrive before it runs count as one.
func (d *Discovery) Kick() {
	select {
	case d.kickChannel() <- struct{}{}:
	default:
	}
}

// kickChannel returns the channel that carries the kicks.
func (d *Discovery) kickChannel() chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.kicks == nil {
		d.kicks = make(chan struct{}, 1)
	}
	return d.kicks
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

	// dialMu guards dialling, redial, sshDialling and sshRedial.
	dialMu sync.Mutex
	// dialling reports that a round of dials runs.
	dialling bool
	// redial reports that a dial request came in while a round ran, so the round runs once more.
	redial bool

	// socket is the listener on the link socket, nil while there is none; the goroutine of Run alone uses it.
	socket net.Listener
	// lymSeen is the installed lym's file as last hashed, nil before the first; the goroutine of Run alone uses it.
	lymSeen os.FileInfo
	// sshDialling reports that a round of SSH sessions opens.
	sshDialling bool
	// sshRedial reports that a request for sessions came in while a round ran, so the round runs once more.
	sshRedial bool
}

// ErrNotJoined says the peer record holds no join, so this machine runs no discovery.
var ErrNotJoined = errors.New("peerservice: this machine has not joined")

// Run runs discovery until ctx ends and then returns nil, ending every link.
// At its start it records every earlier meeting as not linked, so no other Run may be active on Dirs.
// A change to the peer record takes effect without a restart.
// On a machine that has not joined it ends every link and listener and returns ErrNotJoined.
// Once another lym is installed, by a peer's release or any other way, it takes no new run.
// It then waits until no run its farm connections carry is active.
// At last it ends every link between two frames and returns ErrInstalled.
// Each recheck and each Kick also wakes every open link.
// Each SignalMail has every open link look for the host's letters.
// Each SignalFarmListener has it read the hubs anew and try the farm connections they lack at once.
// It reads the tailnet status at its start and again every minute, and every ten seconds after a read that failed.
// It listens on the discovery port of each tailnet address of this machine and on no other address.
// At each minute's read it dials that port on each online, untagged peer of this machine's own user.
// A connection from any other address is closed before a byte is read or written.
// A machine with no tailscale, no tailnet address or a tag runs no discovery,
// and the log says once per episode how to give it one.
// With HiddenSource it listens on WSLAddress alone and answers every connection, and dials as above.
// A caller whose proven key the record does not hold is then learned by no connection it opens over the tailnet.
// While the status feed is stale no discovery round dials a peer of the status, and no link ends.
// While a hub's listener takes farm connections, it keeps one for that hub to each linked peer that farms for it.
// With or without a tailnet, it listens on the link socket and serves there a peer admitted over SSH.
// At each read it also opens a session to each peer with an SSH destination that no link is open to.
// At each read it announces this machine on its local networks through Local, and listens there until it ends.
// It answers a question that arrives there at once.
func (d *Discovery) Run(ctx context.Context) error {
	if d.Status == nil {
		return errors.New("peerservice: discovery has no Status; this is a wiring fault")
	}
	// A service ended by SIGKILL or a power cut recorded no close of its links.
	if err := recordNoneLinked(d.Dirs); err != nil {
		netlog.Warn("peerservice: the links of an earlier run are not recorded as closed", "err", err)
	}
	loopCtx, cancel := context.WithCancel(ctx)
	running := &loop{
		discovery: d,
		ctx:       loopCtx,
		cancel:    cancel,
		listeners: map[netip.Addr]net.Listener{},
		slots:     make(chan struct{}, maxExchanges),
	}
	d.draining.Store(false)
	// drained takes the end of the drain, whose resume runs once stop has ended every farm connection.
	drained := make(chan func(), 1)
	defer func() {
		select {
		case resume := <-drained:
			resume()
		default:
		}
	}()
	defer running.stop()
	after := d.afterFunc()
	kicks := d.kickChannel()
	installed := d.installedChannel()
	running.followSignals()
	wait, err := running.refresh()
	if err != nil {
		return err
	}
	d.rereadFarmHubs()
	running.work.Add(1)
	go running.keepFarms()
	timer := after(wait)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-timer:
			d.wakeLinks()
			if wait, err = running.refresh(); err != nil {
				return err
			}
			timer = after(wait)
			running.checkBuild()
		case <-kicks:
			d.wakeLinks()
			running.checkBuild()
			if err := running.kicked(); err != nil {
				return err
			}
		case <-installed:
			if !d.draining.Swap(true) {
				running.work.Go(func() { drained <- running.drain() })
			}
		case resume := <-drained:
			drained <- resume
			d.frames.Lock()
			cancel()
			d.frames.Unlock()
			return ErrInstalled
		}
	}
}

// joinedRecord reads the peer record, and reports false when it cannot be read, which is warned about.
// It returns ErrNotJoined for a record that reads and holds no join.
func (l *loop) joinedRecord() (peerengine.Record, bool, error) {
	d := l.discovery
	record, err := peerengine.ReadRecord(d.Dirs)
	if err != nil {
		d.warnOnce("record", "peerservice: the peer record is not read", err)
		return peerengine.Record{}, false, nil
	}
	d.clearWarning("record")
	if !record.Joined {
		return peerengine.Record{}, false, ErrNotJoined
	}
	return record, true, nil
}

// kicked dials each online peer of the current status at once.
// A kick never changes the wait for the next read.
// It returns ErrNotJoined on a machine that has not joined.
func (l *loop) kicked() error {
	d := l.discovery
	_, read, err := l.joinedRecord()
	if err != nil {
		return err
	}
	if !read {
		return nil
	}
	l.dialSSHPeers(true)
	l.dialAll(d.currentStatus().Dials(), true)
	return nil
}

// refresh reads what discovery listens and dials on, acts on it and returns the wait until the next read.
// It returns ErrNotJoined on a machine that has not joined, before it listens or dials.
func (l *loop) refresh() (time.Duration, error) {
	d := l.discovery
	record, read, err := l.joinedRecord()
	if err != nil {
		return 0, err
	}
	l.listenSocket()
	if read {
		l.meetLocalNetwork(record)
	}
	l.dialSSHPeers(false)
	if d.HiddenSource && !l.bindBehindProxy() {
		return statusRetry, nil
	}

	status, err := d.Status(l.ctx)
	switch {
	case errors.Is(err, tailnet.ErrStaleFeed):
		d.setStatus(tailnet.Status{})
		d.warnOnce("feed", "peerservice: the status feed of the Windows host is not read, so no discovery round dials a peer of the status; "+
			FeedWayForward(record.Mode == peerengine.ModeOwnUser), nil)
		return statusRecheck, nil
	case err != nil && !errors.Is(err, tailnet.ErrNoTailscale):
		d.warnOnce("status", "peerservice: the tailnet status is not read; discovery reads it again in ten seconds", err)
		return statusRetry, nil
	case err != nil || !status.Discovers():
		d.setStatus(tailnet.Status{})
		d.closeLinksNotAdmitted(func(netip.Addr) bool { return false })
		if !d.HiddenSource {
			l.bind(nil)
		}
		d.warnOnce("idle", "peerservice: this machine runs no discovery, since it has no tailscale, no tailnet address or a tag; "+
			"way forward: join this machine to the tailnet untagged, "+
			"link it with a machine `lym peer list` finds on the local network, "+
			"or link it with a machine over SSH with `lym peer join --ssh <destination>`", nil)
		return statusRecheck, nil
	}
	d.clearWarning("status")
	d.clearWarning("idle")
	d.clearWarning("feed")
	d.setStatus(status)
	d.closeLinksNotAdmitted(status.Admits)
	// Behind a port proxy the status names the host's addresses, which this machine does not hold.
	if !d.HiddenSource {
		l.bind(status.Self.Addresses)
	}
	l.dialAll(status.Dials(), false)
	return statusRecheck, nil
}

// bindBehindProxy listens on the address the port proxy reaches, and reports false when it cannot be read.
func (l *loop) bindBehindProxy() bool {
	d := l.discovery
	readAddress := d.WSLAddress
	if readAddress == nil {
		readAddress = distroAddress
	}
	address, err := readAddress()
	if err != nil {
		d.warnOnce("wsl-address", "peerservice: the distribution's address is not read; discovery listens on nothing", err)
		return false
	}
	d.clearWarning("wsl-address")
	l.bind([]netip.Addr{address})
	return true
}

// FeedWayForward returns the way forward for a WSL distribution that gets nothing from its Windows host.
// ownUser says the machine serves under the operator's own user, which has no Windows script.
func FeedWayForward(ownUser bool) string {
	if ownUser {
		return "way forward: the operator, from a shell outside any lym session, runs `lym peer join --ssh <destination>`, " +
			"or installs tailscale in this distribution and runs `systemctl --user restart " + netdirs.PeerServiceUnitName + "`"
	}
	return "way forward: on the Windows host of a farm turn the farm on with the desktop shortcut `" + peerengine.FarmShortcutName + "`, " +
		"on another run `schtasks /run /tn \"" + peerengine.TailnetFeedTask + "\"`, " +
		"and when that is missing or does not help, run the Windows script, which `lym peer start` writes"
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
	l.acceptEach(listener, func(conn net.Conn) {
		if !l.admits(conn) {
			_ = conn.Close()
			return
		}
		remote, _ := remoteAddress(conn)
		l.answer(conn, func(err error) { l.discovery.noteExchange(remote, err) }, connectionRoute{})
	})
}

// acceptEach hands each connection of listener to take until the listener closes.
func (l *loop) acceptEach(listener net.Listener, take func(net.Conn)) {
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
		take(conn)
	}
}

// answer runs the exchange of the answering side on conn, which came by way, and hands its error to note.
// It closes conn at once when as many connections are being opened as may be.
func (l *loop) answer(conn net.Conn, note func(error), way connectionRoute) {
	select {
	case l.slots <- struct{}{}:
	default:
		_ = conn.Close()
		return
	}
	l.work.Add(1)
	go func() {
		defer l.work.Done()
		defer func() { <-l.slots }()
		note(l.discovery.exchange(l.ctx, conn, way))
	}()
}

// admits reports whether discovery answers conn.
// Behind a port proxy it answers every connection, and elsewhere one from a peer of the status.
func (l *loop) admits(conn net.Conn) bool {
	if l.discovery.HiddenSource {
		return true
	}
	address, ok := remoteAddress(conn)
	return ok && l.discovery.currentStatus().Admits(address)
}

// dialAll starts a round of dials to the addresses no link is open to.
// While a round runs, a call with again set asks that round to run once more with the current status's addresses.
// Leave again unset for a timed read, so that unreachable peers cost one round a minute at most.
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

// dialRound dials each of addresses that no link is open to and opens each connection.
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
		d.noteExchange(address, d.exchange(l.ctx, conn, connectionRoute{address: address}))
	}
}

// stop ends every link, closes every listener and waits for the work that ran.
func (l *loop) stop() {
	l.cancel()
	for _, listener := range l.listeners {
		_ = listener.Close()
	}
	if l.socket != nil {
		_ = l.socket.Close()
	}
	if l.discovery.Local != nil {
		_ = l.discovery.Local.Close()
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
		d.warnOnce(key, "peerservice: a connection with a peer opened no link", err)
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

// setStatus keeps status as the one admission and learning are decided by.
// A status that gives this machine no IPv4 address leaves the host address as it was.
func (d *Discovery) setStatus(status tailnet.Status) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.status = status
	if at := slices.IndexFunc(status.Self.Addresses, netip.Addr.Is4); at >= 0 {
		d.host = status.Self.Addresses[at].String()
	}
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

// mailAfterFunc returns mailAfter, or time.After when it is nil.
func (d *Discovery) mailAfterFunc() func(time.Duration) <-chan time.Time {
	if d.mailAfter == nil {
		return time.After
	}
	return d.mailAfter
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
