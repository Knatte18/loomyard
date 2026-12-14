// cli.go builds the `lym view` command group and `lym view serve`, the hub view server's process.

package viewcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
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

// serveCommand builds `lym view serve`.
func serveCommand() *cobra.Command {
	var idleBound, lockWait time.Duration
	serve := &cobra.Command{
		Use:         "serve",
		Short:       "run the machine's hub view server until it is idle",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `Serve the hub view on a loopback port.
"lym view open" starts it, so run it by hand only to watch it.
At most one server runs per machine and user: a second serve is refused.
The server replaces itself when its binary is replaced, and exits when no request comes for a long time.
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
			return runServe(serveOptions(stateDir, idleBound, lockWait), out)
		}),
	}
	serve.Flags().DurationVar(&idleBound, "idle-bound", defaultIdleBound, "how long the server lives unused")
	serve.Flags().DurationVar(&lockWait, "lock-wait", defaultLockWait, "how long serve waits for the server lock")
	for _, name := range []string{"idle-bound", "lock-wait"} {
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

// runningRefusal is the refusal of a serve while another server holds the server lock.
func runningRefusal(paths hubview.StatePaths) error {
	running := hubview.ErrRunning.Error()
	// The holder may not have written its record yet, and the refusal then names no pid.
	if st, found, err := hubview.ReadState(paths); err == nil && found {
		running += fmt.Sprintf(" with pid %d", st.PID)
	}
	return fmt.Errorf("%s: way forward: reach it with lym view open", running)
}

// serveOptions returns what hubview.Run runs with over the per-user state directory stateDir.
// A process that a server replaced itself with keeps that server's token,
// and the variable that says so is unset, so that no child of this process inherits it.
func serveOptions(stateDir string, idleBound, lockWait time.Duration) hubview.Options {
	keepIdentity := os.Getenv(hubview.ReexecEnv) != ""
	// Unsetenv fails on no platform for a well-formed name.
	_ = os.Unsetenv(hubview.ReexecEnv)
	return hubview.Options{
		Paths:         hubview.Paths(stateDir),
		LockWait:      lockWait,
		IdleBound:     idleBound,
		ShutdownBound: shutdownBound,
		KeepIdentity:  keepIdentity,
		CheckHub:      checkHandedHub,
		ListHubs:      func(handed []string) []hubview.Hub { return listHubs(stateDir, handed) },
		CheckBinary:   selfexec.New().CheckWith,
		Log:           os.Stderr,
		Now:           time.Now,
		After:         time.After,
	}
}
