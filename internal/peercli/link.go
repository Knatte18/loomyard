// link.go runs the link verb, the forced command under which a peer's login reaches this machine.
// It lists the hubs a peer may link to and relays a peer's session to one hub's listener.
// It also relays the session of a peer admitted over SSH to the peer service.

package peercli

import (
	"context"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gatecli"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
)

// linkedHub is one live hub of this machine with the part of its gate config that decides who may link to it.
type linkedHub struct {
	// Shortname is the hub's short name, which a peer's `hub` command names it by.
	Shortname string
	// Prime is the hub's prime worktree, where its config is set and its listener runs.
	Prime *lymcwd.Location
	// Enabled is gate.farm.enabled.
	Enabled bool
	// Peers is gate.farm.peers.
	Peers []string
	// Scoper is gate.scoper, the hub's row of the language table.
	Scoper string
	// SSH is gate.farm.ssh.
	SSH string
	// Listen is gate.farm.listen.
	Listen string
	// FarmLanguage says the hub's language row names a farm language.
	FarmLanguage bool
	// Origin is the hub's origin repository without credentials, empty when it does not read.
	Origin string
	// Packages are the OS packages a machine needs to run the hub's work.
	Packages []string
	// Slots is gate.slots, how many gate runs the hub executes at once on this machine.
	Slots int
	// RetiredFarmSlots is the retired gate.farm.slots the machine file still sets, 0 when it sets none.
	RetiredFarmSlots int
}

// liveHubs returns every live hub of this machine's record of hubs whose gate config reads, in shortname order.
// A hub whose prime or gate config does not read is left out, with the cause logged.
func liveHubs() ([]linkedHub, error) {
	dirs, err := netstate.PeerDirs()
	if err != nil {
		return nil, err
	}
	records, err := hubregistry.Open(dirs.State)
	if err != nil {
		return nil, err
	}
	entries, err := records.Live()
	if err != nil {
		return nil, err
	}
	var hubs []linkedHub
	for _, entry := range entries {
		prime, err := hubgeom.PrimeOfHub(entry.HubPath)
		if err != nil {
			logger.Warn("peer link: a hub's prime does not read, so no peer may link to it", "hub", entry.HubPath, "err", err)
			continue
		}
		config, err := gateslot.LoadConfig(fabricengine.ConfigDirs(prime))
		if err != nil {
			logger.Warn("peer link: a hub's gate config does not read, so no peer may link to it", "hub", entry.HubPath, "err", err)
			continue
		}
		origin, err := fabricengine.HubOriginURL(entry.HubPath)
		if err != nil {
			logger.Warn("peer link: a hub's origin does not read", "hub", entry.HubPath, "err", err)
		}
		hubs = append(hubs, linkedHub{
			Shortname: entry.Shortname, Prime: prime, Enabled: config.Farm.Enabled, Peers: config.Farm.Peers, Scoper: config.Scoper,
			SSH: config.Farm.SSH, Listen: config.Farm.Listen, FarmLanguage: config.Language().Gate.FarmLanguage != "",
			Origin: peerengine.StripOriginCredentials(origin), Packages: config.OfferPackages(), Slots: config.Slots,
			RetiredFarmSlots: config.RetiredFarmSlots,
		})
	}
	return hubs, nil
}

// admits reports whether the hub is on and names peer in gate.farm.peers.
func (h linkedHub) admits(peer string) bool {
	return h.Enabled && slices.Contains(h.Peers, peer)
}

// firstWrittenTo wraps a writer and records whether anything went through it.
type firstWrittenTo struct {
	out     io.Writer
	written bool
}

// Write implements io.Writer by forwarding to the wrapped writer.
func (w *firstWrittenTo) Write(p []byte) (int, error) {
	w.written = true
	return w.out.Write(p)
}

// runLink serves the command a peer's login asked for and returns the exit code.
// It refuses outside a login and for a peer this machine's record does not hold.
// It also refuses a command other than `peer`, `hubs` and `hub <shortname>`.
// It serves `peer` for a peer admitted over SSH alone.
// The other two need a machine joined with leave to send,
// and it refuses a hub that is unknown, off or does not name the peer.
func runLink(ctx context.Context, in io.Reader, out io.Writer, d deps, peer string) int {
	const sshWayForward = "way forward: sshd runs this verb for a peer's key, so ask from the peer's own session"
	command, connection := d.sshSession()
	if command == "" || connection == "" {
		return outputErr(out, "link", "no login asked for this command, since "+peerengine.OriginalCommandEnv+" and "+
			peerengine.ConnectionEnv+" are not both set; "+sshWayForward)
	}
	dirs, err := d.dirs()
	if err != nil {
		return outputErr(out, "link", err.Error())
	}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return outputErr(out, "link", err.Error())
	}
	at := slices.IndexFunc(record.Peers, func(linked peerengine.Peer) bool { return linked.Name == peer })
	if at < 0 {
		return outputErr(out, "link", "this machine is not linked with the machine "+peer+
			"; way forward: the operator runs `lym peer join` on "+peer+" from a shell outside any lym session")
	}
	words := strings.Fields(command)
	if len(words) == 1 && words[0] == peerengine.LinkPeer {
		if !record.Joined || !record.Peers[at].SSHLink.Admitted {
			return outputErr(out, "link", "this machine admitted no login of "+peer+" over SSH; way forward: the operator runs "+
				"`lym peer join --ssh <destination>` on "+peer+" from a shell outside any lym session")
		}
		return relayPeerSession(ctx, in, out, dirs)
	}
	if !record.Joined || !record.Send {
		return outputErr(out, "link", "this machine sends no tier run, so it hands no hub to "+peer+
			"; way forward: the operator runs `lym peer join --send` on this machine from a shell outside any lym session")
	}
	isHubs := len(words) == 1 && words[0] == peerengine.LinkHubs
	isHub := len(words) == 2 && words[0] == peerengine.LinkHub
	if !isHubs && !isHub {
		return outputErr(out, "link", fmt.Sprintf("the command %q is not one this verb serves; way forward: ask for `%s` or `%s <shortname>`",
			command, peerengine.LinkHubs, peerengine.LinkHub))
	}
	hubs, err := d.liveHubs()
	if err != nil {
		return outputErr(out, "link", err.Error())
	}
	if isHubs {
		holders := map[string]int{}
		for _, hub := range hubs {
			holders[hub.Shortname]++
		}
		names := []string{}
		for _, hub := range hubs {
			// A short name that more than one live hub holds is refused by `hub`, so it is not listed.
			if holders[hub.Shortname] == 1 && hub.admits(peer) {
				names = append(names, hub.Shortname)
			}
		}
		return output.Ok(out, map[string]any{peerEnvelopeKey: map[string]any{"hubs": names}})
	}
	hub, refusal := hubToLink(hubs, words[1], peer)
	if refusal != "" {
		return outputErr(out, "link", refusal)
	}
	relayed := &firstWrittenTo{out: out}
	if err := gatecli.RelayFarmLink(ctx, hub.Prime, peer, in, relayed); err != nil {
		if relayed.written {
			// The pairing is out and the stream belongs to the relay, so an envelope would corrupt it.
			logger.Warn("peer link: the relay ended", "hub", hub.Shortname, "peer", peer, "err", err)
			return 1
		}
		return outputErr(out, "link", err.Error())
	}
	return 0
}

// relayPeerSession copies the login's session to the running peer service and back until the service ends it.
// It returns the exit code.
func relayPeerSession(ctx context.Context, in io.Reader, out io.Writer, dirs peerengine.Dirs) int {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", peerservice.LinkSocketPath(dirs))
	if err != nil {
		return outputErr(out, "link", "no peer service runs on this machine ("+err.Error()+
			"); way forward: run `lym peer start` on this machine")
	}
	defer conn.Close()
	stopClosing := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopClosing()
	go func() {
		// A session that ends or breaks closes the service's input, which ends the link.
		_, _ = io.Copy(conn, in)
		if half, ok := conn.(*net.UnixConn); ok {
			_ = half.CloseWrite()
		}
	}()
	if _, err := io.Copy(out, conn); err != nil {
		logger.Warn("peer link: the session to the peer service ended", "err", err)
		return 1
	}
	return 0
}

// hubToLink returns the one live hub called name that peer may link to, or the refusal with its way forward.
func hubToLink(hubs []linkedHub, name, peer string) (linkedHub, string) {
	var named []linkedHub
	for _, hub := range hubs {
		if hub.Shortname == name {
			named = append(named, hub)
		}
	}
	switch {
	case len(named) == 0:
		return linkedHub{}, "no live hub of this machine has the short name " + name + "; way forward: ask for `" + peerengine.LinkHubs + "` and name one of those"
	case len(named) > 1:
		paths := make([]string, len(named))
		for at, hub := range named {
			paths[at] = hub.Prime.HubPath
		}
		return linkedHub{}, "no hub is linked, since " + hubregistry.SharedShortnameRefusal(name, paths)
	}
	hub := named[0]
	if !hub.Enabled {
		return linkedHub{}, "the hub " + name + " has " + gateslot.FarmEnabledKeyName() + " off; way forward: run `lym config gate --set " +
			gateslot.FarmEnabledKey + "=true` from " + hub.Prime.WorktreePath()
	}
	if !slices.Contains(hub.Peers, peer) {
		names := append(slices.Clone(hub.Peers), peer)
		return linkedHub{}, "the hub " + name + " does not name " + peer + " in " + gateslot.FarmPeersKeyName() +
			"; way forward: run `lym config gate --set '" + gateslot.FarmPeersKey + "=[" + strings.Join(names, ", ") + "]'` from " + hub.Prime.WorktreePath()
	}
	return hub, ""
}
