// farm.go implements `lym gate farm` and its `listen` leaf, the hub's side of the gate farm.
// It also holds the paths of the listener's files and token and the addresses a farm is told to dial.

package gatecli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
)

// farmCmd builds the `lym gate farm` group.
func farmCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "farm",
		Short: "pair and serve the hub's gate farm",
		// ArbitraryArgs lets a mistyped subcommand reach GroupRunE, which names it.
		Args: cobra.ArbitraryArgs,
		RunE: clihelp.GroupRunE,
	}
	cmd.AddCommand(farmListenCmd())
	cmd.AddCommand(farmPairCmd())
	return cmd
}

// farmListenCmd builds `lym gate farm listen`.
func farmListenCmd() *cobra.Command {
	var candidates []string
	cmd := &cobra.Command{
		Use:         "listen",
		Short:       "serve the hub's farm on the paired address until interrupted",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `listen answers on the address ` + keyName(gateslot.FarmListenKey) + ` holds and holds the connection of every farm that proves it holds the hub's token.
A connection that fails the proof is closed and told nothing.
A wildcard address answers on every interface.
It runs until SIGINT or SIGTERM.
` + "`lym gate status`" + ` shows the listener and its farms.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), runFarmListen(cmd.Context(), cmd.OutOrStdout(), candidates))
			return nil
		},
	}
	cmd.Flags().StringArrayVar(&candidates, "candidate", nil, "address the farm is told to dial, in place of this machine's own; repeatable")
	// A flag name that cobra does not know is the only error, and the line above registers it.
	if err := cmd.Flags().MarkHidden("candidate"); err != nil {
		panic(err)
	}
	return cmd
}

// runFarmListen serves the farm of the hub that contains the seam cwd, and returns the verb's exit code.
// A farm is told to dial candidates, or this machine's own addresses when candidates is empty.
func runFarmListen(ctx context.Context, out io.Writer, candidates []string) int {
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate farm listen: cannot read the working directory: %v; way forward: re-run the same command", err))
	}
	location, inHub, err := resolveHub(cwd)
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate farm listen: %v; way forward: re-run the same command", err))
	}
	if !inHub {
		return output.Err(out, fmt.Sprintf("gate farm listen: no hub contains %s; way forward: run it from a directory inside the hub's worktrees", cwd))
	}
	cfg, err := gateslot.LoadConfig(configDirs(location, true))
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate farm listen: cannot read the hub's gate config: %v; way forward: take the step it names, then re-run the same command", err))
	}
	if !cfg.Farm.Enabled {
		return output.Err(out, fmt.Sprintf("gate farm listen: %s is false; way forward: run `lym config gate --set %s=true` from the prime%s", keyName(gateslot.FarmEnabledKey), gateslot.FarmEnabledKey, roleClause))
	}
	unpaired := "; way forward: run `lym gate farm pair` from the prime, which writes both " + keyName(gateslot.FarmListenKey) + " and the hub's farm token"
	if cfg.Farm.Listen == "" {
		return output.Err(out, "gate farm listen: "+keyName(gateslot.FarmListenKey)+" is empty"+unpaired)
	}
	token, err := readFarmToken(farmTokenPath(location))
	var unreadable *fs.PathError
	switch {
	case errors.As(err, &unreadable):
		return output.Err(out, fmt.Sprintf("gate farm listen: cannot read the hub's farm token: %v%s", unreadable, unpaired))
	case err != nil:
		return output.Err(out, fmt.Sprintf("gate farm listen: %v", err))
	}
	// The config load has checked the address's form.
	_, portText, err := net.SplitHostPort(cfg.Farm.Listen)
	if err != nil {
		panic(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		panic(err)
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	err = farmlisten.Run(ctx, farmlisten.Options{
		Addr:  cfg.Farm.Listen,
		Token: token,
		Candidates: func() []string {
			if len(candidates) > 0 {
				return candidates
			}
			own, err := farmCandidates(port, machinename.Hostname, upInterfaceAddrs)
			if err != nil {
				logger.Warn("gate farm listen: cannot list this machine's addresses, so the farm keeps its own list", "err", err)
			}
			return own
		},
		Paths: farmPaths(location),
		Register: func() error {
			return runproc.Register(fabriclayout.RunProcDir(location.HubPath), runproc.HubOwner, runproc.SelfRecord(runproc.RoleFarmListener))
		},
		Timing: farmwire.DefaultTiming(),
	})
	switch {
	case errors.Is(err, farmlisten.ErrRunning):
		return output.Err(out, fmt.Sprintf("gate farm listen: %v; way forward: leave that listener running, which `lym gate status` shows", err))
	case err != nil:
		return output.Err(out, fmt.Sprintf("gate farm listen: %v", err))
	}
	return output.Ok(out, map[string]any{"address": cfg.Farm.Listen})
}

// farmCandidates returns the addresses a farm may dial this machine at on port:
// the host name and every address addrs lists that is not a loopback address.
func farmCandidates(port int, hostname func() (string, error), addrs func() ([]net.Addr, error)) ([]string, error) {
	name, err := hostname()
	if err != nil {
		return nil, fmt.Errorf("read the host name: %w", err)
	}
	all, err := addrs()
	if err != nil {
		return nil, fmt.Errorf("list the interface addresses: %w", err)
	}
	candidates := []string{net.JoinHostPort(name, strconv.Itoa(port))}
	for _, address := range all {
		if network, ok := address.(*net.IPNet); ok && !network.IP.IsLoopback() {
			candidates = append(candidates, net.JoinHostPort(network.IP.String(), strconv.Itoa(port)))
		}
	}
	return candidates, nil
}

// upInterfaceAddrs returns the addresses of this machine's interfaces that are up.
func upInterfaceAddrs() ([]net.Addr, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var all []net.Addr
	for _, networkInterface := range interfaces {
		if networkInterface.Flags&net.FlagUp == 0 {
			continue
		}
		addresses, err := networkInterface.Addrs()
		if err != nil {
			return nil, err
		}
		all = append(all, addresses...)
	}
	return all, nil
}

// farmPaths returns the farm listener's files in the hub of location.
func farmPaths(location *lymcwd.Location) farmlisten.Paths {
	return farmlisten.NewPaths(fabriclayout.HubScratchDir(location.HubPath))
}

// farmTokenPath returns the file that holds the farm token of the hub of location.
func farmTokenPath(location *lymcwd.Location) string {
	return filepath.Join(fabriclayout.HubScratchDir(location.HubPath), lymdirs.FarmDirName, lymdirs.FarmTokenFileName)
}

// farmStatus returns the farm object of `lym gate status` from the listener's state record.
// A listener that is not live holds no farm.
func farmStatus(location *lymcwd.Location) (map[string]any, error) {
	paths := farmPaths(location)
	record, found, err := farmlisten.ReadState(paths)
	if err != nil {
		return nil, err
	}
	live := false
	if found {
		if live, err = liveListener(paths, record); err != nil {
			return nil, err
		}
	}
	farms := []map[string]any{}
	if live {
		for _, farm := range record.Farms {
			farms = append(farms, map[string]any{"machine": farm.Machine, "slots": farm.Slots, "build_id": farm.BuildID})
		}
	}
	status := map[string]any{"address": record.Address, "live": live, "farms": farms}
	if record.BindCause != "" {
		status["bind_cause"] = record.BindCause
	}
	return status, nil
}

// liveListener reports whether the listener that wrote record in paths is running and bound.
func liveListener(paths farmlisten.Paths, record farmlisten.State) (bool, error) {
	if record.BindCause != "" || !proc.IsRunning(record.PID) {
		return false, nil
	}
	return farmlisten.Held(paths)
}
