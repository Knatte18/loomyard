// hostnetwork.go carries the announcements of a WSL distribution through its Windows host.
// The host is on the local network, and the distribution is not.

package peerservice

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/lymnet/internal/records"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
)

// hostExchangeFor is how long what the Windows host and the distribution leave for each other counts.
const hostExchangeFor = 3 * time.Minute

// HostNetwork is the LocalNetwork of a WSL distribution, whose Windows host announces and listens for it.
// It takes what the host last handed over and leaves the packet the host is to announce.
// Its calls must not overlap.
type HostNetwork struct {
	// Dirs are the directories of this machine's peer link.
	Dirs peerengine.Dirs
	// taken is the time of the last exchange whose packets were taken.
	taken time.Time
}

// hostExchange is what the Windows host handed over in one exchange.
type hostExchange struct {
	// At is when it did so.
	At time.Time `json:"at"`
	// Port is the port of the host that leads to the distribution's SSH server, 0 for none.
	Port uint16 `json:"port"`
	// Heard are the packets the host heard since the exchange before.
	Heard []hostPacket `json:"heard"`
}

// hostPacket is a packet the Windows host heard, with the address it came from.
type hostPacket struct {
	From   netip.Addr `json:"from"`
	Packet []byte     `json:"packet"`
}

// hostAnnouncement is the packet the Windows host is to announce.
type hostAnnouncement struct {
	// At is when the peer service left it.
	At     time.Time `json:"at"`
	Packet []byte    `json:"packet"`
}

// hostPath returns the path of the record name in the peers directory of dirs, and the path of its lock.
func hostPath(dirs peerengine.Dirs, name string) (path, lock string) {
	path = filepath.Join(dirs.State, netdirs.PeersDirName, name)
	return path, path + ".lock"
}

// ExchangeWithHost stores what the Windows host of this WSL distribution heard on its local networks by now.
// It returns the packet the host is to announce there in standard base64, empty for none.
// port is the port of the host that leads to the distribution's SSH server, "0" for none.
// Only a packet that names that port is returned.
// Each of heard is the address a packet came from, a comma and the packet in standard base64.
// On a machine that has not joined it stores and returns nothing.
func ExchangeWithHost(dirs peerengine.Dirs, port string, heard []string, now time.Time) (string, error) {
	pointed, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return "", fmt.Errorf("peerservice: read the port that leads to this distribution: %w", err)
	}
	exchange := hostExchange{At: now, Port: uint16(pointed), Heard: make([]hostPacket, len(heard))}
	for i, entry := range heard {
		if exchange.Heard[i], err = parseHostPacket(entry); err != nil {
			return "", fmt.Errorf("peerservice: read what the Windows host heard: %w", err)
		}
	}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return "", fmt.Errorf("peerservice: %w", err)
	}
	if !record.Joined {
		return "", nil
	}
	path, lock := hostPath(dirs, netdirs.PeerHostExchangeName)
	if err := records.WriteJSON(path, lock, exchange); err != nil {
		return "", fmt.Errorf("peerservice: store what the Windows host heard: %w", err)
	}

	path, lock = hostPath(dirs, netdirs.PeerHostAnnouncementName)
	left, _, err := records.ReadJSON[hostAnnouncement](path, lock)
	if err != nil {
		return "", fmt.Errorf("peerservice: read the announcement of this machine: %w", err)
	}
	if pointed == 0 || now.Sub(left.At) >= hostExchangeFor || announcedPort(left.Packet) != exchange.Port {
		return "", nil
	}
	return base64.StdEncoding.EncodeToString(left.Packet), nil
}

// parseHostPacket reads an address, a comma and a packet in standard base64.
func parseHostPacket(entry string) (hostPacket, error) {
	from, encoded, _ := strings.Cut(entry, ",")
	address, err := netip.ParseAddr(from)
	if err != nil {
		return hostPacket{}, err
	}
	packet, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return hostPacket{}, fmt.Errorf("the packet from %s: %w", address, err)
	}
	return hostPacket{From: address, Packet: packet}, nil
}

// announcedPort returns the SSH port that packet announces, 0 when it is no announcement.
func announcedPort(packet []byte) uint16 {
	var said announcement
	if json.Unmarshal(packet, &said) != nil {
		return 0
	}
	return said.SSHPort
}

// lastExchange returns the last exchange with the Windows host, and an error with the way forward when it is too old.
func (h *HostNetwork) lastExchange() (hostExchange, error) {
	path, lock := hostPath(h.Dirs, netdirs.PeerHostExchangeName)
	exchange, _, err := records.ReadJSON[hostExchange](path, lock)
	if err != nil {
		return hostExchange{}, fmt.Errorf("read what the Windows host heard: %w", err)
	}
	if time.Since(exchange.At) < hostExchangeFor {
		return exchange, nil
	}
	record, err := peerengine.ReadRecord(h.Dirs)
	if err != nil {
		return hostExchange{}, err
	}
	if record.Mode == peerengine.ModeOwnUser {
		return hostExchange{}, errors.New("the Windows host hides this WSL distribution from the local network, " +
			"and a machine that serves under its own user has no Windows script; " +
			"way forward: link it with `lym peer join --ssh <destination>`")
	}
	return hostExchange{}, errors.New("the Windows host has not announced or listened for this WSL distribution " +
		"in the last three minutes; " + FeedWayForward(false) +
		"; the host's scripts write their errors to `%ProgramData%\\" + peerengine.HostScriptLog + "` on Windows")
}

// Listen implements LocalNetwork.
// It hands over the packets of the last exchange before it returns, each exchange once.
// None of them can be answered from here.
func (h *HostNetwork) Listen(take func(LocalPacket)) error {
	exchange, err := h.lastExchange()
	if err != nil {
		return err
	}
	if exchange.At.Equal(h.taken) {
		return nil
	}
	h.taken = exchange.At
	for _, heard := range exchange.Heard {
		take(LocalPacket{From: heard.From, Content: heard.Packet})
	}
	return nil
}

// Announce implements LocalNetwork.
// It leaves packet for the next exchange, also when it returns why the host announced none at the last one.
func (h *HostNetwork) Announce(packet []byte) error {
	path, lock := hostPath(h.Dirs, netdirs.PeerHostAnnouncementName)
	if err := records.WriteJSON(path, lock, hostAnnouncement{At: time.Now(), Packet: packet}); err != nil {
		return fmt.Errorf("leave the announcement for the Windows host: %w", err)
	}
	exchange, err := h.lastExchange()
	if err != nil {
		return err
	}
	switch named := announcedPort(packet); exchange.Port {
	case named:
		return nil
	case 0:
		return errors.New("the Windows host of a machine that runs no tier runs points no SSH port at its WSL distribution, " +
			"so no machine could log in; way forward: run `lym peer join <machine>` here, which links the other machine from this one")
	default:
		return fmt.Errorf("the Windows host points port %d at this WSL distribution, and this machine names port %d; "+
			"way forward: run the Windows script, which `lym peer start` writes", exchange.Port, named)
	}
}

// Close implements LocalNetwork.
// It takes back the packet left for the host.
func (h *HostNetwork) Close() error {
	path, _ := hostPath(h.Dirs, netdirs.PeerHostAnnouncementName)
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("take back the announcement left for the Windows host: %w", err)
	}
	return nil
}
