// localnetwork.go shows the machines found on the local network and settles the login of a join that names one.

package peercli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/lymnet/netdirs"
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
// record is the peer record of this machine, called machine, before the join.
func loginTo(
	ctx context.Context, d deps, dirs peerengine.Dirs, record peerengine.Record, machine string, named foundMachine,
) (sshLogin, error) {
	machines, heard, err := findNamed(ctx, d, dirs, record, machine, named.name)
	if err != nil {
		return sshLogin{}, err
	}
	if len(machines) > 1 {
		return sshLogin{}, unnameable(machines)
	}
	user := named.user
	if user == "" {
		if user, err = d.operator(); err != nil {
			return sshLogin{}, err
		}
	}
	found, hostKey, err := readFoundHostKey(ctx, d, machine, machines[0], heard)
	if err != nil {
		return sshLogin{}, err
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

// findNamed returns the machines of the local network that claim name, one or more.
// When the one called machine has heard none, it asks the network, which it tells the operator.
// heard reports that they were heard before this join, so that they may have moved since.
// record is this machine's peer record before the join.
func findNamed(
	ctx context.Context, d deps, dirs peerengine.Dirs, record peerengine.Record, machine, name string,
) (machines []peerservice.LocalMachine, heard bool, err error) {
	finding, err := d.localFinding(dirs)
	if err != nil {
		return nil, false, err
	}
	if machines := finding.Named(name); len(machines) > 0 {
		return machines, true, nil
	}
	if _, inWSL := d.wsl(); inWSL {
		return nil, false, unheardInWSL(record, finding, name)
	}
	answered, err := askByName(ctx, d, machine, name)
	if err != nil {
		return nil, false, err
	}
	finding.Machines = append(finding.Machines, answered...)
	machines = finding.Named(name)
	if len(machines) == 0 {
		return nil, false, fmt.Errorf("no machine called %s answered on the local network within %d seconds; found: %s; "+
			"this machine tried the multicast group and each machine it knows there directly; "+
			"likely in the way: %s has not joined, its lym is off or older than this one, a firewall on either machine "+
			"stops UDP port %d, or the network stops multicast; "+
			"way forward: run `lym peer join` on %s with its lym on, let UDP port %d in through the firewall of both machines, "+
			"and then run this join again, or run %s",
			name, int(peerservice.AskLocalFor.Seconds()), foundLocally(finding), name, netdirs.PeerLocalPort, name, netdirs.PeerLocalPort, joinOverSSHCommand)
	}
	return machines, false, nil
}

// askByName asks the local network for name on behalf of the machine called machine, and tells the operator so.
// It returns the machines that answered.
func askByName(ctx context.Context, d deps, machine, name string) ([]peerservice.LocalMachine, error) {
	d.tell(fmt.Sprintf("Asking the local network for %s, for up to %d seconds.\n", name, int(peerservice.AskLocalFor.Seconds())))
	return d.askLocal(ctx, machine, name)
}

// readFoundHostKey returns the host key that found shows, as an authorized-keys line, with the machine that shows it.
// A machine heard earlier that shows none is asked for by name on behalf of machine, though never inside WSL.
// The returned machine is then its answer from another address.
func readFoundHostKey(
	ctx context.Context, d deps, machine string, found peerservice.LocalMachine, heard bool,
) (peerservice.LocalMachine, string, error) {
	hostKey, failed := d.hostKeyOf(ctx, found)
	if _, inWSL := d.wsl(); failed != nil && heard && !inWSL {
		// The read of the host key is what fails when the machine has left the address,
		// so that failure stands when asking gives nothing new.
		if answered, err := askByName(ctx, d, machine, found.Machine); err == nil {
			claiming := peerservice.LocalFinding{Machines: answered}.Named(found.Machine)
			if len(claiming) > 1 {
				return found, "", unnameable(claiming)
			}
			if len(claiming) == 1 && claiming[0].Address != found.Address {
				found = claiming[0]
				hostKey, failed = d.hostKeyOf(ctx, found)
			}
		}
	}
	if failed != nil {
		return found, "", fmt.Errorf("%w; way forward: see that %s runs an SSH server this machine reaches, "+
			"or run %s", failed, found.Machine, joinOverSSHCommand)
	}
	return found, hostKey, nil
}

// unnameable returns why a join by name links none of machines, which share that name, with the way forward.
func unnameable(machines []peerservice.LocalMachine) error {
	return fmt.Errorf("%s, so neither can be named; way forward: run %s with the address of the one to link",
		claimText(machines), joinOverSSHCommand)
}

// unheardInWSL returns why a WSL distribution finds no machine called name, with the way forward.
// record is its peer record and finding what its Windows host handed over.
func unheardInWSL(record peerengine.Record, finding peerservice.LocalFinding, name string) error {
	switch {
	case !record.Joined:
		return errors.New("this WSL distribution has not joined, so its Windows host hears no machine on the local network for it; " +
			"way forward: run `lym peer join` first, wait until `lym peer list` shows " + name + ", and then run this join again, or run " +
			joinOverSSHCommand)
	case finding.CannotListen != "":
		return errors.New("this machine hears no other on the local network: " + finding.CannotListen)
	}
	return fmt.Errorf("no machine called %s is found on the local network; found: %s; "+
		"the Windows host hands this WSL distribution what it heard once a minute; "+
		"likely in the way: a firewall on %s or on the Windows host that stops UDP port %d, or the network stops multicast; "+
		"way forward: run `lym peer join` on %s with its lym on, wait until `lym peer list` here shows it, "+
		"and then this join again, or run %s", name, foundLocally(finding), name, netdirs.PeerLocalPort, name, joinOverSSHCommand)
}

// foundLocally returns the names of the machines of finding as one list, or the word none.
func foundLocally(finding peerservice.LocalFinding) string {
	var names []string
	for _, machine := range finding.Machines {
		names = append(names, machine.Machine)
	}
	slices.Sort(names)
	return listOrNone(slices.Compact(names))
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
