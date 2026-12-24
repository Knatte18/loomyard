// localnetwork.go shows the machines found on the local network and settles the login of a join that names one.

package peercli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
)

// joinOverSSHCommand is the join that links a machine the local network does not lead to.
const joinOverSSHCommand = "`lym peer join --ssh <destination>`"

// foundMachine is a machine of the local network that a join names.
type foundMachine struct {
	name string
	// user is the login name there, empty for the operator's own.
	user string
}

// foundMachineOf reads the argument of a join: a machine's name, with a login name and an @ before it or without.
func foundMachineOf(argument string) foundMachine {
	if at := strings.LastIndex(argument, "@"); at >= 0 {
		return foundMachine{name: argument[at+1:], user: argument[:at]}
	}
	return foundMachine{name: argument}
}

// loginTo returns how a join logs in to the machine of the local network that named names.
// It asks the operator to confirm the machine's host key first.
// record is this machine's peer record before the join.
// It refuses a name no machine or more than one claims, and a machine whose host key is not the one it announces.
func loginTo(ctx context.Context, d deps, dirs peerengine.Dirs, record peerengine.Record, named foundMachine) (sshLogin, error) {
	if !record.Joined {
		return sshLogin{}, errors.New("this machine has not joined, so it hears no machine on the local network; " +
			"way forward: run `lym peer join` first, wait a minute, and then this join again")
	}
	finding, err := d.localFinding(dirs)
	if err != nil {
		return sshLogin{}, err
	}
	machines := finding.Named(named.name)
	switch {
	case len(machines) == 0 && finding.CannotListen != "":
		return sshLogin{}, errors.New("this machine hears no other on the local network: " + finding.CannotListen)
	case len(machines) == 0:
		var names []string
		for _, machine := range finding.Machines {
			names = append(names, machine.Machine)
		}
		return sshLogin{}, fmt.Errorf("no machine called %s is found on the local network; found: %s; "+
			"way forward: run `lym peer join` on that machine with its lym on, wait until `lym peer list` here shows it, "+
			"and then this join again, or run %s", named.name, listOrNone(slices.Compact(names)), joinOverSSHCommand)
	case len(machines) > 1:
		return sshLogin{}, fmt.Errorf("%s, so neither can be named; way forward: run %s with the address of the one to link",
			claimText(machines), joinOverSSHCommand)
	}
	found := machines[0]
	user := named.user
	if user == "" {
		if user, err = d.operator(); err != nil {
			return sshLogin{}, err
		}
	}
	hostKey, err := d.hostKeyOf(ctx, found)
	if err != nil {
		return sshLogin{}, fmt.Errorf("%w; way forward: see that %s runs an SSH server this machine reaches, "+
			"or run %s", err, found.Machine, joinOverSSHCommand)
	}
	yes, err := d.confirm(fmt.Sprintf("%s was found on the local network at %s.\nIt shows the host key %s, which is the one it announces.\n"+
		"Compare it on that machine with `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`.\n"+
		"A yes logs in there as %s.\n", found.Machine, found.Address, found.HostKey, user))
	if err != nil {
		return sshLogin{}, fmt.Errorf("read the operator's answer: %w", err)
	}
	if !yes {
		return sshLogin{}, errors.New("the answer was not yes, so nothing changed; way forward: " + joinAgain + " to be asked again")
	}
	return sshLogin{destination: peerservice.LoginAt(user, found.Address), hostKey: hostKey, fingerprint: found.HostKey}, nil
}

// claimText says that each of machines, which share a name, claims it, with the addresses.
func claimText(machines []peerservice.LocalMachine) string {
	addresses := make([]string, len(machines))
	for i, machine := range machines {
		addresses[i] = machine.Address.String()
	}
	return fmt.Sprintf("%d machines on the local network claim the name %s, at %s", len(machines), machines[0].Machine, strings.Join(addresses, " and "))
}

// addLocalNetwork adds to result the machines found on the local network that are not linked, with the way forward.
// A machine under a linked peer's name is left out only while nothing tells it apart from that peer.
// It also adds why this machine cannot announce itself or hear others there.
func addLocalNetwork(result map[string]any, d deps, dirs peerengine.Dirs, record peerengine.Record, self string) {
	finding, err := d.localFinding(dirs)
	if err != nil {
		result["local_network_error"] = err.Error() + "; way forward: fix what it names, then run lym peer list again"
		return
	}
	var cannot []string
	if finding.CannotListen != "" {
		cannot = append(cannot, "this machine hears no other on the local network: "+finding.CannotListen)
	}
	if finding.CannotAnnounce != "" {
		cannot = append(cannot, "this machine is not found on the local network: "+finding.CannotAnnounce)
	}
	if len(cannot) > 0 {
		result["local_network"] = cannot
	}
	var found []map[string]any
	for _, machine := range finding.Machines {
		claiming := finding.Named(machine.Machine)
		known := machine.Machine == self ||
			slices.ContainsFunc(record.Peers, func(peer peerengine.Peer) bool {
				return peer.SSHLink.HostKey == machine.HostKey ||
					peer.Name == machine.Machine && peer.SSHLink.HostKey == "" && len(claiming) == 1
			}) ||
			slices.ContainsFunc(record.Blocked, func(held peerengine.BlockedPeer) bool { return held.Name == machine.Machine })
		if known {
			continue
		}
		named := slices.ContainsFunc(record.Peers, func(peer peerengine.Peer) bool { return peer.Name == machine.Machine })
		state := "found on the local network and not linked"
		if named {
			state = "found on the local network, under the name of a linked peer"
		}
		switch {
		case len(claiming) > 1:
			state += "; " + claimText(claiming) + operatorRuns + joinOverSSHCommand
		case named:
			state += " with another host key; join it only when that peer's SSH host key has changed" +
				operatorRuns + "`lym peer join " + machine.Machine + "`"
		default:
			state += operatorRuns + "`lym peer join " + machine.Machine + "`"
		}
		found = append(found, map[string]any{
			"name": machine.Machine, "address": machine.Address.String(), "host_key": machine.HostKey, "state": state,
		})
	}
	if len(found) > 0 {
		result["found"] = found
	}
}
