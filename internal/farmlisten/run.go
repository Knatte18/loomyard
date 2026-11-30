// run.go holds the listener's entry point: its options, the one-listener lock and the bind.

package farmlisten

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lock"
)

// ErrRunning says another listener holds the hub's listener lock.
var ErrRunning = errors.New("farmlisten: the hub's farm listener is already running")

// Options is what one listener works with.
type Options struct {
	// Addr is the host:port the listener binds.
	Addr string
	// Token is the token every farm must prove it holds.
	Token []byte
	// Candidates returns the addresses a connected farm is told to dial from now on.
	Candidates func() []string
	// Paths are the listener's files.
	Paths Paths
	// Register records the running listener process; it is called once the lock is held.
	Register func() error
	// Timing is the timing of every connection.
	Timing farmwire.Timing
}

// Run serves farms until ctx ends.
// It returns ErrRunning when the hub already has a listener.
// A bind that fails is written to the state record and returned, with the way forward.
func Run(ctx context.Context, opts Options) error {
	if err := os.MkdirAll(filepath.Dir(opts.Paths.Lock), 0o700); err != nil {
		return fmt.Errorf("farmlisten: create the farm directory: %w", err)
	}
	// The wait lets a probe that holds the lock for a moment pass.
	held, ok, err := lock.AcquireWriteLockWithin(opts.Paths.Lock, lock.ProbeGrace)
	if err != nil {
		return fmt.Errorf("farmlisten: lock the listener: %w", err)
	}
	if !ok {
		return ErrRunning
	}
	defer held.Release()
	if err := opts.Register(); err != nil {
		return fmt.Errorf("farmlisten: register the listener: %w", err)
	}

	record := State{PID: os.Getpid(), Address: opts.Addr, TokenSHA256: TokenDigest(opts.Token), Farms: []Farm{}}
	listener, err := net.Listen("tcp", opts.Addr)
	if err != nil {
		cause := fmt.Errorf("farmlisten: cannot listen on %s: %w; way forward: run `lym gate farm pair`, "+
			"which picks a free port when the one in %s is held",
			opts.Addr, err, configengine.KeyName(gaterun.ConfigModule, gateslot.FarmListenKey))
		record.BindCause = cause.Error()
		return errors.Join(cause, writeState(opts.Paths, record))
	}
	defer listener.Close()
	if err := writeState(opts.Paths, record); err != nil {
		return fmt.Errorf("farmlisten: write the state: %w", err)
	}
	return accept(ctx, listener, &hub{opts: opts, record: record, held: map[string]heldFarm{}})
}
