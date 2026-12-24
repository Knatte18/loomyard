// entry.go serves the command words of a peer's forced SSH login, which `lym farm entry <peer>` runs.

package farmserve

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/spawn"
)

// RunEntry serves the one command a peer's SSH session asked for, printing to out.
// It refuses a peer the machine's farm role does not cover, whatever the command.
// The commands are the peerengine words.
// `start` starts the farm server, which ends at once when one runs already.
// `packages <name>…` prints the named OS packages the machine lacks, one per line.
// Any other command is refused with the words that are served.
func RunEntry(opts Options, peer, command string, out io.Writer) error {
	if refusal := roleRefusal(readPolicy(opts), opts.Machine, peer); refusal != "" {
		return errors.New("farmserve: " + refusal)
	}
	fields := strings.Fields(command)
	switch {
	case len(fields) == 1 && fields[0] == peerengine.EntryStart:
		logPath, err := startEntryServer(opts, peer)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "started the farm server; its log is %s\n", logPath)
		return err
	case len(fields) > 1 && fields[0] == peerengine.EntryPackages:
		missing, err := peerengine.MissingPackages(cmp.Or(opts.DpkgStatus, netdirs.FarmDpkgStatusFile), fields[1:])
		if err != nil {
			return err
		}
		for _, name := range missing {
			fmt.Fprintln(out, name)
		}
		return nil
	}
	return fmt.Errorf("farmserve: command %.60q is neither `%s` nor `%s <name>…`; "+
		"way forward: ask for one of those words; a sender of an earlier build installs this build's lym",
		command, peerengine.EntryStart, peerengine.EntryPackages)
}

// startEntryServer starts the farm server for peer, detached from the caller, and returns the path of its log.
// The log is in the peer's directory under the install directory, which only the farm user may enter.
func startEntryServer(opts Options, peer string) (string, error) {
	directory := filepath.Join(opts.InstallDir, peer)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return "", fmt.Errorf("farmserve: create the peer's directory: %w", err)
	}
	logPath := filepath.Join(directory, netdirs.FarmStartLogName)
	logFile, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return "", fmt.Errorf("farmserve: open the start log: %w", err)
	}
	defer logFile.Close()

	arguments := append([]string{farmwire.FarmCommand, farmwire.ServeMode}, opts.Args...)
	// The server outlives this login, so no context of the login binds it.
	cmd := spawn.Command(context.Background(), opts.RunnerBinary, arguments...)
	cmd.Stdout, cmd.Stderr = logFile, logFile
	spawn.Detach(cmd)
	what := "farm server for peer " + peer
	if err := spawn.Start(cmd, what); err != nil {
		return "", fmt.Errorf("farmserve: start the farm server %s: %w", opts.RunnerBinary, err)
	}
	spawn.Reap(cmd, what)
	return logPath, nil
}
