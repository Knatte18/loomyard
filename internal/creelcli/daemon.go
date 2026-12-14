// daemon.go runs the creel daemon of one hub: its pid-prefixed log, its start header and the engine wired to the hub.

package creelcli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"sync"
	"syscall"
	"time"

	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchroute"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/strandbroker"
)

// pidLineWriter writes lines to dst, each opened with the creel daemon log's pid prefix of this process.
// It buffers a line until its newline arrives.
// Each line goes to dst in one call, so two daemons appending to one file never interleave inside a line.
type pidLineWriter struct {
	dst     io.Writer
	mu      sync.Mutex
	pending []byte
}

// Write splits p into lines and writes each completed line, prefixed, to dst; a trailing partial line waits for its newline.
// It always reports len(p), and it returns dst's error when a write to dst fails.
func (w *pidLineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pending = append(w.pending, p...)
	prefix := creelengine.DaemonLogPrefix(os.Getpid())
	for {
		end := bytes.IndexByte(w.pending, '\n')
		if end < 0 {
			return len(p), nil
		}
		line := prefix + string(w.pending[:end+1])
		w.pending = w.pending[end+1:]
		if _, err := io.WriteString(w.dst, line); err != nil {
			return len(p), err
		}
	}
}

// runDaemon serves the hub at hubPath until a signal or a replaced binary ends it.
// It writes the daemon start header to stderr first,
// and it logs a failed start at Warn unless another daemon is already serving, then returns the error.
func runDaemon(ctx context.Context, hubPath string, stderr io.Writer) error {
	if _, err := fmt.Fprintln(stderr, creelengine.DaemonStartHeader(os.Getpid(), time.Now())); err != nil {
		return fmt.Errorf("write the daemon start header: %w", err)
	}
	logger.SetOutput(&pidLineWriter{dst: stderr})
	logger.SetVerbosity(0)
	err := serveDaemon(ctx, hubPath)
	if err != nil && !errors.Is(err, creelengine.ErrDaemonRunning) {
		logger.Warn("creel: the daemon did not start or ended with an error", "error", err)
	}
	return err
}

// serveDaemon resolves the hub's geometry, creates its socket directory and runs the engine's daemon over it.
func serveDaemon(ctx context.Context, hubPath string) error {
	geometry, tempRoot, err := hubGeometry(hubPath)
	if err != nil {
		return err
	}
	if err := hubgeom.MakeCreelSocketDir(geometry.SocketPath); err != nil {
		return err
	}
	// A leftover stage directory holds only a copy of an index a session writes anyway, so a failed sweep stops nothing.
	if err := fabricengine.SweepHostStageDirs(hubPath); err != nil {
		logger.Warn("creel: leftover host stage directories could not be removed", "error", err)
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	// git follows a symlink when it appends a reflog, and a confined session can plant one where a new log would go,
	// so no git the daemon starts creates a reflog; one that exists is still appended to.
	defer gitexec.StopReflogs()()
	return creelengine.Run(ctx, daemonOptions(geometry, hubPath, tempRoot))
}

// wireBroker builds the reed engine and the shuttle runner over it for the worktree at location, with the real outside.
// The strand broker reads each worktree's configs per call through it.
func wireBroker(location *lymcwd.Location) (*reedengine.Engine, *shuttleengine.Runner, error) {
	ops, err := wireShuttle(location, shuttleengines.New, reedengine.Outside{})
	if err != nil {
		return nil, nil, err
	}
	return ops.reed, ops.runner, nil
}

// daemonOptions builds the engine options of the daemon of the hub at hubPath.
// A post an autonomy module holds falls back to its orch once the module's tick record would count as stale.
// The strand broker is filled here, over each worktree's reed and shuttle.
func daemonOptions(geometry creelengine.Geometry, hubPath, tempRoot string) creelengine.Options {
	return creelengine.Options{
		Geometry: geometry,
		Delivery: NewHubDelivery(hubPath, reedengine.Outside{}),
		Hubs:     daemonHubs(geometry, tempRoot),
		Bridge:   newSlackBridge(hubPath),
		Broker:   strandbroker.New(strandbroker.Deps{HubPath: hubPath, Wire: wireBroker, ParentPID: proc.ParentPID}),
		Tenting:  newHubTenting(geometry, hubPath),
		// The daemon runs outside every tent, so its liveness reading is the host's.
		ParentReceiver: daemonParentReceiver(hubPath, orchroute.Live),
		RecordEvent: func(draft hubevents.Draft) {
			boardengine.RecordEvents(fabriclayout.BoardDir(hubPath), draft)
		},
		Clock:         realClock{},
		ParentPID:     proc.ParentPID,
		GOOS:          runtime.GOOS,
		Replaced:      selfexec.New().Replaced,
		LockWait:      creelengine.PlacementLockWait,
		FallbackAfter: autonomyengine.StaleAfter,
	}
}
