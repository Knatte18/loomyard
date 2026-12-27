// localnetwork.go announces this machine on its local networks and keeps the machines it hears there.
// It also finds the present address of a peer whose host key is recorded, and reads the host key a found machine shows.

package peerservice

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/Knatte18/lymnet/internal/records"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/sshdest"
)

const (
	// announcementLabel opens every announcement, so that a packet of another program is told apart.
	announcementLabel = "lym-peer-lan-1"
	// announcementCap is the most bytes an announcement takes.
	announcementCap = 512
	// heardFor is how long after its last announcement a machine counts as found, some rounds of announcements.
	heardFor = 5 * time.Minute
	// heardCap is the most announcements that are kept at once, since anyone on the network can send them.
	// The one heard longest ago makes room for a new one.
	heardCap = 64
	// heardPerAddress is the most announcements that are kept of one source address.
	heardPerAddress = 4
	// loginsPerRound is the most heard addresses one round tries for one peer.
	loginsPerRound = 3
	// hostKeyBound bounds the read of a machine's host key.
	hostKeyBound = 10 * time.Second
	// defaultSSHPort is the SSH port of a machine whose record names none.
	defaultSSHPort = 22
	// hostKeyFile holds the public half of the host key this machine's sshd shows.
	hostKeyFile = "/etc/ssh/ssh_host_ed25519_key.pub"
)

// hostKeyFingerprint is the text form of a host key's SHA-256 fingerprint.
var hostKeyFingerprint = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`)

// LocalPacket is a packet that arrived from a local network.
type LocalPacket struct {
	// From is the address it came from.
	From netip.Addr
	// Content is valid only until the function that was handed the packet returns.
	Content []byte
	// Answer sends a packet back to where this one came from, and is nil when this machine cannot.
	Answer func(packet []byte) error
}

// LocalNetwork carries announcements between the machines of the local networks this machine is on.
type LocalNetwork interface {
	// Listen hands each packet that arrives to take until Close.
	// A later call follows a change of this machine's networks.
	Listen(take func(LocalPacket)) error
	// Announce sends packet once on each local network.
	Announce(packet []byte) error
	// Close ends the listening and returns once take is called no more.
	Close() error
}

// LocalMachine is a joined machine that announced itself on a local network.
// Nothing proves an announcement, so each field is what the announcement says.
type LocalMachine struct {
	// Machine is the machine's name.
	Machine string `json:"machine"`
	// Address is the address the announcement came from, with the announced SSH port.
	Address netip.AddrPort `json:"address"`
	// HostKey is the SHA-256 fingerprint of the machine's SSH host key.
	HostKey string `json:"host_key"`
	// Heard is when the machine last announced itself.
	Heard time.Time `json:"heard"`
}

// LocalFinding is what this machine hears on its local networks.
type LocalFinding struct {
	// Machines are the machines found, by name.
	// A name that several host keys claim has one entry for each.
	Machines []LocalMachine `json:"machines"`
	// CannotAnnounce and CannotListen say why this machine does not do so, each empty when it does.
	CannotAnnounce string `json:"cannot_announce,omitempty"`
	CannotListen   string `json:"cannot_listen,omitempty"`
}

// Named returns the machines found under name.
func (f LocalFinding) Named(name string) []LocalMachine {
	return slices.DeleteFunc(slices.Clone(f.Machines), func(machine LocalMachine) bool { return machine.Machine != name })
}

// announcement is the content of a packet by which a machine announces itself.
type announcement struct {
	Protocol string `json:"protocol"`
	Machine  string `json:"machine"`
	SSHPort  uint16 `json:"ssh_port"`
	HostKey  string `json:"host_key"`
}

// localPaths returns the paths of the record of what dirs' machine hears and of its lock.
func localPaths(dirs peerengine.Dirs) (path, lock string) {
	path = filepath.Join(dirs.State, netdirs.PeersDirName, netdirs.PeerLocalStateName)
	return path, path + ".lock"
}

// ReadLocalFinding returns what the machine of dirs hears on its local networks at now.
// Of a machine that announced itself at several addresses it holds the latest.
func ReadLocalFinding(dirs peerengine.Dirs, now time.Time) (LocalFinding, error) {
	path, lock := localPaths(dirs)
	finding, _, err := records.ReadJSON[LocalFinding](path, lock)
	if err != nil {
		return LocalFinding{}, fmt.Errorf("peerservice: read the machines found on the local network: %w", err)
	}
	slices.SortStableFunc(finding.Machines, func(a, b LocalMachine) int {
		return cmp.Or(cmp.Compare(a.Machine, b.Machine), cmp.Compare(a.HostKey, b.HostKey), b.Heard.Compare(a.Heard))
	})
	finding.Machines = slices.DeleteFunc(finding.Machines, func(machine LocalMachine) bool { return now.Sub(machine.Heard) >= heardFor })
	finding.Machines = slices.CompactFunc(finding.Machines, func(a, b LocalMachine) bool {
		return a.Machine == b.Machine && a.HostKey == b.HostKey
	})
	return finding, nil
}

// LoginAt returns the SSH destination of user at address.
// With an empty user it names none, which leaves the login name to ssh.
func LoginAt(user string, address netip.AddrPort) string {
	destination := url.URL{Scheme: "ssh", Host: address.String()}
	if user != "" {
		destination.User = url.User(user)
	}
	return destination.String()
}

// AtLocalAddress reports whether the SSH destination names a private IPv4 address.
// Another machine may hold such an address later.
func AtLocalAddress(destination string) bool {
	_, address := readDestination(destination)
	return address.Is4() && address.IsPrivate()
}

// readDestination returns the login name destination holds, empty for none.
// It also returns the address its host is, the zero Addr for a host name.
func readDestination(destination string) (user string, address netip.Addr) {
	endpoint, named := sshdest.Parse(destination)
	if !named {
		endpoint, _ = sshdest.Parse("none@" + strings.TrimPrefix(destination, "ssh://"))
		endpoint.User = ""
	}
	address, err := netip.ParseAddr(endpoint.Host)
	if err != nil {
		return endpoint.User, netip.Addr{}
	}
	return endpoint.User, address
}

// ConfirmedHostKey returns the ed25519 host key that knownHosts, the content of a known-hosts file, holds.
// It returns the key as an authorized-keys line with its SHA-256 fingerprint, both empty when there is none.
func ConfirmedHostKey(knownHosts []byte) (line, fingerprint string, err error) {
	for {
		_, _, key, _, rest, err := ssh.ParseKnownHosts(knownHosts)
		if errors.Is(err, io.EOF) {
			return "", "", nil
		}
		if err != nil {
			return "", "", fmt.Errorf("read the confirmed host key: %w", err)
		}
		if key.Type() == ssh.KeyAlgoED25519 {
			return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))), ssh.FingerprintSHA256(key), nil
		}
		knownHosts = rest
	}
}

// ReadHostKey asks the SSH server of machine for its host key and returns it as an authorized-keys line.
// It logs in to nothing.
// The key it returns has the announced fingerprint.
func ReadHostKey(ctx context.Context, machine LocalMachine) (string, error) {
	dialer := net.Dialer{Timeout: hostKeyBound}
	conn, err := dialer.DialContext(ctx, "tcp", machine.Address.String())
	if err != nil {
		return "", fmt.Errorf("reach the SSH server of %s: %w", machine.Machine, err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(hostKeyBound)); err != nil {
		return "", fmt.Errorf("bound the read of the host key of %s: %w", machine.Machine, err)
	}
	var shown ssh.PublicKey
	errShown := errors.New("the host key is read")
	_, _, _, err = ssh.NewClientConn(conn, machine.Address.String(), &ssh.ClientConfig{
		HostKeyAlgorithms: []string{ssh.KeyAlgoED25519},
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			shown = key
			return errShown
		},
	})
	if shown == nil {
		return "", fmt.Errorf("read the host key of %s: %w", machine.Machine, err)
	}
	if got := ssh.FingerprintSHA256(shown); got != machine.HostKey {
		return "", fmt.Errorf("the machine at %s shows the host key %s, and %s announces %s", machine.Address, got, machine.Machine, machine.HostKey)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(shown))), nil
}

// ownHostKey returns the fingerprint of the host key this machine's sshd shows.
func ownHostKey() (string, error) {
	const wayForward = "way forward: install openssh-server on this machine, or join from this machine to the other one"
	line, err := os.ReadFile(hostKeyFile)
	if err != nil {
		return "", fmt.Errorf("this machine has no SSH host key to be logged in by: %w; %s", err, wayForward)
	}
	key, _, _, _, err := ssh.ParseAuthorizedKey(line)
	if err != nil {
		return "", fmt.Errorf("the SSH host key %s does not read: %w; %s", hostKeyFile, err, wayForward)
	}
	return ssh.FingerprintSHA256(key), nil
}

// meetLocalNetwork listens on this machine's local networks, announces it there and records what is heard.
// It does nothing without a LocalNetwork.
func (l *loop) meetLocalNetwork(record peerengine.Record) {
	d := l.discovery
	if d.Local == nil {
		return
	}
	cause := func(key, msg string, err error) string {
		if err == nil {
			d.clearWarning(key)
			return ""
		}
		d.warnOnce(key, msg, err)
		return err.Error()
	}
	cannotListen := cause("local listen", "peerservice: this machine hears no other on the local network", d.Local.Listen(d.hear))
	cannotAnnounce := cause("local announce", "peerservice: this machine is not announced on the local network", d.announce(record))

	d.localMu.Lock()
	defer d.localMu.Unlock()
	d.cannotAnnounce, d.cannotListen = cannotAnnounce, cannotListen
	d.recordHeard()
}

// announce announces this machine once on each local network, with the SSH port record names.
// The questions that arrive from then on get the same announcement as their answer, or none when there is none to make.
func (d *Discovery) announce(record peerengine.Record) error {
	packet, err := d.ownAnnouncement(record)
	d.localMu.Lock()
	d.announced = packet
	d.localMu.Unlock()
	if err != nil {
		return err
	}
	return d.Local.Announce(packet)
}

// ownAnnouncement returns the packet that announces this machine, with the SSH port record names.
func (d *Discovery) ownAnnouncement(record peerengine.Record) ([]byte, error) {
	readKey := d.HostKey
	if readKey == nil {
		readKey = ownHostKey
	}
	hostKey, err := readKey()
	if err != nil {
		return nil, err
	}
	port := uint64(defaultSSHPort)
	if record.SSHPort != "" {
		if port, err = strconv.ParseUint(record.SSHPort, 10, 16); err != nil {
			return nil, fmt.Errorf("read the recorded SSH port: %w; way forward: run `lym peer start --ssh-port <port>`", err)
		}
	}
	packet, err := json.Marshal(announcement{Protocol: announcementLabel, Machine: d.Machine, SSHPort: uint16(port), HostKey: hostKey})
	if err != nil {
		panic(err)
	}
	return packet, nil
}

// readAnnouncement returns the machine that packet, which came from the address from, announces.
// It reports false for a packet that is no announcement or that came from outside a local network.
func readAnnouncement(from netip.Addr, packet []byte) (LocalMachine, bool) {
	from = from.Unmap()
	var said announcement
	if len(packet) > announcementCap || !from.Is4() || !from.IsPrivate() || json.Unmarshal(packet, &said) != nil {
		return LocalMachine{}, false
	}
	if said.Protocol != announcementLabel || said.SSHPort == 0 ||
		!peerengine.ValidMachineName(said.Machine) || !hostKeyFingerprint.MatchString(said.HostKey) {
		return LocalMachine{}, false
	}
	return LocalMachine{Machine: said.Machine, Address: netip.AddrPortFrom(from, said.SSHPort), HostKey: said.HostKey}, true
}

// hear answers packet when it is a question, and otherwise keeps the machine it announces, and links nothing.
// It drops a new announcement of an address that already has the most one address may.
// A new address of a peer that no direct link is open to starts a round of logins at once.
// One that took another's place in a full table is recorded and tried at the next read alone,
// so a flood of announcements sets off no more work than the reads do.
func (d *Discovery) hear(packet LocalPacket) {
	if isLocalQuestion(packet.Content) {
		d.answerQuestion(packet)
		return
	}
	machine, ok := readAnnouncement(packet.From, packet.Content)
	if !ok || machine.Machine == d.Machine {
		return
	}
	d.localMu.Lock()
	d.forgetSilent()
	_, known := d.heard[machine]
	kept, displaced := true, false
	if !known {
		kept, displaced = d.makeRoomFor(machine)
	}
	if !kept {
		d.localMu.Unlock()
		return
	}
	if d.heard == nil {
		d.heard = map[LocalMachine]time.Time{}
	}
	d.heard[machine] = d.nowFunc()()
	atOnce := !known && !displaced
	if atOnce {
		d.recordHeard()
	}
	d.localMu.Unlock()

	if atOnce && d.awaitsAddress(machine) {
		d.Kick()
	}
}

// makeRoomFor reports whether the new machine may be kept.
// When the table is full it drops the one heard longest ago, which displaced reports.
// The caller holds localMu.
func (d *Discovery) makeRoomFor(machine LocalMachine) (kept, displaced bool) {
	ofAddress := 0
	var oldest LocalMachine
	var oldestHeard time.Time
	for held, heard := range d.heard {
		if held.Address.Addr() == machine.Address.Addr() {
			ofAddress++
		}
		if oldestHeard.IsZero() || heard.Before(oldestHeard) {
			oldest, oldestHeard = held, heard
		}
	}
	if ofAddress >= heardPerAddress {
		return false, false
	}
	if len(d.heard) < heardCap {
		return true, false
	}
	delete(d.heard, oldest)
	return true, true
}

// awaitsAddress reports whether machine shows the host key of a peer that no direct link is open to.
func (d *Discovery) awaitsAddress(machine LocalMachine) bool {
	record, err := peerengine.ReadRecord(d.Dirs)
	return err == nil && slices.ContainsFunc(record.Peers, func(peer peerengine.Peer) bool {
		return peer.SSHLink.HostKey == machine.HostKey && !d.linkedDirectly(peer.Name)
	})
}

// forgetSilent drops the machines that announced themselves too long ago; the caller holds localMu.
func (d *Discovery) forgetSilent() {
	now := d.nowFunc()()
	for machine, heard := range d.heard {
		if now.Sub(heard) >= heardFor {
			delete(d.heard, machine)
		}
	}
}

// recordHeard writes what this machine hears to its record; the caller holds localMu.
func (d *Discovery) recordHeard() {
	d.forgetSilent()
	finding := LocalFinding{Machines: []LocalMachine{}, CannotAnnounce: d.cannotAnnounce, CannotListen: d.cannotListen}
	for machine, heard := range d.heard {
		machine.Heard = heard
		finding.Machines = append(finding.Machines, machine)
	}
	path, lock := localPaths(d.Dirs)
	if err := records.WriteJSON(path, lock, finding); err != nil {
		d.warnOnce("local record", "peerservice: the machines found on the local network are not recorded", err)
		return
	}
	d.clearWarning("local record")
}

// loginsTo returns peer once for each destination a round logs in to it at, in order.
// A peer whose host key is recorded is logged in to at addresses that key was announced from, then where it is recorded.
// Of the announced addresses those chosen longest ago come first, and among them the latest heard.
// A recorded destination that names a host name and no user is logged in to as recorded alone.
func (d *Discovery) loginsTo(peer peerengine.Peer) []peerengine.Peer {
	if peer.SSHLink.HostKey == "" {
		return []peerengine.Peer{peer}
	}
	user, recorded := readDestination(peer.SSHLink.Destination)
	// Such a name may be an alias of the ssh configuration, whose user, port or jump host an announced address would lose.
	if user == "" && !recorded.IsValid() {
		return []peerengine.Peer{peer}
	}
	var logins []peerengine.Peer
	for _, address := range d.chooseAddresses(peer.SSHLink.HostKey) {
		login := peer
		login.SSHLink.Destination = LoginAt(user, address)
		logins = append(logins, login)
	}
	if !slices.ContainsFunc(logins, func(login peerengine.Peer) bool { return login.SSHLink == peer.SSHLink }) {
		logins = append(logins, peer)
	}
	return logins
}

// chooseAddresses returns the heard addresses of hostKey that one round tries, and counts them as tried now.
func (d *Discovery) chooseAddresses(hostKey string) []netip.AddrPort {
	d.localMu.Lock()
	defer d.localMu.Unlock()
	d.forgetSilent()
	var found []LocalMachine
	held := map[netip.AddrPort]bool{}
	for machine, heard := range d.heard {
		held[machine.Address] = true
		if machine.HostKey == hostKey {
			machine.Heard = heard
			found = append(found, machine)
		}
	}
	maps.DeleteFunc(d.tried, func(address netip.AddrPort, _ time.Time) bool { return !held[address] })
	slices.SortFunc(found, func(a, b LocalMachine) int {
		return cmp.Or(d.tried[a.Address].Compare(d.tried[b.Address]), b.Heard.Compare(a.Heard), a.Address.Compare(b.Address))
	})

	if d.tried == nil {
		d.tried = map[netip.AddrPort]time.Time{}
	}
	var chosen []netip.AddrPort
	for _, machine := range found[:min(len(found), loginsPerRound)] {
		d.tried[machine.Address] = d.nowFunc()()
		chosen = append(chosen, machine.Address)
	}
	return chosen
}
