// main.go holds the lym process entry point and its dispatch of the farm server's modes.
// It also holds the run function and the cobra root builder.

// Package main is the root command of the lym CLI.
// It offers every module's commands and the CLI's shortcuts under that single root, with --json help.
// A first argument `farm` runs the gate farm server's modes in place of that root, so none of the root's wiring runs.
// So does a bare first argument `serve` or `--probe`.
// A farm server of the separate lymfarm program runs an update in those forms.
// A farm server of lym restarts in the bare `serve` form too.
//
// The farm modes run ahead of the root: the farm machine holds no hub, and the run mode is the init of a PID namespace.
// They parse their own flags and mount no cobra tree, so the checks that walk the command tree do not see them.
// That lym is the one program, with no second binary for the farm, is held by review; no test enforces it.
//
// `lym tent doorman` runs ahead of the root too.
// It judges a call from a tent, and the root then runs the admitted command.
// In a tent, a command that has to run outside goes out before the root is built.
package main

import (
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/spawn"
	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/actioncli"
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
	"github.com/Knatte18/loomyard/internal/hardencli"
	"github.com/Knatte18/loomyard/internal/heddlecli"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/helpcli"
	"github.com/Knatte18/loomyard/internal/hibernatecli"
	"github.com/Knatte18/loomyard/internal/hindsightcli"
	"github.com/Knatte18/loomyard/internal/hubcli"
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
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/peercli"
	"github.com/Knatte18/loomyard/internal/quarrycli"
	"github.com/Knatte18/loomyard/internal/reedcli"
	"github.com/Knatte18/loomyard/internal/reportcli"
	"github.com/Knatte18/loomyard/internal/retrocli"
	"github.com/Knatte18/loomyard/internal/reviewcli"
	"github.com/Knatte18/loomyard/internal/rewritecli"
	"github.com/Knatte18/loomyard/internal/sandboxcli"
	"github.com/Knatte18/loomyard/internal/sandboxhub"
	"github.com/Knatte18/loomyard/internal/selfreportcli"
	"github.com/Knatte18/loomyard/internal/shedcli"
	"github.com/Knatte18/loomyard/internal/shortcutcli"
	"github.com/Knatte18/loomyard/internal/shuttlecli"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/slackcli"
	"github.com/Knatte18/loomyard/internal/stencilcli"
	"github.com/Knatte18/loomyard/internal/tendercli"
	"github.com/Knatte18/loomyard/internal/tentcli"
	"github.com/Knatte18/loomyard/internal/versioncli"
	"github.com/Knatte18/loomyard/internal/viewcli"
	"github.com/Knatte18/loomyard/internal/weavercli"
	"github.com/Knatte18/lymnet/farmserve"
)

// main runs the farm server mode or the lym command that the process arguments name, and exits with its exit code.
func main() {
	// Set ahead of the farm modes, so that lym's trace holds their process starts too.
	spawn.SetLog(logger.Info)
	spawn.SetQuietLog(logger.Debug)
	// Set ahead of the farm modes, so that no farm line is lost from lym's logger.
	netlog.Set(netlog.Sink{
		Debug: logger.Debug, Info: logger.Info, Warn: logger.Warn,
		SetOutput: logger.SetOutput, ShowInfo: logger.ShowInfo,
	})
	// The farm modes run on a farm machine with no hub, and the run mode runs as the init of a PID namespace.
	// So none of the root's hooks, flags, log setup or exit steps run for them.
	if args, ok := farmserve.ModeArgs(os.Args[1:]); ok {
		runFarm(args)
	}
	args, endAdmission := os.Args[1:], func() {}
	if words, ok := tentcli.DoormanWords(args); ok {
		admission, err := tentcli.Admit(words)
		if err != nil {
			os.Exit(output.Err(os.Stdout, err.Error()))
		}
		args, endAdmission = admission.Args, admission.End
	} else if code, sent := tentcli.SendOut(args, os.Stdin, os.Stdout, os.Stderr); sent {
		os.Exit(code)
	}
	gitexec.SetKillReporter(logGitKill)
	// The production binary's contract is stdout and stderr split.
	code := run(args, os.Stdout, os.Stderr)
	endAdmission()
	// The process run directory exists only if this process created one;
	// a removal error is left to the next start's sweep.
	_ = lymtemp.Remove()
	os.Exit(code)
}

// logGitKill logs the outcome of killing a remote git command that timed out or whose call was cancelled.
// A non-nil groupErr means git was killed alone,
// so a descendant of git, such as its remote helper, may outlive it.
func logGitKill(args []string, pid int, groupErr error) {
	if groupErr != nil {
		logger.Warn("gitexec: killed only git at its deadline or its call's cancel; a descendant may outlive it", "args", args, "pid", pid, "cause", groupErr)
		return
	}
	logger.Info("gitexec: killed git's process group at its deadline or its call's cancel", "args", args, "pid", pid)
}

// run executes args against a fresh root, writing to stdout and stderr, and returns the exit code.
// A JSON error envelope goes to stdout.
// One writer may serve as both stdout and stderr, and then holds all output.
func run(args []string, stdout, stderr io.Writer) int {
	root := newRoot()
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.SetArgs(args)
	code := clihelp.RunRoot(root, stdout)
	notifyExitAndSweep(code, sharedTraceName(root, args))
	return code
}

// detachedChild returns what the spawn flags of the board's pusher say about the executing command.
// An undeclared or unset flag reads false.
func detachedChild(cmd *cobra.Command) tendercli.DetachedChild {
	flag := cmd.Flags().Lookup(fabriclayout.PusherBoardFlag)
	return tendercli.DetachedChild{HubScope: flag != nil && flag.Changed}
}

// installPauseGate installs the pause gate that holds this process's network git and GitHub calls.
// The gate holds them only while a pause covers the process.
// It holds only a run's own process; an operator's verb passes.
func installPauseGate(cmd *cobra.Command) {
	tendercli.InstallNetworkGate(cmd.Context(), detachedChild(cmd), runCommand(cmd))
}

// installHostWaitLimit bounds how long this process waits out the machine's wait on a host by its role's keep-warm cap.
// The calling agent blocks on the verb, so a wait past the cap is refused and the work stays owed.
// A process with no strand installs none, and neither does an internal command or a detached child.
// A daemon and a detached pusher are such commands, and they wait at most the longest host wait in all.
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
lists collapsed to a count. A warning is one short line; -v prints its whole
text. --envelope prints the full envelope and whole warnings instead; any
output that is no terminal, as an agent's or a script's, gets both.

Available modules: board, config, ide, reed, fabric, selfreport, shuttle, burler, weaver, stencil, loom, quarry, batten, shed, orch, cleanup, adopt, beam, report, retro, hindsight, rewrite, tender, hibernate, tent, drift, gate, creel, slack, heddle, machine, hub, claude, harden, view, peer, sandbox, action, version, help.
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
			// Ahead of every step that can warn.
			clihelp.UseShortWarnings(cmd, clihelp.WriterIsTerminal)
			if !testing.Testing() {
				logger.MintOrAdoptAndExport()
				logger.Arm()
				installPauseGate(cmd)
				installHostWaitLimit(cmd)
				boundWaitingHeap(cmd)
				installHeapReportSignal(cmd)
				// A push that the origin refuses reaches the prime orch as creel mail from FABRIC, whichever process pushed.
				orchcli.InstallPushNotifier(cmd.Context())
				// A reconcile that rewrites or flags a reinterpreted hub config value reaches the prime orch as creel mail from RECONCILE.
				orchcli.InstallReconcileNotifier(cmd.Context())
				// Fabric takes the run records' paths, the run locks and the status codec only through these seams.
				fabriccli.InstallRequiredSeams()
				// A pair's teardown drops the unread creel mail about its run, so no orch reads it as live.
				orchcli.InstallRunMailDropper()
				// The dobby runs its pushers inside its own process, through loom's host, which beam's command does not import.
				beamcli.InstallPusherHost(loomcli.HostPushersInProcess)
				// A records replay merges the board by entry through boardengine's Bolt replayer.
				fabricengine.RegisterBoltReplayer(boardengine.FabricReplay{})
				// Every event append commits the hub's event record,
				// so its replayer is registered wherever the board's is, before any line is written.
				fabricengine.RegisterBoltReplayer(hubevents.Replayer{})
				// Every board render shows each beam's and the root's autonomy and pull-request setting as the runs read them.
				boardengine.InstallBeamModeReader(hubgeom.BeamModes)
				heddleRenderer := heddleengine.Renderer{}
				// A worktree that fabric makes or moves reaches heddle through the worktree seam, to render its files.
				// A dev build renders them only in its sandboxes.
				fabricengine.InstallWorktreeSeam(heddleengine.Seam{Renderer: heddleRenderer, Refuses: func(boltDir string) error {
					return sandboxhub.RefuseDevBuild(filepath.Dir(boltDir))
				}})
				// The hub workspace file leads a pair's folder name with its project's handle, read from the board.
				fabricengine.InstallPairFolderNamer(boardengine.WorkspaceFolderNames)
				// Each workspace file is built by the IDE module, with one beam start task, which the alt+shift+0 key runs.
				fabricengine.SetWorkspaceBuilder(&ideengine.Workspace)
				// ORCH.md, which heddle renders beside HEDDLE.md, shows the orch role the orch module renders.
				heddleengine.InstallOrchRoleReader(orchRoleReader)
				// A records replay merges heddle.json by entry through heddle's Bolt replayer.
				// That replayer also claims HEDDLE.md and the files it indexes and renders them afresh after each replay.
				// A dev build renders them only in its sandboxes.
				fabricengine.RegisterBoltReplayer(heddleengine.Replayer{KeepsPages: func(boltDir string) bool {
					return sandboxhub.DevBuildLeaves(filepath.Dir(boltDir))
				}})
				// Every Claude session launched in a hub appends the passages heddle stores for its engine and role, an orch session's orch-prompt ones included.
				shuttleengine.InstallPassageReader(heddlePassageReader(heddleRenderer))
			}
			// Seeding must never block a command from running.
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
		hindsightcli.Command(),
		rewritecli.Command(),
		tendercli.Command(),
		hibernatecli.Command(),
		tentcli.Command(),
		driftcli.Command(),
		quarrycli.Command(),
		gatecli.Command(),
		creelcli.Command(),
		slackcli.Command(),
		heddlecli.Command(),
		machinecli.Command(),
		hubcli.Command(),
		peercli.Command(),
		versioncli.Command(),
		claudecli.Command(),
		hardencli.Command(),
		viewcli.Command(),
		reviewcli.Command(),
		sandboxcli.Command(),
		actioncli.Command(),
	)

	// SetHelpCommand replaces cobra's built-in help command;
	// InitDefaultHelpCmd adds it now, because cobra would add it only at execution;
	// the tree walks read root.Commands() before that.
	root.SetHelpCommand(helpcli.Command())
	root.InitDefaultHelpCmd()

	shortcutcli.Mount(root, newRoot)

	return root
}
