// farmpeer.go chooses the linked peer a hub's farm paths go to and words why a hub has none.
// It also tells this machine's peer service that a hub's farm listener has started.

package gatecli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
)

// resolvePeer returns the peers this machine's hubs send their farm runs to, chosen from its peer record.
// A peer serves as its own user when it said so over the link.
func resolvePeer() (farmcore.PeerChoice, error) {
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
		Machine: machine, FarmUser: lymdirs.FarmUserName, Entries: entries,
		Joined: record.Joined, Send: record.Send,
	}), nil
}

// choosePeerFarm returns the peer choice of every hub of this machine whose farm is on.
// A record that cannot be read reads as no linked peer, and its error is named in the choice's cause.
func choosePeerFarm() farmcore.PeerChoice {
	choice, err := resolvePeer()
	if err != nil {
		logger.Debug("gate farm: the peer record cannot be read, so the hub has no peer", "err", err)
		return farmcore.PeerChoice{Bar: farmcore.PeerNoneLinked, RecordError: err.Error()}
	}
	return choice
}

// signalListenerStarted has this machine's peer service connect the farms of a listener that has just started.
// A failure is only logged.
func signalListenerStarted() {
	dirs, err := netstate.PeerDirs()
	if err == nil {
		err = peerservice.SignalFarmListener(dirs)
	}
	if err != nil {
		logger.Warn("gate farm listen: the peer service is not told of this listener, so its farm connects when the service next tries", "err", err)
	}
}

// relayAwayCause returns why this machine does not reach peer while the relays that lead to it are away.
// It returns "" when none is.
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

// recordedKeepOffs returns the entries of this machine's peer record that keep language rows off it:
// each a row's name, or farmcore.KeepOffAll for every row.
// It returns none when the record cannot be read.
func recordedKeepOffs() []string {
	dirs, err := netstate.PeerDirs()
	if err != nil {
		return nil
	}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		logger.Debug("gate farm: the peer record cannot be read, so no row is kept off", "err", err)
		return nil
	}
	return record.KeptOff
}

// keepOffsOf returns the entries of this machine's peer record that keep the language row of run's tier off it.
// Those are the row itself and farmcore.KeepOffAll, each when the record holds it, the row's first.
// It returns none when no entry does.
func (e *execution) keepOffsOf(run tierRun) []string {
	var entries []string
	for _, entry := range []string{e.cfg.LanguageOf(run.tier).Name, farmcore.KeepOffAll} {
		if slices.Contains(e.keptOff, entry) {
			entries = append(entries, entry)
		}
	}
	return entries
}

// peerCause returns why choice, a barred choice, leaves the hub's runs on this machine, and the way forward.
// Except after a record error, each step is the operator's,
// run from a shell outside any session of the command-line tool.
func peerCause(choice farmcore.PeerChoice) string {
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
		return "this machine is linked with no peer, so no tier run of the hub leaves it; " +
			"way forward, each step the operator's from a shell outside any lym session: " +
			"install lym on the farm machine, run `lym peer join` on it, and `lym peer start` there and the root steps it prints; " +
			"two joined machines then link by themselves, when both are untagged nodes of one tailnet user, " +
			"on one local network `lym peer join <machine>` links the two, " +
			"and over an SSH login `lym peer join --ssh <destination>` does"
	case farmcore.PeerNotFarming:
		return fmt.Sprintf("no linked peer runs tier runs for this machine (%s), so no tier run of the hub leaves it; "+
			"way forward: the operator runs `%s` on such a peer from a shell outside any lym session, "+
			"keeping the names that peer covers already in the list, since the flag replaces it",
			strings.Join(choice.NotFarming, ", "), peerengine.FarmForCommand(nil, choice.Machine))
	case farmcore.PeerBlocksUs:
		return fmt.Sprintf("every linked peer blocks this machine (%s), so no tier run of the hub leaves it; "+
			"way forward: the operator runs `lym peer block %s --remove` on such a peer from a shell outside any lym session",
			strings.Join(choice.Blocking, ", "), choice.Machine)
	}
	panic(fmt.Sprintf("gate farm: peer bar %d has no cause", choice.Bar))
}
