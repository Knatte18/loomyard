// farmpeer.go chooses the linked peer a hub's farm paths go to and words why a hub has none.
// The chosen peer's destination replaces gate.farm.ssh as the farm machine every farm path starts and forwards to.
// A chosen peer that serves as its own user has no destination, since it dials this machine itself.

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
	"github.com/Knatte18/lymnet/sshdest"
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
			SSHOnly: peer.SSHOnly(),
		}
	}
	return farmcore.ChoosePeer(farmcore.PeerFacts{
		Machine: machine, FarmUser: lymdirs.FarmUserName, Peers: cfg.Farm.Peers, SSH: cfg.Farm.SSH, Entries: entries,
		Joined: record.Joined, Send: record.Send,
	}), nil
}

// choosePeerFarm returns cfg with gate.farm.ssh replaced by the chosen peer's destination, and the choice.
// A chosen peer that serves as its own user has no destination, so gate.farm.ssh reads empty.
// A barred choice leaves cfg as it was.
// A record that cannot be read reads as no linked peer, and its error is named in the choice's cause.
func choosePeerFarm(cfg gateslot.Config) (gateslot.Config, farmcore.PeerChoice) {
	choice, err := resolvePeer(cfg)
	if err != nil {
		logger.Debug("gate farm: the peer record cannot be read, so the hub has no peer", "err", err)
		return cfg, farmcore.PeerChoice{Bar: farmcore.PeerNoneLinked, RecordError: err.Error()}
	}
	if choice.Bar == farmcore.PeerChosen {
		cfg.Farm.SSH = choice.Destination
	}
	return cfg, choice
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

// otherPeerLine returns why a pairing that passed --ssh as asked starts no server when peer is chosen elsewhere.
// The line names the way forward.
// It returns "" for a peer at the asked destination, for no chosen peer and for an empty asked.
// A chosen peer that serves as its own user has no destination to match.
// Its line says that it dials this machine itself.
func otherPeerLine(asked string, peer farmcore.PeerChoice) string {
	if asked == "" || peer.Bar != farmcore.PeerChosen || asked == peer.Destination {
		return ""
	}
	if peer.OwnUser {
		return fmt.Sprintf("the farm's server is not started: --%s names %s, while the hub's chosen peer is %s, which serves as its own user and dials this machine itself; "+
			"way forward: run `lym gate farm pair` without --%s, then `lym machine start` on %s once the two machines are linked",
			sshFlag, asked, peer.Name, sshFlag, peer.Name)
	}
	first, firstParsed := sshdest.Parse(asked)
	second, secondParsed := sshdest.Parse(peer.Destination)
	if firstParsed && secondParsed && first == second {
		return ""
	}
	return fmt.Sprintf("the farm's server is not started: --%s names %s, while the hub's chosen peer is %s at %s; "+
		"way forward: pass --%s %s, or link the machine at %s with this one by `lym peer join` on both machines, "+
		"each the operator's step from a shell outside any lym session",
		sshFlag, asked, peer.Name, peer.Destination, sshFlag, peer.Destination, asked)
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
			"two joined machines then link by themselves, when both are untagged nodes of one tailnet user",
			farm)
	case farmcore.PeerSSHUnmatched:
		return fmt.Sprintf("%s matches %d of this machine's linked peers by user, host and port, and %s is unset; "+
			"way forward: set %s from the prime to the peers the hub's runs may go to, for example `lym config gate --set %s=[<peer>]`",
			keyName(gateslot.FarmSSHKey), choice.SSHMatches, keyName(gateslot.FarmPeersKey), keyName(gateslot.FarmPeersKey), gateslot.FarmPeersKey)
	case farmcore.PeerUnlisted:
		if len(choice.Unlinked) == 0 {
			return fmt.Sprintf("%s names no machine but this one; way forward, the operator's or the hub orch's step: "+
				"add another peer to it from the prime with `lym config gate --set %s=[<peer>]`",
				keyName(gateslot.FarmPeersKey), gateslot.FarmPeersKey)
		}
		return fmt.Sprintf("%s names %s, which this machine is not linked with; "+
			"way forward: the operator runs `lym peer join` on each of them from a shell outside any lym session",
			keyName(gateslot.FarmPeersKey), strings.Join(choice.Unlinked, ", "))
	case farmcore.PeerUnreachable:
		skipped := strings.Join(choice.Skipped, ", ")
		return fmt.Sprintf("this lym reaches a peer at an SSH destination of the farm user %s, or as its own user when %s names it, "+
			"and %s takes no connection either way; way forward, each step the operator's from a shell outside any lym session: "+
			"on %s run `lym peer start` and the root steps it prints, or `lym peer join --own-user` there and name it in %s here",
			lymdirs.FarmUserName, keyName(gateslot.FarmPeersKey), skipped, skipped, keyName(gateslot.FarmPeersKey))
	case farmcore.PeerNotFarming:
		return fmt.Sprintf("no linked peer the hub lists runs tier runs for this machine (%s), so no tier run of the hub leaves it; "+
			"way forward: the operator runs `%s` on such a peer from a shell outside any lym session, "+
			"keeping the names that peer covers already in the list, since the flag replaces it",
			strings.Join(choice.NotFarming, ", "), peerengine.FarmForCommand(nil, choice.Machine))
	case farmcore.PeerBlocksUs:
		return fmt.Sprintf("every linked peer the hub lists blocks this machine (%s), so no tier run of the hub leaves it; "+
			"way forward: the operator runs `lym peer block %s --remove` on such a peer from a shell outside any lym session",
			strings.Join(choice.Blocking, ", "), choice.Machine)
	case farmcore.PeerSSHOnly:
		return fmt.Sprintf("every linked peer the hub lists is linked over SSH alone (%s), and runs need both machines on one tailnet, "+
			"so no tier run of the hub leaves this machine; way forward: the operator joins both machines to one tailnet "+
			"as untagged nodes, from a shell outside any lym session", strings.Join(choice.SSHOnly, ", "))
	}
	panic(fmt.Sprintf("gate farm: peer bar %d has no cause", choice.Bar))
}

// farmMachinesNamed returns the farm machines the hub of cfg names: gate.farm.ssh's, or else each of gate.farm.peers.
func farmMachinesNamed(cfg gateslot.Config) string {
	switch {
	case cfg.Farm.SSH != "":
		return cfg.Farm.SSH
	case len(cfg.Farm.Peers) > 0:
		return strings.Join(cfg.Farm.Peers, ", ")
	}
	return "the farm machine"
}
