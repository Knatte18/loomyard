// farmpeer.go chooses the linked peer a hub's farm paths go to and words why a hub has none.

package gatecli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
)

// resolvePeer returns the peers the hub of cfg sends its farm runs to, chosen from this machine's peer record.
// A peer serves as its own user when it said so over the link.
// A record that cannot be read is an error.
func resolvePeer(cfg gateslot.Config) (farmcore.PeerChoice, error) {
	machine, err := machinename.Name()
	if err != nil {
		return farmcore.PeerChoice{}, fmt.Errorf("read this machine's name: %w", err)
	}
	dirs, err := netstate.PeerDirs()
	if err != nil {
		return farmcore.PeerChoice{}, err
	}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return farmcore.PeerChoice{}, err
	}
	entries := make([]farmcore.PeerEntry, len(record.Peers))
	for i, peer := range record.Peers {
		entries[i] = farmcore.PeerEntry{
			Name: peer.Name, Destination: peer.SSH, OwnUser: peer.Mode == peerengine.ModeOwnUser, Farms: peer.Farms, BlockedBy: peer.BlockedBy,
		}
	}
	return farmcore.ChoosePeer(farmcore.PeerFacts{
		Machine: machine, FarmUser: lymdirs.FarmUserName, Peers: cfg.Farm.Peers, Entries: entries,
		Joined: record.Joined, Send: record.Send,
	}), nil
}

// choosePeerFarm returns the peer choice of the hub of cfg.
// A record that cannot be read reads as no linked peer, and its error is named in the choice's cause.
func choosePeerFarm(cfg gateslot.Config) farmcore.PeerChoice {
	choice, err := resolvePeer(cfg)
	if err != nil {
		logger.Debug("gate farm: the peer record cannot be read, so the hub has no peer", "err", err)
		return farmcore.PeerChoice{Bar: farmcore.PeerNoneLinked, RecordError: err.Error()}
	}
	return choice
}

// relayAwayCause returns why this machine does not reach peer while the relays that lead to it are away.
// It returns "" when none is, and when the peer record or the meetings cannot be read.
func relayAwayCause(peer string) string {
	dirs, err := netstate.PeerDirs()
	if err != nil {
		return ""
	}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		logger.Debug("gate farm: the peer record cannot be read, so no relay is named as away", "err", err)
		return ""
	}
	at := slices.IndexFunc(record.Peers, func(held peerengine.Peer) bool { return held.Name == peer })
	if at < 0 {
		return ""
	}
	meetings, err := peerservice.ReadMeetings(dirs)
	if err != nil {
		logger.Debug("gate farm: the meetings cannot be read, so no relay is named as away", "err", err)
		return ""
	}
	return peerservice.RelayAwayCause(peer, peerservice.AwayRelays(record.Peers[at], meetings))
}

// keptOffEntries returns the entries of this machine's peer record that keep the language row of cfg's hub off it.
// Those are the row itself and farmcore.KeepOffAll, each when the record holds it, the row's first.
// It returns none when no entry does, and when the record cannot be read, whose hub then has no peer to send a run to.
func keptOffEntries(cfg gateslot.Config) []string {
	dirs, err := netstate.PeerDirs()
	if err != nil {
		return nil
	}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		logger.Debug("gate farm: the peer record cannot be read, so no row is kept off", "err", err)
		return nil
	}
	var entries []string
	for _, entry := range []string{cfg.Scoper, farmcore.KeepOffAll} {
		if slices.Contains(record.KeptOff, entry) {
			entries = append(entries, entry)
		}
	}
	return entries
}

// peerCause returns why choice, a barred choice for the hub of cfg, leaves the hub's runs on this machine.
// It names the way forward too.
// Every step it names is the operator's, run from a shell outside any lym session.
func peerCause(choice farmcore.PeerChoice, cfg gateslot.Config) string {
	switch choice.Bar {
	case farmcore.PeerNotJoined:
		return "this machine has not joined, so no tier run of the hub leaves it; " +
			"way forward: the operator runs `lym peer join` on this machine from a shell outside any lym session"
	case farmcore.PeerNotSending:
		return "this machine may not send, so no tier run of the hub leaves it; " +
			"way forward: the operator runs `lym peer join --send` on this machine from a shell outside any lym session"
	case farmcore.PeerNoneLinked:
		if choice.RecordError != "" {
			return fmt.Sprintf("the hub's peer cannot be resolved: %s; way forward: fix what the error names, then re-run the same command", choice.RecordError)
		}
		farm := farmMachinesNamed(cfg)
		return fmt.Sprintf("this machine is linked with no peer, so no tier run of the hub leaves it; "+
			"way forward, each step the operator's from a shell outside any lym session: "+
			"install lym on %s, run `lym peer join` on it, and `lym peer start` there and the root steps it prints; "+
			"two joined machines then link by themselves, when both are untagged nodes of one tailnet user, "+
			"and on one local network `lym peer join <machine>` links the two",
			farm)
	case farmcore.PeerUnnamed:
		return fmt.Sprintf("%s is unset, so no tier run of the hub leaves this machine; "+
			"way forward: set it from the prime to the peers the hub's runs may go to, for example `lym config gate --set %s=[<peer>]`",
			keyName(gateslot.FarmPeersKey), gateslot.FarmPeersKey)
	case farmcore.PeerUnlisted:
		if len(choice.Unlinked) == 0 {
			return fmt.Sprintf("%s names no machine but this one; way forward, the operator's or the hub orch's step: "+
				"add another peer to it from the prime with `lym config gate --set %s=[<peer>]`",
				keyName(gateslot.FarmPeersKey), gateslot.FarmPeersKey)
		}
		return fmt.Sprintf("%s names %s, which this machine is not linked with; "+
			"way forward: the operator runs `lym peer join` on each of them from a shell outside any lym session",
			keyName(gateslot.FarmPeersKey), strings.Join(choice.Unlinked, ", "))
	case farmcore.PeerNotFarming:
		return fmt.Sprintf("no linked peer the hub lists runs tier runs for this machine (%s), so no tier run of the hub leaves it; "+
			"way forward: the operator runs `%s` on such a peer from a shell outside any lym session, "+
			"keeping the names that peer covers already in the list, since the flag replaces it",
			strings.Join(choice.NotFarming, ", "), peerengine.FarmForCommand(nil, choice.Machine))
	case farmcore.PeerBlocksUs:
		return fmt.Sprintf("every linked peer the hub lists blocks this machine (%s), so no tier run of the hub leaves it; "+
			"way forward: the operator runs `lym peer block %s --remove` on such a peer from a shell outside any lym session",
			strings.Join(choice.Blocking, ", "), choice.Machine)
	}
	panic(fmt.Sprintf("gate farm: peer bar %d has no cause", choice.Bar))
}

// farmMachinesNamed returns the peers gate.farm.peers of cfg names, or "the farm machine" when it names none.
func farmMachinesNamed(cfg gateslot.Config) string {
	if len(cfg.Farm.Peers) > 0 {
		return strings.Join(cfg.Farm.Peers, ", ")
	}
	return "the farm machine"
}
