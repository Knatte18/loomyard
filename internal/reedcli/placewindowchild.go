// placewindowchild.go implements the hidden `place-window` reed verb.
// The verb is the detached process that places one terminal window.
// It resolves the hub's facts from its flags.
// It places the window through internal/kwinplace.
// It runs the machine's window command for a window it did not move.

package reedcli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/desktophook"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/kwinplace"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/spf13/cobra"
)

// handedWindow is the window the verb's flags tell it to place.
type handedWindow struct {
	hubPath  string
	worktree string
	title    string
	pid      int
	prime    bool
	// armed names the script loaded before the window's launch to put it on its desktop, "" for none.
	armed string
}

// placeWindowCmd builds the hidden `place-window` subcommand.
// It always exits zero: whatever keeps a window from being placed is logged,
// and the window stays open.
func (c *reedCLI) placeWindowCmd() *cobra.Command {
	var window handedWindow

	cmd := &cobra.Command{
		Use: fmt.Sprintf("%s --%s <path> --%s <name> --%s <title> --%s <n>",
			kwinplace.ChildVerbName, kwinplace.ChildHubFlag, kwinplace.ChildWorktreeFlag, kwinplace.ChildTitleFlag, kwinplace.ChildPIDFlag),
		Short:       "place a just-opened terminal window, or run the machine's window command for it",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `Can be used to get a new window into its place without making the command that opened it wait.
A window it cannot place stays where it opened: the log says why, and the command still succeeds.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			placeHandedWindow(ctx, window)
			clihelp.SetExit(cmd.Context(), output.Ok(cmd.OutOrStdout(), map[string]any{"worktree": window.worktree}))
			return nil
		},
	}

	cmd.Flags().StringVar(&window.hubPath, kwinplace.ChildHubFlag, "", "hub holding the window's worktree")
	cmd.Flags().StringVar(&window.worktree, kwinplace.ChildWorktreeFlag, "", "name of the window's worktree")
	cmd.Flags().StringVar(&window.title, kwinplace.ChildTitleFlag, "", "title the window was opened with")
	cmd.Flags().IntVar(&window.pid, kwinplace.ChildPIDFlag, 0, "process id of the window")
	cmd.Flags().BoolVar(&window.prime, kwinplace.ChildPrimeFlag, false, "the window is the prime worktree's own")
	cmd.Flags().StringVar(&window.armed, kwinplace.ChildArmedFlag, "", "plugin of the script loaded before the launch to put the window on its desktop")
	for _, name := range []string{kwinplace.ChildHubFlag, kwinplace.ChildWorktreeFlag, kwinplace.ChildTitleFlag, kwinplace.ChildPIDFlag} {
		// MarkFlagRequired fails only for a flag the command does not declare.
		if err := cmd.MarkFlagRequired(name); err != nil {
			panic(err)
		}
	}

	return cmd
}

// placeHandedWindow places the window, logging whatever fails.
// Its trace goes among the logs of the window's worktree, so a run's logs show where its window went and why.
// A worktree that does not resolve has its trace go among the hub's logs.
// A window it did not move gets the window command of its worktree.
// A window whose placement cannot be resolved is still recorded and settled, so no other window waits on it.
func placeHandedWindow(ctx context.Context, window handedWindow) {
	location, err := lymcwd.NamedWorktree(window.hubPath, window.worktree)
	if err != nil {
		logger.SetDurableSinkDir(fabriclayout.HubLogsDir(window.hubPath))
		recordUnplacedWindow(window)
		logger.Warn("reed place-window: the worktree does not resolve; the window is left where it opened and no window command runs",
			"worktree", window.worktree, "hub", window.hubPath, "error", err)
		return
	}
	logger.SetDurableSinkDir(logger.LogsDir(location))
	dirs := fabricengine.ConfigDirs(location)
	afterPlace := func(ctx context.Context) error {
		return desktophook.AfterPlacement(ctx, dirs, location.AnchorPath())
	}

	request, err := placementRequest(location, dirs, window)
	var runner *kwinplace.Runner
	if err == nil {
		runner, err = kwinplace.NewRunner()
	}
	if err != nil {
		recordUnplacedWindow(window)
		logger.Warn("reed place-window: the window is left where it opened", "worktree", window.worktree, "error", err)
		if ctx.Err() != nil {
			return
		}
		if err := afterPlace(ctx); err != nil {
			logger.Warn("reed place-window: the window command failed; the window is open", "worktree", window.worktree, "error", err)
		}
		return
	}

	if err := kwinplace.NewFlow(runner, afterPlace).Place(ctx, request); err != nil {
		logger.Warn("reed place-window: placement or window command failed; the window is open", "worktree", window.worktree, "error", err)
	}
}

// recordUnplacedWindow records the window in the hub's remembered places and settles its entry.
func recordUnplacedWindow(window handedWindow) {
	path := kwinplace.PlacesPath(fabriclayout.BoltDir(window.hubPath))
	now := time.Now()
	err := errors.Join(
		kwinplace.RecordOpen(path, window.worktree, window.pid, window.title, now),
		kwinplace.Settle(path, window.worktree, window.pid, "", now),
	)
	if err != nil {
		logger.Warn("reed place-window: window not recorded", "worktree", window.worktree, "error", err)
	}
}

// placementRequest resolves what placing the window of the worktree at location takes from its hub and config.
func placementRequest(location *lymcwd.Location, dirs configengine.Dirs, window handedWindow) (kwinplace.Request, error) {
	primeName, err := fabricengine.PrimeName(location)
	if err != nil {
		return kwinplace.Request{}, fmt.Errorf("resolve the prime; way forward: repair the hub's worktrees, then open the window again: %w", err)
	}
	prime, err := lymcwd.NamedWorktree(window.hubPath, primeName)
	if err != nil {
		return kwinplace.Request{}, fmt.Errorf("resolve the prime's worktree; way forward: repair it, then open the window again: %w", err)
	}

	// The prime's own window has no parent,
	// and an empty slug names the prime to the settings chain.
	slug, parent := "", ""
	var parentClients func() ([]int, error)
	if !window.prime {
		slug = window.worktree
		parent, err = hubgeom.ParentOf(prime, window.worktree)
		if err != nil {
			return kwinplace.Request{}, fmt.Errorf("resolve the parent; way forward: repair what the error names, then open the window again: %w", err)
		}
		if parent == "" {
			parent = primeName
		}
		parentClients = func() ([]int, error) { return sessionClientPIDs(window.hubPath, parent) }
	}

	desktop, err := desktophook.LoadConfig(dirs)
	if err != nil {
		return kwinplace.Request{}, fmt.Errorf("load the desktop config: %w", err)
	}
	mode, modeFrom, err := windowPlacementMode(prime, slug, desktop.WindowPlacement)
	if err != nil {
		return kwinplace.Request{}, err
	}

	return kwinplace.Request{
		BoltDir:       fabriclayout.BoltDir(window.hubPath),
		Worktree:      window.worktree,
		Title:         window.title,
		PID:           window.pid,
		Prime:         window.prime,
		Parent:        parent,
		ParentClients: parentClients,
		Mode:          mode,
		ModeFrom:      modeFrom,
		Worktrees:     func() ([]string, error) { return hubWorktreeNames(location.AnchorPath()) },
		Armed:         window.armed,
	}, nil
}

// sessionClientPIDs returns the process ids of the terminal clients attached to the reed session of the named worktree.
func sessionClientPIDs(hubPath, worktree string) ([]int, error) {
	location, err := lymcwd.NamedWorktree(hubPath, worktree)
	if err != nil {
		return nil, fmt.Errorf("resolve the worktree %q: %w", worktree, err)
	}
	cfg, err := reedengine.LoadConfig(fabricengine.ConfigDirs(location), "reed")
	if err != nil {
		return nil, fmt.Errorf("load the reed config of %q: %w", worktree, err)
	}
	geom, err := hubgeom.ReedGeometry(location)
	if err != nil {
		return nil, fmt.Errorf("resolve the reed session of %q: %w", worktree, err)
	}
	return reedengine.New(cfg, geom, shuttleengines.EnvScrub()).ClientPIDs()
}

// windowPlacementMode returns the window placement mode in force for the window of the worktree slug names,
// and, for the placement's log, the key and the place that set it.
// An empty slug names the prime,
// and machineMode is the machine's own mode.
func windowPlacementMode(prime *lymcwd.Location, slug, machineMode string) (mode, modeFrom string, err error) {
	perTaskKey := configengine.KeyName(dobbyengine.ConfigSpec().Name, dobbyengine.WindowPlacementKey)
	chain, err := hubgeom.TaskSettingChain(prime, slug)
	if err != nil {
		return "", "", fmt.Errorf("resolve the chain %s is read over; way forward: repair what the error names: %w", perTaskKey, err)
	}
	perTask, source, err := dobbyengine.LookupWithSource(chain, dobbyengine.WindowPlacementKey)
	if err != nil {
		return "", "", fmt.Errorf("read %s; way forward: set it in the task's or its project's run_settings, "+
			"or fix it in the beam's or prime's file the error names: %w", perTaskKey, err)
	}
	// The template answers TemplateSource, which indexes no place.
	placeName := ""
	if source != dobbyengine.TemplateSource {
		placeName = chain.Places[source].Name
	}
	mode, modeFrom = placementModeFrom(perTask, placeName, machineMode)
	return mode, modeFrom, nil
}

// placementModeFrom returns the window placement mode that the per-task value perTask and machineMode put in force,
// and, for the placement's log, the key and the place that set it.
// placeName names the place that set perTask, and is empty for the prime.
func placementModeFrom(perTask, placeName, machineMode string) (mode, modeFrom string) {
	perTaskKey := configengine.KeyName(dobbyengine.ConfigSpec().Name, dobbyengine.WindowPlacementKey)
	// The inheriting value is tested first, since the template gives it with no place name.
	switch {
	case perTask == beamsetting.WindowPlacementInherit:
		// The machine's mode is kept for each hub, so another hub's value never reaches here.
		modeFrom = configengine.KeyName(desktophook.ConfigSpec().Name, desktophook.WindowPlacementKey) + " of this hub on this machine"
	case placeName == "":
		modeFrom = perTaskKey + " of the prime"
	default:
		modeFrom = fmt.Sprintf("%s of %s", perTaskKey, placeName)
	}
	return kwinplace.Mode(perTask, machineMode), modeFrom
}

// hubWorktreeNames returns the name of every worktree of the repository holding dir.
func hubWorktreeNames(dir string) ([]string, error) {
	entries, err := fabricengine.List(dir)
	if err != nil {
		return nil, fmt.Errorf("list the hub's worktrees: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, filepath.Base(filepath.FromSlash(entry.Path)))
	}
	return names, nil
}
