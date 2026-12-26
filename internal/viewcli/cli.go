// cli.go builds the `lym view` command group and `lym view serve`, the hub view server's process.

package viewcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/hubview"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// What `lym view serve` runs with in production.
const (
	// defaultIdleBound is how long the server serves with no authorized request before it exits.
	defaultIdleBound = 30 * time.Minute
	// defaultLockWait is how long serve waits for the server lock before it is refused.
	defaultLockWait = 5 * time.Second
	// shutdownBound is how long an exiting server waits for its requests in flight.
	shutdownBound = 30 * time.Second
	// minIdleBound is the floor of the idle bound a flag can set.
	minIdleBound = time.Second
)

// Command returns the `lym view` command group, which shows the machine's hubs in the browser.
func Command() *cobra.Command {
	view := &cobra.Command{
		Use:   "view",
		Short: "show the machine's hubs in the browser",
		Long: `view serves every hub of this machine on one page in the browser.
open starts the server when none runs and opens the page of the hub it is run from;
serve is the server itself. Both are the operator's verbs.`,
		RunE: clihelp.GroupRunE,
	}
	view.AddCommand(serveCommand(), openCommand())
	return view
}

// refuseRunAgent refuses verb for a run agent's session, since the hub view is the operator's tool.
// An orch's session and an unnamed shell pass.
func refuseRunAgent(verb string) error {
	strandName := os.Getenv(agentname.StrandNameEnv)
	if !boardengine.IsRunAgentSession(strandName) {
		return nil
	}
	return fmt.Errorf("the run session %s cannot run lym view %s: the hub view is the operator's tool: "+
		"way forward: ask your orch or the operator to run lym view open", strandName, verb)
}

// The flag of both verbs that puts the server in dev mode, and its help line.
const (
	devFlag     = "dev"
	devFlagHelp = "serve templates, static files and layouts from this directory, and take no action"
)

// resolveDevDir returns the absolute form of the dev directory the flag names, empty for none.
func resolveDevDir(flag string) (string, error) {
	if flag == "" {
		return "", nil
	}
	dir, err := filepath.Abs(flag)
	if err != nil {
		return "", fmt.Errorf("resolve the dev directory %s: %w", flag, err)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", fmt.Errorf("--%s %s is no directory: way forward: name a directory that holds "+
			"templates/, static/ and view.yaml", devFlag, dir)
	}
	return dir, nil
}

// serveCommand builds `lym view serve`.
func serveCommand() *cobra.Command {
	var idleBound, lockWait, actionWait time.Duration
	var dev string
	serve := &cobra.Command{
		Use:         "serve",
		Short:       "run the machine's hub view server until it is idle",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal, clihelp.WaitingProcessAnnotation: clihelp.AnnotationEnabled},
		Long: `Serve the hub view on a loopback port.
"lym view open" starts it, so run it by hand only to watch it.
At most one server runs per machine and user: a second serve is refused.
The server replaces itself when its binary is replaced, and exits when no request comes for a long time.
With --dev it is in dev mode, on the files of that directory, and takes no action.
Takes no argument, and is refused from a run's agent session.`,
		Args: cobra.NoArgs,
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			if err := refuseRunAgent("serve"); err != nil {
				return output.Err(out, err.Error())
			}
			stateDir, err := standalonestate.UserStateDir()
			if err != nil {
				return output.Err(out, err.Error())
			}
			if idleBound < minIdleBound {
				logger.Warn("view serve: the idle bound is below its floor; the floor is used", "given", idleBound, "floor", minIdleBound)
				idleBound = minIdleBound
			}
			devDir, err := resolveDevDir(dev)
			if err != nil {
				return output.Err(out, err.Error())
			}
			return runServe(serveOptions(stateDir, devDir, idleBound, lockWait, actionWait), out)
		}),
	}
	serve.Flags().StringVar(&dev, devFlag, "", devFlagHelp)
	serve.Flags().DurationVar(&idleBound, "idle-bound", defaultIdleBound, "how long the server lives unused")
	serve.Flags().DurationVar(&lockWait, "lock-wait", defaultLockWait, "how long serve waits for the server lock")
	serve.Flags().DurationVar(&actionWait, "action-wait", 0, "how long a request waits on its action")
	for _, name := range []string{"idle-bound", "lock-wait", "action-wait"} {
		if err := serve.Flags().MarkHidden(name); err != nil {
			panic(fmt.Sprintf("view: MarkHidden %s: %v", name, err))
		}
	}
	return serve
}

// runServe serves the hub view with opts until the server exits, and writes the verb's envelope to out.
func runServe(opts hubview.Options, out io.Writer) int {
	// A server that replaced itself keeps the children of the image it replaced, and nothing else waits on them.
	if _, err := proc.ReapInheritedChildren(); err != nil {
		logger.Warn("view serve: could not wait on inherited child processes", "err", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	err := hubview.Run(ctx, opts)
	if errors.Is(err, hubview.ErrRunning) {
		return output.Err(out, runningRefusal(opts.Paths).Error())
	}
	if err != nil {
		// A server started by open has no reader of its envelope, only its log.
		fmt.Fprintf(opts.Log, "lym view serve: %v\n", err)
		return output.Err(out, err.Error())
	}
	return output.Ok(out, map[string]any{})
}

// runningRefusal returns the refusal of a serve while another server holds the server lock.
func runningRefusal(paths hubview.StatePaths) error {
	running := hubview.ErrRunning.Error()
	// The holder may not have written its record yet, and the refusal then names no pid.
	if st, found, err := hubview.ReadState(paths); err == nil && found {
		running += fmt.Sprintf(" with pid %d", st.PID)
	}
	return fmt.Errorf("%s: way forward: reach it with lym view open", running)
}

// serveOptions returns the options of a hub view server over the per-user state directory stateDir.
// The server is in dev mode on devDir when it is set.
// A process that a server replaced itself with keeps that server's token and listening socket,
// and the variables that say so are unset, so that no child of this process inherits them.
// A cost read of the server's hubs stands across the panels and the refreshes that ask for it.
func serveOptions(stateDir, devDir string, idleBound, lockWait, actionWait time.Duration) hubview.Options {
	keepIdentity := os.Getenv(hubview.ReexecEnv) != ""
	var inherited net.Listener
	if descriptor := os.Getenv(hubview.ListenerEnv); descriptor != "" {
		var err error
		if inherited, err = hubview.InheritListener(descriptor); err != nil {
			logger.Warn("view serve: could not take over the listening socket; the server opens its port again", "err", err)
		}
	}
	// Unsetenv fails on no platform for a well-formed name.
	_ = os.Unsetenv(hubview.ReexecEnv)
	_ = os.Unsetenv(hubview.ListenerEnv)
	watcher := selfexec.New()
	costs := newCostCache()
	return hubview.Options{
		Paths:         hubview.Paths(stateDir),
		LockWait:      lockWait,
		IdleBound:     idleBound,
		ShutdownBound: shutdownBound,
		KeepIdentity:  keepIdentity,
		Inherited:     inherited,
		DevDir:        devDir,
		CheckHub:      checkHandedHub,
		ListHubs:      func(handed []string) []hubview.Hub { return listHubs(stateDir, handed, costs) },
		CheckBinary:   watcher.CheckWith,
		Replaced:      watcher.Replaced,
		LymBinary:     selfexec.LymBinary,
		ActionWait:    actionWait,
		Log:           os.Stderr,
		Now:           time.Now,
		After:         time.After,
	}
}
