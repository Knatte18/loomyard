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

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/relayengine"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/tentengine"
)

// pidLineWriter is an io.Writer that writes each complete line to dst,
// opened with the creel daemon log's pid prefix of this process.
// Each line goes to dst in one call, so two daemons appending to one file never interleave inside a line.
type pidLineWriter struct {
	dst     io.Writer
	mu      sync.Mutex
	pending []byte
}

// Write writes each line that p completes to dst;
// a trailing partial line waits for its newline.
// It always returns len(p), and it returns dst's error when a write to dst fails.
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

// runDaemon serves the hub at hubPath until a signal or a replaced binary ends it, and returns the error.
// It writes the daemon start header to stderr,
// and logs a failed start at Warn unless another daemon is already serving.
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

// serveDaemon serves the hub at hubPath until ctx is done, an interrupt or SIGTERM arrives,
// or the binary is replaced, and returns its error.
// It creates the hub's socket directory before the daemon starts.
func serveDaemon(ctx context.Context, hubPath string) error {
	geometry, tempRoot, err := hubGeometry(hubPath)
	if err != nil {
		return err
	}
	if err := hubgeom.MakeCreelSocketDir(geometry.SocketPath); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	return creelengine.Run(ctx, daemonOptions(geometry, hubPath, tempRoot))
}

// daemonOptions builds the engine options of the daemon of the hub at hubPath.
// A post a run relay holds falls back to its orch once the relay has left it untended for `FallbackAfter`.
func daemonOptions(geometry creelengine.Geometry, hubPath, tempRoot string) creelengine.Options {
	return creelengine.Options{
		Geometry: geometry,
		Delivery: NewHubDelivery(hubPath, reedengine.Outside{}),
		Hubs:     daemonHubs(geometry, tempRoot),
		Bridge:   newSlackBridge(hubPath),
		RecordEvent: func(draft hubevents.Draft) {
			boardengine.RecordEvents(fabriclayout.BoardDir(hubPath), draft)
		},
		Clock:         realClock{},
		ParentPID:     proc.ParentPID,
		DoorLabel:     tentengine.DoorLabel,
		GOOS:          runtime.GOOS,
		Replaced:      selfexec.New().Replaced,
		LockWait:      creelengine.PlacementLockWait,
		FallbackAfter: relayengine.StaleAfter,
	}
}
