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
	"strconv"
	"strings"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/spawn"
)

// handoffBoundBytes bounds the handoff a start reads, so the pairing it holds fits a pipe's capacity.
const handoffBoundBytes = 32 << 10

// RunEntry serves the one command a peer's SSH session asked for, reading stdin from in and printing to out.
// It refuses a peer opts.PolicyFile does not approve, whatever the command.
// The commands are the peerengine words.
// `forward` holds while in stays open after printing the ready line.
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
			"then the peer setup script on %s, each from a shell outside any lym session",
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
		_, err := io.Copy(io.Discard, in)
		return err
	case word == peerengine.EntryPort && len(arguments) == 1:
		return printPinnedPort(opts, peer, entry, arguments[0], out)
	case word == peerengine.EntryStart && len(arguments) == 0:
		return startForPeer(opts, peer, in, out)
	case word == peerengine.EntryPackages && len(arguments) > 0:
		missing, err := missingPackages(cmp.Or(opts.DpkgStatus, netdirs.FarmDpkgStatusFile), arguments)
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
	if handoff.Slots > 0 {
		arguments = append(arguments, farmwire.SlotsFlag, strconv.Itoa(handoff.Slots))
	}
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

// missingPackages returns the names among named that the dpkg status file at dpkgStatus holds no installed package for.
// A name is held when an installed package has it or provides it.
// The names come back in the order they were named, each once.
func missingPackages(dpkgStatus string, named []string) ([]string, error) {
	data, err := os.ReadFile(dpkgStatus)
	if err != nil {
		return nil, fmt.Errorf("farmserve: read the dpkg status: %w", err)
	}
	held := map[string]bool{}
	name, status, provides := "", "", ""
	// A stanza ends at a blank line; its Status field's last word is the package's state.
	flush := func() {
		if fields := strings.Fields(status); name != "" && len(fields) == 3 && fields[2] == "installed" {
			held[name] = true
			for entry := range strings.SplitSeq(provides, ",") {
				if names := strings.Fields(entry); len(names) > 0 {
					held[strings.SplitN(names[0], ":", 2)[0]] = true
				}
			}
		}
		name, status, provides = "", "", ""
	}
	for line := range strings.Lines(string(data)) {
		line = strings.TrimRight(line, "\r\n")
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		if value, found := strings.CutPrefix(line, "Package:"); found {
			name = strings.TrimSpace(value)
		} else if value, found := strings.CutPrefix(line, "Status:"); found {
			status = value
		} else if value, found := strings.CutPrefix(line, "Provides:"); found {
			provides = value
		}
	}
	flush()

	var missing []string
	for _, wanted := range named {
		if !held[wanted] && !slices.Contains(missing, wanted) {
			missing = append(missing, wanted)
		}
	}
	return missing, nil
}
