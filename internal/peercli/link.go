// link.go runs the link verb, the forced command under which an admitted peer's login reaches the peer service.
// It also reads this machine's live hubs with part of their gate config.

package peercli

import (
	"context"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gatecli"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
)

// linkedHub is one live hub of this machine with the part of its gate config that decides where its runs may go.
type linkedHub struct {
	Shortname string
	// Prime is the hub's prime worktree, where its config is set and its listener runs.
	Prime *lymcwd.Location
	// Enabled is gate.farm.enabled.
	Enabled bool
	// Languages are the hub's language rows, in the order of the language table.
	Languages []linkedLanguage
	// Paired says the hub holds a farm token.
	Paired bool
	// Origin is the hub's origin repository without credentials, empty when it does not read.
	Origin string
	// Packages are the OS packages a machine needs to run the hub's work.
	Packages []string
	// Slots is gate.slots, how many gate runs the hub executes at once on this machine.
	Slots int
	// RetiredFarmSlots is the retired gate.farm.slots the machine file still sets, 0 when it sets none.
	RetiredFarmSlots int
}

// linkedLanguage is one language row of a hub.
type linkedLanguage struct {
	Row string
	// Farms says the row names a farm language, so its tier runs may leave this machine.
	Farms bool
}

// linkedLanguages returns the language rows of the hub of config.
func linkedLanguages(config gateslot.Config) []linkedLanguage {
	var languages []linkedLanguage
	for _, name := range config.HubLanguages() {
		row, _ := config.Languages.Lookup(name)
		languages = append(languages, linkedLanguage{Row: name, Farms: row.Gate.FarmLanguage != ""})
	}
	return languages
}

// liveHubs returns every live hub of this machine's record of hubs, in shortname order.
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
			logger.Warn("peer: a hub's prime does not read, so the hub is left out", "hub", entry.HubPath, "err", err)
			continue
		}
		config, err := gateslot.LoadConfig(fabricengine.ConfigDirs(prime))
		if err != nil {
			logger.Warn("peer: a hub's gate config does not read, so the hub is left out", "hub", entry.HubPath, "err", err)
			continue
		}
		origin, err := fabricengine.HubOriginURL(entry.HubPath)
		if err != nil {
			logger.Warn("peer: a hub's origin does not read", "hub", entry.HubPath, "err", err)
		}
		hubs = append(hubs, linkedHub{
			Shortname: entry.Shortname, Prime: prime, Enabled: config.Farm.Enabled, Languages: linkedLanguages(config),
			Paired: gatecli.FarmPaired(prime),
			Origin: peerengine.StripOriginCredentials(origin), Packages: config.OfferPackages(), Slots: config.Slots,
			RetiredFarmSlots: config.RetiredFarmSlots,
		})
	}
	return hubs, nil
}

// runLink serves the command a peer's login asked for and returns the exit code.
// It serves `peer` alone, for a peer that this joined machine admitted over SSH.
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
	if strings.TrimSpace(command) != peerengine.LinkPeer {
		return outputErr(out, "link", "the command "+strconv.Quote(command)+" is not one this verb serves; way forward: ask for `"+
			peerengine.LinkPeer+"`, as the lym of this build does on "+peer)
	}
	if !record.Joined || !record.Peers[at].SSHLink.Admitted {
		return outputErr(out, "link", "this machine admitted no login of "+peer+" over SSH; way forward: the operator runs "+
			"`lym peer join --ssh <destination>` on "+peer+" from a shell outside any lym session")
	}
	return relayPeerSession(ctx, in, out, dirs)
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
