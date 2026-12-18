// entry.go serves the command words of a peer's forced SSH login, which `lym farm entry <peer>` runs.

package farmserve

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/spawn"
)

// handoffBoundBytes bounds the handoff a start reads, so the pairing it holds fits a pipe's capacity.
const handoffBoundBytes = 32 << 10

// forwardRecheck is the wait between two rereads of the policy while a peer's forward holds.
const forwardRecheck = time.Minute

// minForwardRecheck is the shortest such wait the options can name.
const minForwardRecheck = time.Second

// RunEntry serves the one command a peer's SSH session asked for, reading stdin from in and printing to out.
// It refuses a peer opts.PolicyFile does not approve, whatever the command.
// The commands are the peerengine words.
// `forward` prints the ready line, then holds while in stays open and the policy keeps the peer's ports.
// `port <origin>` prints the loopback port pinned for that hub of the peer.
// `start` reads a handoff from in and starts or reaches the farm server that serves the peer's hub.
// `packages <name>…` prints the named OS packages the machine lacks, one per line.
// Any other command is refused with the words that are served.
func RunEntry(opts Options, peer, command string, in io.Reader, out io.Writer) error {
	policy, err := peerengine.ReadPolicy(opts.PolicyFile)
	if err != nil {
		netlog.Warn("farmserve: the policy file approves no peer", "path", opts.PolicyFile, "err", err)
	}
	entry, approved := policy.Accepts(peer)
	if !approved {
		return fmt.Errorf("farmserve: %s does not approve peer %s; "+
			"way forward: the operator runs `lym peer offer %s` on %s, then `lym peer approve %s --offer <token>` on %s, "+
			"then `lym peer start` on %s, each from a shell outside any lym session",
			opts.Machine, peer, opts.Machine, peer, peer, opts.Machine, opts.Machine)
	}
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return refuseCommand(command)
	}
	word, arguments := fields[0], fields[1:]
	switch {
	case word == peerengine.EntryForward && len(arguments) == 0:
		if _, err := fmt.Fprintln(out, farmwire.ForwardReadyLine); err != nil {
			return fmt.Errorf("farmserve: print the forward's ready line: %w", err)
		}
		return holdForward(opts, peer, hubPorts(entry), in)
	case word == peerengine.EntryPort && len(arguments) == 1:
		return printPinnedPort(opts, peer, entry, arguments[0], out)
	case word == peerengine.EntryStart && len(arguments) == 0:
		return startForPeer(opts, peer, in, out)
	case word == peerengine.EntryPackages && len(arguments) > 0:
		missing, err := peerengine.MissingPackages(cmp.Or(opts.DpkgStatus, netdirs.FarmDpkgStatusFile), arguments)
		if err != nil {
			return err
		}
		for _, name := range missing {
			fmt.Fprintln(out, name)
		}
		return nil
	}
	return refuseCommand(command)
}

// holdForward holds a peer's forward session while in stays open, and returns nil at its end.
// Every recheck period it rereads the policy.
// It returns an error once the policy no longer approves peer.
// It also returns an error once the policy gives peer another set of ports than held, which is sorted.
// A policy that cannot be read is no change.
func holdForward(opts Options, peer string, held []int, in io.Reader) error {
	ended := make(chan error, 1)
	go func() {
		_, err := io.Copy(io.Discard, in)
		ended <- err
	}()
	ticker := time.NewTicker(max(cmp.Or(opts.PolicyRecheck, forwardRecheck), minForwardRecheck))
	defer ticker.Stop()
	for {
		select {
		case err := <-ended:
			return err
		case <-ticker.C:
		}
		policy, err := peerengine.ReadPolicy(opts.PolicyFile)
		if err != nil {
			netlog.Debug("farmserve: the forward holds over an unreadable policy", "path", opts.PolicyFile, "err", err)
			continue
		}
		entry, approved := policy.Accepts(peer)
		change := ""
		switch {
		case !approved:
			change = "no longer approves peer " + peer
		case !slices.Equal(hubPorts(entry), held):
			change = "changed the ports of peer " + peer
		default:
			continue
		}
		return fmt.Errorf("farmserve: %s %s, so its forward ends; the sender's listener asks for its port again",
			opts.Machine, change)
	}
}

// hubPorts returns the ports of the peer's accepted hubs, sorted.
func hubPorts(entry peerengine.PolicyPeer) []int {
	ports := make([]int, len(entry.Hubs))
	for i, hub := range entry.Hubs {
		ports[i] = hub.Port
	}
	slices.Sort(ports)
	return ports
}

// refuseCommand returns the refusal of a command none of the entry's words matches.
func refuseCommand(command string) error {
	return fmt.Errorf("farmserve: command %.60q is none of `%s`, `%s <origin>`, `%s` and `%s <name>…`; "+
		"way forward: ask for one of those words; a sender of an earlier build, which sends a bash program, "+
		"installs this build's lym on that sender",
		command, peerengine.EntryForward, peerengine.EntryPort, peerengine.EntryStart, peerengine.EntryPackages)
}

// printPinnedPort prints the loopback port the policy pins for the hub of origin under peer.
// A hub the policy does not accept from the peer is refused.
func printPinnedPort(opts Options, peer string, entry peerengine.PolicyPeer, origin string, out io.Writer) error {
	index := slices.IndexFunc(entry.Hubs, func(hub peerengine.AcceptedHub) bool { return hub.Origin == origin })
	if index < 0 {
		accepted := make([]string, 0, len(entry.Hubs)+1)
		for _, hub := range entry.Hubs {
			accepted = append(accepted, hub.Origin)
		}
		return fmt.Errorf("farmserve: %s accepts no work for hub %s from peer %s; "+
			"way forward: the operator runs `lym peer approve %s --hubs %s --slots %d` on %s from a shell outside any lym session",
			opts.Machine, origin, peer, peer, strings.Join(append(accepted, origin), ","), max(entry.Slots, 1), opts.Machine)
	}
	_, err := fmt.Fprintln(out, entry.Hubs[index].Port)
	return err
}

// startForPeer reads a handoff from in and starts the farm server that serves its pairing, or reaches the one running.
// It refuses a pairing that names a peer other than the one whose login runs it.
func startForPeer(opts Options, peer string, in io.Reader, out io.Writer) error {
	handoff, err := farmwire.DecodeHandoff(io.LimitReader(in, handoffBoundBytes))
	if err != nil {
		return err
	}
	if err := checkServable(handoff.Pairing, cmp.Or(opts.HandshakeVersion, farmwire.HandshakeVersion)); err != nil {
		return err
	}
	if handoff.Pairing.Peer != peer {
		return fmt.Errorf("farmserve: the pairing names peer %s, and this login is peer %s's; "+
			"way forward: set the sender's name with `lym machine name %s` there, "+
			"or exchange fresh offers and approvals under the new name",
			handoff.Pairing.Peer, peer, peer)
	}
	logPath, err := startEntryServer(opts, handoff)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "started the farm server for hub %s; its log is %s\n", handoff.Pairing.Hub, logPath)
	return err
}

// startEntryServer starts the farm server that serves handoff's pairing, detached from the caller, and returns its log.
// The server reads the pairing from a pipe that already holds it, so the caller may end at once.
// A server that runs already takes the pairing through the handoff socket, and the one started ends.
// The log is in the peer's directory under the install directory, which only the farm user may enter.
func startEntryServer(opts Options, handoff farmwire.Handoff) (string, error) {
	pairing := handoff.Pairing
	directory := filepath.Join(opts.InstallDir, pairing.Peer)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return "", fmt.Errorf("farmserve: create the peer's directory: %w", err)
	}
	logPath := filepath.Join(directory, netdirs.FarmStartScriptPrefix+pairing.Hub+netdirs.FarmStartLogSuffix)
	logFile, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return "", fmt.Errorf("farmserve: open the start log: %w", err)
	}
	defer logFile.Close()

	body, err := json.Marshal(pairing)
	if err != nil {
		return "", fmt.Errorf("farmserve: encode the pairing: %w", err)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return "", fmt.Errorf("farmserve: open the server's stdin: %w", err)
	}
	defer reader.Close()
	_, writeErr := writer.Write(body)
	if err := writer.Close(); writeErr != nil || err != nil {
		return "", fmt.Errorf("farmserve: fill the server's stdin: %w", cmp.Or(writeErr, err))
	}

	arguments := append([]string{farmwire.FarmCommand, farmwire.ServeMode}, opts.Args...)
	// The server outlives this login, so no context of the login binds it.
	cmd := spawn.Command(context.Background(), opts.RunnerBinary, arguments...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = reader, logFile, logFile
	spawn.Detach(cmd)
	what := "farm server for hub " + pairing.Hub + " of peer " + pairing.Peer
	if err := spawn.Start(cmd, what); err != nil {
		return "", fmt.Errorf("farmserve: start the farm server %s: %w", opts.RunnerBinary, err)
	}
	spawn.Reap(cmd, what)
	return logPath, nil
}
