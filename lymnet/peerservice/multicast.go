// multicast.go carries announcements by multicast on each interface of this machine that has a private address.
// It also asks the machines there, by multicast and each known neighbour directly, and carries the answers.

package peerservice

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
)

const (
	// askAgain is the wait between two rounds of a question.
	askAgain = time.Second
	// neighbourCap is the most neighbours one round asks directly.
	neighbourCap = 256
	// unreachedNeighbour is the flags field of a neighbour whose hardware address the kernel does not know.
	unreachedNeighbour = "0x0"
)

// errNoLocalNetwork says this machine is on no local network.
var errNoLocalNetwork = errors.New("no interface of this machine that is up and multicasts has a private IPv4 address; " +
	"way forward: connect it to the local network, or link it with `lym peer join --ssh <destination>`")

// Multicast is the LocalNetwork and the LocalAsker of the interfaces of this machine that have a private IPv4 address.
// The tailnet's interface has none.
// The zero Multicast is ready for use,
// and it must not be copied.
type Multicast struct {
	mu        sync.Mutex
	listeners map[localInterface]*localListener
	// unanswered holds the interfaces whose direct socket did not open at the last try.
	unanswered map[localInterface]bool
	reading    sync.WaitGroup
}

// localInterface is an interface of this machine with one of its private addresses.
type localInterface struct {
	name    string
	address netip.Addr
	// network is the network the address lies in.
	network netip.Prefix
}

// localListener is what listens on one localInterface.
type localListener struct {
	// group takes what is sent to the multicast group, and direct what is sent to the interface's own address.
	// direct is nil where it did not open, and no question is then answered.
	group, direct *net.UDPConn
}

// close closes the sockets.
func (l *localListener) close() {
	_ = l.group.Close()
	if l.direct != nil {
		_ = l.direct.Close()
	}
}

// localInterfaces returns the interfaces of this machine that are on a local network.
func localInterfaces() ([]localInterface, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("list the network interfaces: %w", err)
	}
	var local []localInterface
	for _, held := range interfaces {
		if held.Flags&net.FlagUp == 0 || held.Flags&net.FlagMulticast == 0 || held.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, err := held.Addrs()
		if err != nil {
			// An interface may go away between the two reads.
			continue
		}
		for _, address := range addresses {
			prefix, err := netip.ParsePrefix(address.String())
			if err == nil && prefix.Addr().Is4() && prefix.Addr().IsPrivate() {
				local = append(local, localInterface{name: held.Name, address: prefix.Addr(), network: prefix.Masked()})
			}
		}
	}
	if len(local) == 0 {
		return nil, errNoLocalNetwork
	}
	return local, nil
}

// multicastGroup returns the address announcements are sent to.
func multicastGroup() *net.UDPAddr {
	return &net.UDPAddr{IP: net.ParseIP(netdirs.PeerLocalGroup), Port: netdirs.PeerLocalPort}
}

// Listen implements LocalNetwork.
func (m *Multicast) Listen(take func(LocalPacket)) error {
	wanted, wantedErr := localInterfaces()
	m.mu.Lock()
	defer m.mu.Unlock()
	still := map[localInterface]bool{}
	for _, held := range wanted {
		still[held] = true
	}
	for held, listener := range m.listeners {
		if !still[held] {
			listener.close()
			delete(m.listeners, held)
		}
	}
	if wantedErr != nil {
		return wantedErr
	}
	var failures []error
	for _, held := range wanted {
		if listener := m.listeners[held]; listener != nil {
			if listener.direct != nil {
				continue
			}
			// A listener that answers no question is made anew, which tries its direct socket again.
			listener.close()
			delete(m.listeners, held)
		}
		if err := m.listenOn(held, take); err != nil {
			failures = append(failures, err)
		}
	}
	if len(m.listeners) == 0 {
		return errors.Join(failures...)
	}
	return nil
}

// listenOn listens for announcements and questions on held;
// the caller holds mu.
func (m *Multicast) listenOn(held localInterface, take func(LocalPacket)) error {
	on, err := net.InterfaceByName(held.name)
	if err != nil {
		return fmt.Errorf("find the interface %s: %w", held.name, err)
	}
	group, err := net.ListenMulticastUDP("udp4", on, multicastGroup())
	if err != nil {
		return fmt.Errorf("listen for announcements on the interface %s: %w", held.name, err)
	}
	direct, err := listenDirect(held.address)
	// Hearing announcements does not depend on answering questions.
	if err != nil && !m.unanswered[held] {
		netlog.Warn("peerservice: questions on the local network are not answered", "interface", held.name, "err", err)
	}
	if m.listeners == nil {
		m.listeners = map[localInterface]*localListener{}
		m.unanswered = map[localInterface]bool{}
	}
	m.unanswered[held] = err != nil
	listener := &localListener{group: group, direct: direct}
	m.listeners[held] = listener
	m.reading.Go(func() { m.read(held, listener, group, take) })
	if direct != nil {
		m.reading.Go(func() { m.read(held, listener, direct, take) })
	}
	return nil
}

// listenDirect returns a socket that takes what is sent to address on the announcements' port.
// It shares that port with a socket bound to every address.
func listenDirect(address netip.Addr) (*net.UDPConn, error) {
	config := net.ListenConfig{Control: shareAddress}
	conn, err := config.ListenPacket(context.Background(), "udp4", netip.AddrPortFrom(address, netdirs.PeerLocalPort).String())
	if err != nil {
		return nil, err
	}
	return conn.(*net.UDPConn), nil
}

// read hands each packet of conn, a socket of listener, to take until conn closes.
// After a read that failed otherwise, the next Listen listens on the interface anew.
func (m *Multicast) read(held localInterface, listener *localListener, conn *net.UDPConn, take func(LocalPacket)) {
	readPackets(conn, func(from netip.AddrPort, content []byte) {
		packet := LocalPacket{From: from.Addr(), Content: content}
		// The group's socket also takes what arrives on another interface, whose own listener answers it.
		if held.network.Contains(from.Addr()) && listener.direct != nil {
			// A firewall on the way back takes an answer only from the address and port that were asked.
			packet.Answer = func(answer []byte) error {
				_, err := listener.direct.WriteToUDPAddrPort(answer, from)
				return err
			}
		}
		take(packet)
	})
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.listeners[held] == listener {
		listener.close()
		delete(m.listeners, held)
	}
}

// readPackets hands each packet of conn to take, with where it came from, until a read fails.
// The content is valid only until take returns.
func readPackets(conn *net.UDPConn, take func(from netip.AddrPort, content []byte)) {
	// One byte past the cap tells a longer packet from one that fits.
	content := make([]byte, announcementCap+1)
	for {
		size, from, err := conn.ReadFromUDPAddrPort(content)
		if err != nil {
			return
		}
		take(netip.AddrPortFrom(from.Addr().Unmap(), from.Port()), content[:size])
	}
}

// Announce implements LocalNetwork.
func (m *Multicast) Announce(packet []byte) error {
	local, err := localInterfaces()
	if err != nil {
		return err
	}
	var failures []error
	for _, held := range local {
		if err := announceFrom(held, packet); err != nil {
			failures = append(failures, fmt.Errorf("announce on the interface %s: %w", held.name, err))
		}
	}
	if len(failures) == len(local) {
		return errors.Join(failures...)
	}
	return nil
}

// announceFrom sends packet to the multicast group on the interface of held.
func announceFrom(held localInterface, packet []byte) error {
	// The kernel sends a multicast packet on the interface that holds the address the socket is bound to.
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: held.address.AsSlice()})
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = conn.WriteToUDP(packet, multicastGroup())
	return err
}

// Ask implements LocalAsker.
// Each round asks the multicast group and then each known neighbour at its own address.
func (m *Multicast) Ask(ctx context.Context, question []byte, take func(LocalPacket)) error {
	local, err := localInterfaces()
	if err != nil {
		return err
	}
	conns := map[localInterface]*net.UDPConn{}
	var reading sync.WaitGroup
	defer func() {
		for _, conn := range conns {
			_ = conn.Close()
		}
		reading.Wait()
	}()
	var failures []error
	for _, held := range local {
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: held.address.AsSlice()})
		if err != nil {
			failures = append(failures, fmt.Errorf("ask on the interface %s: %w", held.name, err))
			continue
		}
		conns[held] = conn
		reading.Go(func() {
			readPackets(conn, func(from netip.AddrPort, content []byte) { take(LocalPacket{From: from.Addr(), Content: content}) })
		})
	}
	if len(conns) == 0 {
		return askedNowhere(failures)
	}
	asked := false
	for {
		sent, unsent := sendQuestion(conns, question)
		asked = asked || sent
		select {
		case <-ctx.Done():
			if !asked {
				return askedNowhere(append(failures, unsent...))
			}
			return nil
		case <-time.After(askAgain):
		}
	}
}

// sendQuestion sends question once from each of conns, to the multicast group and to each known neighbour there.
// It reports whether any packet left, and why those to the group did not.
func sendQuestion(conns map[localInterface]*net.UDPConn, question []byte) (sent bool, unsent []error) {
	// A stateful firewall drops an answer to a multicast question, since it comes from an address that was not asked.
	// The answering machine must first resolve this one's address, which makes it a neighbour of this machine.
	neighbours := localNeighbours()
	for held, conn := range conns {
		if _, err := conn.WriteToUDP(question, multicastGroup()); err != nil {
			unsent = append(unsent, fmt.Errorf("ask on the interface %s: %w", held.name, err))
		} else {
			sent = true
		}
		for _, neighbour := range neighbours {
			if !held.network.Contains(neighbour) {
				continue
			}
			if _, err := conn.WriteToUDPAddrPort(question, netip.AddrPortFrom(neighbour, netdirs.PeerLocalPort)); err == nil {
				sent = true
			}
		}
	}
	return sent, unsent
}

// askedNowhere returns the error of a question that left on no network for failures, with the way forward.
func askedNowhere(failures []error) error {
	return fmt.Errorf("%w; way forward: fix what it names, or link the machine with `lym peer join --ssh <destination>`", errors.Join(failures...))
}

// localNeighbours returns the IPv4 addresses whose hardware address the kernel knows, up to the cap.
// It returns none on a system that lists no neighbours.
func localNeighbours() []netip.Addr {
	table, err := os.ReadFile(netdirs.NeighboursFile)
	if err != nil {
		return nil
	}
	var neighbours []netip.Addr
	for line := range strings.Lines(string(table)) {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[2] == unreachedNeighbour {
			continue
		}
		// The heading holds no address.
		if address, err := netip.ParseAddr(fields[0]); err == nil && len(neighbours) < neighbourCap {
			neighbours = append(neighbours, address)
		}
	}
	return neighbours
}

// Close implements LocalNetwork.
func (m *Multicast) Close() error {
	m.mu.Lock()
	for held, listener := range m.listeners {
		listener.close()
		delete(m.listeners, held)
	}
	m.mu.Unlock()
	m.reading.Wait()
	return nil
}
