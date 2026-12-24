// multicast.go carries announcements by multicast on each interface of this machine that has a private address.

package peerservice

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sync"

	"github.com/Knatte18/lymnet/netdirs"
)

// errHiddenByWindows says why a WSL distribution takes no part in finding machines on the local network.
var errHiddenByWindows = errors.New("the Windows host hides this WSL distribution from the local network; " +
	"way forward: link it with `lym peer join --ssh <destination>`")

// errNoLocalNetwork says this machine is on no local network.
var errNoLocalNetwork = errors.New("no interface of this machine that is up and multicasts has a private IPv4 address; " +
	"way forward: connect it to the local network, or link it with `lym peer join --ssh <destination>`")

// Multicast is the LocalNetwork of the interfaces of this machine that have a private IPv4 address.
// The tailnet's interface has none.
// The zero Multicast is ready for use, and it must not be copied.
type Multicast struct {
	mu        sync.Mutex
	listeners map[localInterface]*net.UDPConn
	reading   sync.WaitGroup
}

// localInterface is an interface of this machine with one of its private addresses.
type localInterface struct {
	name    string
	address netip.Addr
}

// localInterfaces returns the interfaces of this machine that are on a local network.
func localInterfaces() ([]localInterface, error) {
	if InWSL() {
		return nil, errHiddenByWindows
	}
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
				local = append(local, localInterface{name: held.Name, address: prefix.Addr()})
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
// It fails when it can listen on no interface.
func (m *Multicast) Listen(take func(from netip.Addr, packet []byte)) error {
	wanted, wantedErr := localInterfaces()
	m.mu.Lock()
	defer m.mu.Unlock()
	still := map[localInterface]bool{}
	for _, held := range wanted {
		still[held] = true
	}
	for held, conn := range m.listeners {
		if !still[held] {
			_ = conn.Close()
			delete(m.listeners, held)
		}
	}
	if wantedErr != nil {
		return wantedErr
	}
	var failures []error
	for _, held := range wanted {
		if m.listeners[held] != nil {
			continue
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

// listenOn listens for announcements on held; the caller holds mu.
func (m *Multicast) listenOn(held localInterface, take func(from netip.Addr, packet []byte)) error {
	on, err := net.InterfaceByName(held.name)
	if err != nil {
		return fmt.Errorf("find the interface %s: %w", held.name, err)
	}
	conn, err := net.ListenMulticastUDP("udp4", on, multicastGroup())
	if err != nil {
		return fmt.Errorf("listen for announcements on the interface %s: %w", held.name, err)
	}
	if m.listeners == nil {
		m.listeners = map[localInterface]*net.UDPConn{}
	}
	m.listeners[held] = conn
	m.reading.Go(func() { m.read(held, conn, take) })
	return nil
}

// read hands each packet of conn to take until conn closes.
// After a read that failed otherwise, the next Listen listens on the interface anew.
func (m *Multicast) read(held localInterface, conn *net.UDPConn, take func(from netip.Addr, packet []byte)) {
	// One byte past the cap tells a longer packet from one that fits.
	packet := make([]byte, announcementCap+1)
	for {
		size, from, err := conn.ReadFromUDPAddrPort(packet)
		if err != nil {
			break
		}
		take(from.Addr(), packet[:size])
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.listeners[held] == conn {
		_ = conn.Close()
		delete(m.listeners, held)
	}
}

// Announce implements LocalNetwork.
// It fails when it can send on no interface.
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

// Close implements LocalNetwork.
func (m *Multicast) Close() error {
	m.mu.Lock()
	for held, conn := range m.listeners {
		_ = conn.Close()
		delete(m.listeners, held)
	}
	m.mu.Unlock()
	m.reading.Wait()
	return nil
}
