// farmpeer.go chooses the approved peer a hub's farm paths go to and words why a hub has none.
// The chosen peer's destination replaces gate.farm.ssh as the farm machine every farm path starts and forwards to.

package gatecli

import (
	"fmt"
	"path"
	"strings"

	"github.com/Knatte18/loomyard/internal/farmcore"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/peerengine"
)

// resolvePeer returns the peer the hub of cfg sends its farm runs to, chosen from this machine's peer record.
// A record that cannot be read is an error.
func resolvePeer(cfg gateslot.Config) (farmcore.PeerChoice, error) {
	machine, err := machinename.Name()
	if err != nil {
		return farmcore.PeerChoice{}, fmt.Errorf("read this machine's name: %w", err)
	}
	dirs, err := peerengine.UserDirs()
	if err != nil {
		return farmcore.PeerChoice{}, err
	}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return farmcore.PeerChoice{}, err
	}
	entries := make([]farmcore.PeerEntry, len(record.Peers))
	for i, peer := range record.Peers {
		entries[i] = farmcore.PeerEntry{Name: peer.Name, Destination: peer.SSH}
	}
	return farmcore.ChoosePeer(farmcore.PeerFacts{
		Machine: machine, FarmUser: lymdirs.FarmUserName, Peers: cfg.Farm.Peers, SSH: cfg.Farm.SSH, Entries: entries,
	}), nil
}

// choosePeerFarm returns cfg with gate.farm.ssh replaced by the chosen peer's destination, and the choice.
// A barred choice leaves cfg as it was.
// A record that cannot be read reads as no approved peer, and its error is named in the choice's cause.
func choosePeerFarm(cfg gateslot.Config) (gateslot.Config, farmcore.PeerChoice) {
	choice, err := resolvePeer(cfg)
	if err != nil {
		logger.Debug("gate farm: the peer record cannot be read, so the hub has no peer", "err", err)
		return cfg, farmcore.PeerChoice{Bar: farmcore.PeerNoneApproved, RecordError: err.Error()}
	}
	if choice.Bar == farmcore.PeerChosen {
		cfg.Farm.SSH = choice.Destination
	}
	return cfg, choice
}

// otherPeerLine returns why a pairing that passed --ssh as asked starts no server when peer is chosen elsewhere.
// The line names the way forward.
// It returns "" for a peer at the asked destination, for no chosen peer and for an empty asked.
func otherPeerLine(asked string, peer farmcore.PeerChoice) string {
	if asked == "" || peer.Bar != farmcore.PeerChosen || asked == peer.Destination {
		return ""
	}
	first, firstParsed := farmcore.ParseDestination(asked)
	second, secondParsed := farmcore.ParseDestination(peer.Destination)
	if firstParsed && secondParsed && first == second {
		return ""
	}
	return fmt.Sprintf("the farm's server is not started: --%s names %s, while the hub's chosen peer is %s at %s; "+
		"way forward: pass --%s %s, or approve the machine at %s as a peer on both machines with `lym peer offer` and `lym peer approve`, "+
		"each the operator's step from a shell outside any lym session",
		sshFlag, asked, peer.Name, peer.Destination, sshFlag, peer.Destination, asked)
}

// peerCause returns why choice, a barred choice for the hub of cfg, leaves the hub's runs on this machine.
// It names the way forward too.
// Every step it names is the operator's, run from a shell outside any lym session.
func peerCause(choice farmcore.PeerChoice, cfg gateslot.Config) string {
	switch choice.Bar {
	case farmcore.PeerNoneApproved:
		if choice.RecordError != "" {
			return fmt.Sprintf("the hub's peer cannot be resolved: %s; way forward: fix what the error names, then re-run the same command", choice.RecordError)
		}
		farm := farmMachinesNamed(cfg)
		return fmt.Sprintf("this machine approves no peer, so no tier run of the hub leaves it; way forward, each step the operator's from a shell outside any lym session: "+
			"install lym on %s and have it trust the release key with `lym machine release trust`, "+
			"run `lym peer offer` and `lym peer approve` on both machines, "+
			"then run the peer setup script of %s once, a one-time step per pair of machines that changes no config while the offer's destination matches %s",
			farm, farm, keyName(gateslot.FarmSSHKey))
	case farmcore.PeerSSHUnmatched:
		return fmt.Sprintf("%s matches %d of the peers this machine approves by user, host and port, and %s is unset; "+
			"way forward: set %s from the prime to the peers the hub's runs may go to, for example `lym config gate --set %s=[<peer>]`",
			keyName(gateslot.FarmSSHKey), choice.SSHMatches, keyName(gateslot.FarmPeersKey), keyName(gateslot.FarmPeersKey), gateslot.FarmPeersKey)
	case farmcore.PeerUnlisted:
		if len(choice.Unapproved) == 0 {
			return fmt.Sprintf("%s names no machine but this one; way forward, the operator's or the hub orch's step: "+
				"add another peer to it from the prime with `lym config gate --set %s=[<peer>]`",
				keyName(gateslot.FarmPeersKey), gateslot.FarmPeersKey)
		}
		return fmt.Sprintf("%s names %s, which this machine approves no peer of; "+
			"way forward: the operator runs `lym peer approve` for each from a shell outside any lym session, once its operator has run `lym peer offer`",
			keyName(gateslot.FarmPeersKey), strings.Join(choice.Unapproved, ", "))
	case farmcore.PeerUnreachable:
		return fmt.Sprintf("this lym reaches a peer only at an SSH destination of the farm user %s, and %s takes no connection there; "+
			"way forward, each step the operator's from a shell outside any lym session: %s",
			lymdirs.FarmUserName, strings.Join(choice.Skipped, ", "), strings.Join(reapprovalSteps(choice.Skipped), "; "))
	}
	panic(fmt.Sprintf("gate farm: peer bar %d has no cause", choice.Bar))
}

// reapprovalSteps returns, for each of peers, the offer it makes with a farm user destination and the approval here.
// The approval names the hubs and the slot cap this machine already accepts from the peer.
// An approval without them replaces both.
func reapprovalSteps(peers []string) []string {
	machine, err := machinename.Name()
	if err != nil {
		machine = "<this machine>"
	}
	var record peerengine.Record
	dirs, err := peerengine.UserDirs()
	if err == nil {
		record, err = peerengine.ReadRecord(dirs)
	}
	if err != nil {
		logger.Debug("gate farm: the peer record cannot be read, so the approval steps name no hub or cap", "err", err)
	}
	steps := make([]string, 0, len(peers))
	for _, name := range peers {
		var accepted string
		for _, peer := range record.Peers {
			if peer.Name != name {
				continue
			}
			origins := make([]string, len(peer.Hubs))
			for i, hub := range peer.Hubs {
				origins[i] = hub.Origin
			}
			if len(origins) > 0 {
				accepted = " --hubs " + strings.Join(origins, ",")
			}
			accepted += fmt.Sprintf(" --slots %d", max(peer.Slots, 1))
		}
		steps = append(steps, fmt.Sprintf("on %s run `lym peer offer %s --ssh ssh://%s@<host>:<port>`, then here `lym peer approve %s --offer <token>%s`",
			name, machine, lymdirs.FarmUserName, name, accepted))
	}
	return steps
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

// farmStartScriptPath returns the path of pairing's start script on the farm machine.
// It lies in a directory of the pairing's peer, since two peers' hubs may share a short name.
// The script's log is that path with lymdirs.FarmStartLogSuffix.
func farmStartScriptPath(pairing farmwire.Pairing) string {
	return path.Join(pairing.InstallDir, pairing.Peer, lymdirs.FarmStartScriptPrefix+pairing.Hub)
}
