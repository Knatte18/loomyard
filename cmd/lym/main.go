// main.go holds the lym process entry point and its dispatch of tenter's command and of the farm server's modes.
// It also holds the run function the entry point and the tests share, and the cobra root builder.

// Package main is the cobra root for the lym CLI.
// It assembles each module's Command() into a single root and mounts the shortcuts of internal/shortcutcli on it.
// It installs --json help and delegates execution to cobra via clihelp.RunRoot.
// A first argument `tenter` runs tenter's own command in place of that root, so none of the root's wiring runs.
// A first argument `farm` runs the gate farm server's modes on the farm machine in the same way.
// So does a bare first argument `serve` or `--probe`.
// A farm server of the separate lymfarm program runs an update in those forms.
// A farm server of lym restarts in the bare `serve` form too.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/spawn"
	tentercli "github.com/Knatte18/tenter/cli"
	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/adoptcli"
	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/beamcli"
	"github.com/Knatte18/loomyard/internal/boardcli"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/burlercli"
	"github.com/Knatte18/loomyard/internal/claudecli"
	"github.com/Knatte18/loomyard/internal/cleanupcli"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configcli"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/driftcli"
	"github.com/Knatte18/loomyard/internal/fabriccli"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gatecli"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitshimcli"
	"github.com/Knatte18/loomyard/internal/hardencli"
	"github.com/Knatte18/loomyard/internal/heddlecli"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/helpcli"
	"github.com/Knatte18/loomyard/internal/hibernatecli"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/idecli"
	"github.com/Knatte18/loomyard/internal/ideengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomcli"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/machinecli"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/peercli"
	"github.com/Knatte18/loomyard/internal/quarrycli"
	"github.com/Knatte18/loomyard/internal/reedcli"
	"github.com/Knatte18/loomyard/internal/reportcli"
	"github.com/Knatte18/loomyard/internal/retrocli"
	"github.com/Knatte18/loomyard/internal/reviewcli"
	"github.com/Knatte18/loomyard/internal/sandboxcli"
	"github.com/Knatte18/loomyard/internal/selfreportcli"
	"github.com/Knatte18/loomyard/internal/shedcli"
	"github.com/Knatte18/loomyard/internal/shortcutcli"
	"github.com/Knatte18/loomyard/internal/shuttlecli"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/slackcli"
	"github.com/Knatte18/loomyard/internal/stencilcli"
	"github.com/Knatte18/loomyard/internal/tendercli"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/versioncli"
	"github.com/Knatte18/loomyard/internal/viewcli"
	"github.com/Knatte18/loomyard/internal/weavercli"
	"github.com/Knatte18/loomyard/internal/webstercli"
	"github.com/Knatte18/lymnet/farmserve"
)

func main() {
	// tenter's command runs in this process, and in the processes of this binary it starts, before its restriction,
	// so it runs ahead of the root's hooks, flags, log setup and exit steps; only package initialisers run before it.
	if len(os.Args) > 1 && os.Args[1] == tenting.Program {
		os.Exit(runTenter(os.Args[1:], os.Stderr))
	}
	// The network module's process starts, those of the farm modes included, are logged in lym's trace.
	spawn.SetLog(logger.Info)
	spawn.SetQuietLog(logger.Debug)
	// The module's other log lines go to lym's logger, handed in ahead of the farm modes so that no farm line is lost.
	netlog.Set(netlog.Sink{Debug: logger.Debug, Info: logger.Info, Warn: logger.Warn, SetOutput: logger.SetOutput})
	// The farm modes run on a farm machine with no hub, and the run mode runs as the init of a PID namespace.
	// So none of the root's hooks, flags, log setup or exit steps run for them either.
	if args, ok := farmserve.ModeArgs(os.Args[1:]); ok {
		runFarm(args)
	}
	gitexec.SetKillReporter(logGitKill)
	// Callers of the production binary expect stdout and stderr split.
	code := run(os.Args[1:], os.Stdout, os.Stderr)
	// The process run directory exists only if this process created one;
	// a removal error is left to the next start's sweep.
	_ = lymtemp.Remove()
	os.Exit(code)
}

// runTenter runs tenter's command on args, which open with its name, and returns the exit status.
// The command writes its lines to stderr.
// It drops the line for a read-only path the policy expects may be absent, which it would print at every start.
// It is mounted under a parent of lym's name,
// so each process of this binary it starts for one of its roles reaches it again through main.
// A failure the command has not printed itself is printed as one line.
func runTenter(args []string, stderr io.Writer) int {
	parent := &cobra.Command{Use: tenting.HostCommand, SilenceErrors: true, SilenceUsage: true}
	parent.AddCommand(tentercli.Command())
	parent.SetArgs(args)
	parent.SetErr(tenting.WithoutSkippedReadOnlyLines(stderr))
	err := parent.Execute()
	var exit *tentercli.ExitError
	// The command has printed the line of an *ExitError itself.
	if err != nil && !errors.As(err, &exit) {
		fmt.Fprintf(stderr, "%s %s: %s\n", tenting.HostCommand, tenting.Program, err)
	}
	return tentercli.ExitStatus(err)
}

// logGitKill logs the outcome of killing a timed-out remote git command.
// A non-nil groupErr means git was killed alone,
// so a descendant such as git-remote-https may outlive it.
func logGitKill(args []string, pid int, groupErr error) {
	if groupErr != nil {
		logger.Warn("gitexec: killed only git after its deadline; a descendant may outlive it", "args", args, "pid", pid, "cause", groupErr)
		return
	}
	logger.Info("gitexec: killed git's process group after its deadline", "args", args, "pid", pid)
}

// run executes args against a fresh root, writing to stdout and stderr, and returns the exit code.
// A JSON error envelope goes to stdout.
// A test passes one buffer as both writers to capture all output.
func run(args []string, stdout, stderr io.Writer) int {
	root := newRoot()
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.SetArgs(args)
	code := clihelp.RunRoot(root, stdout)
	notifyExitAndSweep(code)
	return code
}

// pauseSlugOverride returns a pointer to the pause slug the executing command was told by its hidden flag, empty included.
// It returns nil when the command has no such flag or the flag was not set,
// so the gate takes its slug from the working directory.
func pauseSlugOverride(cmd *cobra.Command) *string {
	flag := cmd.Flags().Lookup(fabriclayout.PauseSlugFlag)
	if flag == nil || !flag.Changed {
		return nil
	}
	slug := flag.Value.String()
	return &slug
}

// detachedChild reads the flags a detached push, board-sync or board-pusher child was spawned with.
// An undeclared or unset flag reads false.
// The board pusher defers under a pause and is held under the hub scope, as a deferrable board sync is.
func detachedChild(cmd *cobra.Command) tendercli.DetachedChild {
	changed := func(name string) bool {
		flag := cmd.Flags().Lookup(name)
		return flag != nil && flag.Changed
	}
	hubScope := changed(boardengine.DeferrableSyncFlag) || changed(fabriclayout.PusherBoardFlag)
	return tendercli.DetachedChild{
		Deferrable:   changed(fabriclayout.PauseSlugFlag) || hubScope,
		ParentLocked: changed(fabriclayout.ParentLockedFlag),
		HubScope:     hubScope,
	}
}

// installPauseGate installs the pause gate that holds this process's network git and GitHub calls.
// The gate holds them only while a pause covers the process.
// It holds only a run's own process; an operator's verb passes.
func installPauseGate(cmd *cobra.Command) {
	tendercli.InstallNetworkGate(cmd.Context(), pauseSlugOverride(cmd), detachedChild(cmd), runCommand(cmd))
}

// installHostWaitLimit bounds how long this process waits out the machine's wait on a host by its role's keep-warm cap.
// The calling agent blocks on the verb, so a wait past the cap is refused and the work stays owed.
// A process with no strand installs none, and neither does an internal command or a detached child.
// A daemon and a detached pusher are such commands, and they wait at most the longest host wait in all.
// The cap is resolved once, and only when a wait stands.
// A worktree that does not resolve leaves the config layers out, so the cap is the resolver's fallback.
func installHostWaitLimit(cmd *cobra.Command) {
	strand := os.Getenv(agentname.StrandNameEnv)
	if strand == "" || cmd.Annotations[clihelp.AudienceAnnotation] == clihelp.AudienceInternal || detachedChild(cmd) != (tendercli.DetachedChild{}) {
		return
	}
	gitexec.SetHostWaitLimit(sync.OnceValue(func() time.Duration {
		var dirs configengine.Dirs
		location, err := resolveLocation(cmd)
		if err != nil {
			logger.Debug("lym: the host wait's cap is resolved without config layers, since the worktree does not resolve", "cause", err)
		} else {
			dirs = fabricengine.ConfigDirs(location)
		}
		answer := shuttleengines.KeepWarm(dirs, strand)
		if answer.Fallback != nil {
			logger.Debug("lym: the host wait takes the fallback keep-warm cap", "cap", answer.Cap, "cause", answer.Fallback)
		}
		return answer.Cap
	}))
}

// resolveLocation resolves the worktree location of the executing command's working directory.
func resolveLocation(cmd *cobra.Command) (*lymcwd.Location, error) {
	cwd, err := lymcwd.CwdFrom(cmd.Context())
	if err != nil {
		return nil, err
	}
	return lymcwd.Resolve(cwd)
}

// runCommand reports whether the executing command is marked as a run's own process, which a pause holds.
func runCommand(cmd *cobra.Command) bool {
	return cmd.Annotations[clihelp.RunProcessAnnotation] == clihelp.AnnotationEnabled
}

// waitingGCPercent is the collector's heap growth target in a process that mostly waits, half of Go's default.
const waitingGCPercent = 50

// boundWaitingHeap lowers the collector's heap growth target when the executing command is marked as a waiting process.
// A target set in the GOGC environment variable stands.
func boundWaitingHeap(cmd *cobra.Command) {
	if os.Getenv("GOGC") == "" && cmd.Annotations[clihelp.WaitingProcessAnnotation] == clihelp.AnnotationEnabled {
		debug.SetGCPercent(waitingGCPercent)
	}
}

// newRoot builds the lym cobra root with all module subcommands, --json flag, and JSON help.
func newRoot() *cobra.Command {
	var verbosity int

	root := &cobra.Command{
		Use:   "lym",
		Short: "drive the loomyard task board, worktrees, agents and runs",
		Long: `lym is the CLI of Loomyard, a multi-agent orchestration system that takes a
task from a written request to a reviewed change merged into the project.

It assembles every module's cobra command tree under a single root so that
all modules are discoverable via "lym --help" and every subcommand carries
its own --help and --json help output; --json prints the help as JSON and
never runs the command.

On a terminal, an operator verb prints a short readable summary of its JSON
envelope: what it did, each error and warning, and each way forward, with long
lists collapsed to a count. --envelope prints the full envelope instead; any
output that is no terminal, as an agent's or a script's, gets the envelope.

Available modules: board, config, ide, reed, fabric, selfreport, shuttle, burler, webster, weaver, stencil, loom, quarry, batten, shed, orch, cleanup, adopt, beam, report, retro, tender, hibernate, drift, gate, creel, slack, heddle, machine, claude, harden, view, peer, sandbox, version, help.
Shortcuts, declared in internal/shortcutcli's embedded file, are listed under their own heading in lym --help.`,
		SilenceUsage:  true,
		SilenceErrors: true,
		// Modules' PersistentPreRunE hooks run after root's via EnableTraverseRunHooks.
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			// With no -v the level LYM_LOG_LEVEL set at init stands,
			// so a spawned daemon keeps its spawner's Debug trace.
			if verbosity > 0 {
				logger.SetVerbosity(verbosity)
			}
			if !testing.Testing() {
				logger.MintOrAdoptAndExport()
				logger.Arm()
				installPauseGate(cmd)
				installHostWaitLimit(cmd)
				boundWaitingHeap(cmd)
				// A push that the origin refuses reaches the prime orch as creel mail from FABRIC, whichever process pushed.
				orchcli.InstallPushNotifier(cmd.Context())
				// A reconcile that rewrites or flags a reinterpreted hub config value reaches the prime orch as creel mail from RECONCILE.
				orchcli.InstallReconcileNotifier(cmd.Context())
				// Fabric takes the run records' paths, the run locks and the status codec only through these seams.
				fabriccli.InstallRequiredSeams()
				// A tented merge step runs on the host through the strand broker, which fabric's command does not import.
				fabriccli.InstallHostMergeRunner(creelcli.RunHostMerge)
				// A tented verb's commits and pulls of its own records and its hub's board reach the host the same way.
				fabricengine.InstallTentHost(creelcli.TentHost())
				// A pair's teardown drops the unread creel mail about its run, so no orch reads it as live.
				orchcli.InstallRunMailDropper()
				// A shared account link a tented session changed is mailed to an orch even by a runner with no notifier of its own.
				orchcli.InstallLinkNotifier()
				// A records replay merges the board by entry through boardengine's Bolt replayer, in the detached push child and in a pull-first Bolt write.
				fabricengine.RegisterBoltReplayer(boardengine.FabricReplay{})
				// Every event append commits the hub's event record,
				// so its replayer is registered wherever the board's is, before any line is written.
				fabricengine.RegisterBoltReplayer(hubevents.Replayer{})
				// Every board render shows each beam's and the root's autonomy and pull-request setting as the runs read them.
				boardengine.InstallBeamModeReader(hubgeom.BeamModes)
				// Heddle's renders and session passages share one renderer.
				heddleRenderer := heddleengine.Renderer{}
				// A worktree that fabric makes or moves reaches heddle through the worktree seam, to render its files.
				fabricengine.InstallWorktreeSeam(heddleengine.Seam{Renderer: heddleRenderer})
				// The hub workspace file leads a pair's folder name with its project's handle, read from the board.
				fabricengine.InstallPairFolderNamer(boardengine.WorkspaceFolderNames)
				// Each workspace file is built by the IDE module, with one beam start task, which the alt+shift+0 key runs.
				fabricengine.SetWorkspaceBuilder(&ideengine.Workspace)
				// ORCH.md, which heddle renders beside HEDDLE.md, shows the orch role the orch module renders.
				heddleengine.InstallOrchRoleReader(orchRoleReader)
				// A records replay merges heddle.json by entry through heddle's Bolt replayer.
				// That replayer also claims HEDDLE.md and the files it indexes and renders them afresh after each replay.
				fabricengine.RegisterBoltReplayer(heddleengine.Replayer{})
				// Every Claude session launched in a hub appends the passages heddle stores for its engine and role, an orch session's orch-prompt ones included.
				shuttleengine.InstallPassageReader(heddlePassageReader(heddleRenderer))
			}
			// Seeding must never block a command from running, regardless of its outcome.
			seedStencils(cmd)
			clihelp.UseReadableOutput(cmd, clihelp.WriterIsTerminal)
			if !testing.Testing() {
				writeStartHeapReportAndExit(cmd)
			}
			return nil
		},
	}

	clihelp.InstallJSONHelp(root)
	clihelp.InstallReadableOutput(root)

	root.PersistentFlags().CountVarP(&verbosity, "verbose", "v", "increase log verbosity (-v info, -vv debug)")

	cobra.EnableTraverseRunHooks = true

	root.AddCommand(
		boardcli.Command(),
		configcli.Command(),
		idecli.Command(),
		reedcli.Command(),
		fabriccli.Command(),
		selfreportcli.Command(),
		shuttlecli.Command(),
		burlercli.Command(),
		stencilcli.Command(),
		webstercli.Command(),
		weavercli.Command(),
		loomcli.Command(),
		battencli.Command(),
		shedcli.Command(),
		orchcli.Command(),
		cleanupcli.Command(),
		adoptcli.Command(),
		beamcli.Command(),
		reportcli.Command(),
		retrocli.Command(),
		tendercli.Command(),
		hibernatecli.Command(),
		driftcli.Command(),
		quarrycli.Command(),
		gatecli.Command(),
		creelcli.Command(),
		slackcli.Command(),
		heddlecli.Command(),
		machinecli.Command(),
		peercli.Command(),
		versioncli.Command(),
		claudecli.Command(),
		hardencli.Command(),
		viewcli.Command(),
		reviewcli.Command(),
		gitshimcli.Command(),
		sandboxcli.Command(),
	)

	// SetHelpCommand replaces cobra's built-in help command;
	// InitDefaultHelpCmd adds it now, because cobra would add it only at execution;
	// the tree walks read root.Commands() before that.
	root.SetHelpCommand(helpcli.Command())
	root.InitDefaultHelpCmd()

	shortcutcli.Mount(root, newRoot)

	return root
}
