// placewindow.go is the hidden `lym area place-window`, the child that places a window the area's supervisor opened.
// It reads nothing under the hub root and takes nothing from the hub's config.

package areacli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/kwinplace"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// The verb's name and the flags only it takes.
const (
	placeWindowVerb = "place-window"
	pidFlag         = "pid"
	titleFlag       = "title"
	placementFlag   = "placement"
)

// placementRecordsDirName is the directory in the area state directory that holds the run-process records of a placement.
const placementRecordsDirName = "placement-records"

// placedWindow is the window the verb's flags tell it to place.
type placedWindow struct {
	pid      int
	worktree string
	title    string
	// mode is the window placement mode the area file sets: off, same or next.
	mode string
}

// placeWindowCmd returns the hidden `lym area place-window`.
// It always exits zero: whatever keeps a window from being placed is logged, and the window stays open.
func placeWindowCmd() *cobra.Command {
	var window placedWindow
	cmd := verb(&cobra.Command{
		Use: fmt.Sprintf("%s --%s <n> --%s <name> --%s <title>",
			placeWindowVerb, pidFlag, worktreeFlag, titleFlag),
		Short: "place a window the area's supervisor opened",
		Long: `Places the window of the given process as lym reed place-window does, with the
placement mode the area file sets. It takes its state directory from its working
directory, reads nothing under the hub, and applies no hub config.`,
		Args: cobra.NoArgs,
	}, clihelp.AudienceInternal, func(ctx context.Context, out io.Writer, _ []string) int {
		if tenting.Inside() {
			return output.Err(out, shuttleengine.NoBrokerRequest("lym area "+placeWindowVerb+" places a host window").Error())
		}
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		stateDir, err := lymcwd.CwdFrom(ctx)
		if err != nil {
			logger.Warn("area place-window: the working directory is unknown; the window is left where it opened", "err", err)
		} else {
			placeHostWindow(ctx, stateDir, window)
		}
		return output.Ok(out, map[string]any{"worktree": window.worktree})
	})
	cmd.Flags().IntVar(&window.pid, pidFlag, 0, "process id of the window")
	cmd.Flags().StringVar(&window.worktree, worktreeFlag, "", "name of the window's worktree")
	cmd.Flags().StringVar(&window.title, titleFlag, "", "title the window was opened with")
	cmd.Flags().StringVar(&window.mode, placementFlag, areaengine.File{}.PlacementMode(),
		"window placement mode: off, same or next")
	for _, name := range []string{pidFlag, worktreeFlag, titleFlag} {
		_ = cmd.MarkFlagRequired(name)
	}
	return cmd
}

// placeHostWindow places window, with the area state directory stateDir holding its logs, records and remembered places.
// A window that cannot be placed is still recorded and settled, and the reason is logged.
func placeHostWindow(ctx context.Context, stateDir string, window placedWindow) {
	logger.SetDurableSinkDir(filepath.Join(stateDir, logDirName))
	if err := errors.Join(refuseInside(), areaengine.CheckWorktreeName(window.worktree)); err != nil {
		logger.Warn("area place-window: the window is left where it opened", "worktree", window.worktree, "err", err)
		return
	}
	records := filepath.Join(stateDir, placementRecordsDirName)
	if err := runproc.Register(records, window.worktree, runproc.SelfRecord(runproc.RolePlacement)); err != nil {
		logger.Warn("area place-window: the placement is not registered", "worktree", window.worktree, "err", err)
	}

	runner, err := kwinplace.NewRunner()
	if err != nil {
		recordUnplacedHostWindow(stateDir, window)
		logger.Warn("area place-window: the window is left where it opened", "worktree", window.worktree, "err", err)
		return
	}
	// The hub's window command is agent-written config, so no command runs after the placement.
	flow := kwinplace.NewFlow(runner, func(context.Context) error { return nil })
	if err := flow.Place(ctx, hostPlacementRequest(stateDir, window)); err != nil {
		logger.Warn("area place-window: placement failed; the window is open", "worktree", window.worktree, "err", err)
	}
}

// hostPlacementRequest builds the placement of window from its flags and the state directory alone.
// The window is placed as the prime's own: it has no parent orch whose window it counts from.
func hostPlacementRequest(stateDir string, window placedWindow) kwinplace.Request {
	placesPath := kwinplace.PlacesPath(stateDir)
	return kwinplace.Request{
		BoltDir:  stateDir,
		Worktree: window.worktree,
		Title:    window.title,
		PID:      window.pid,
		Prime:    true,
		Mode:     window.mode,
		ModeFrom: "the area file's " + areaengine.WindowPlacementKey,
		// Every remembered window is kept, since no hub lists the worktrees that still exist.
		Worktrees: func() ([]string, error) {
			return append(slices.Collect(maps.Keys(kwinplace.ReadPlaces(placesPath))), window.worktree), nil
		},
	}
}

// recordUnplacedHostWindow records the window in the remembered places of stateDir and settles its entry.
func recordUnplacedHostWindow(stateDir string, window placedWindow) {
	path := kwinplace.PlacesPath(stateDir)
	now := time.Now()
	err := errors.Join(
		kwinplace.RecordOpen(path, window.worktree, window.pid, window.title, now),
		kwinplace.Settle(path, window.worktree, window.pid, "", now),
	)
	if err != nil {
		logger.Warn("area place-window: the window is not recorded", "worktree", window.worktree, "err", err)
	}
}
