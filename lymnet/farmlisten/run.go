// run.go holds the listener's entry point: its options, the one-listener lock, its sockets and what it then serves.

package farmlisten

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netlog"
)

// ErrRunning says another listener holds the hub's listener lock.
var ErrRunning = errors.New("farmlisten: the hub's farm listener is already running")

// ReplaceListenerVerb names the verb under `lym gate farm` that brings a hub's listener onto the installed lym.
const ReplaceListenerVerb = "replace-listener"

// Options is what one listener works with.
type Options struct {
	// Token is the token every farm must prove it holds.
	Token []byte
	// Peers are this machine's names for the farm machines whose farms the listener holds, one farm each, in the hub's order.
	// Empty holds one farm, of any machine that proves the token.
	Peers []string
	// Paths are the listener's files.
	Paths Paths
	// Toolchain is this machine's toolchain of the hub's language, which the record names and a run is admitted by.
	// An empty version leaves the farm's runs the farm's own.
	Toolchain farmwire.Toolchain
	// ExtraToolchains are this machine's toolchains of other languages, which every relayed run asks for.
	ExtraToolchains []farmwire.Toolchain
	// Channels are the consumers of the links to the farms.
	Channels []Channel
	// Machine is this machine's name, as a farm is told it with a release; empty names none.
	Machine string
	// FarmBinary is this hub's own lym binary, whose build the listener compares with the farm's.
	// A farm of another build that takes no releases is sent the lym of the release this machine holds.
	// Empty compares and sends nothing.
	FarmBinary string
	// Register records the running listener process; it is called once the lock is held.
	Register func() error
	// Timing is the timing of every connection.
	Timing farmwire.Timing
	// Draining reports whether the listener must drain, and why; nil never drains.
	Draining func() (bool, string)
	// DrainFiles are the files whose change makes the listener read Draining sooner.
	DrainFiles []string
	// DrainAfter is how the drain's own wait waits, as time.After does; nil means time.After.
	DrainAfter func(time.Duration) <-chan time.Time
	// DrainWait, when positive, replaces the drain wait's one-second first period and its eight-second ceiling.
	// One below a second counts as a second.
	DrainWait time.Duration
	// BinarySHA256 is the SHA-256 in hex of the lym binary the listener runs, which the state record keeps.
	BinarySHA256 string
	// Release holds this machine's facts about releases, the one it holds and those a farm offers.
	// Nil ignores every offer and reads as a machine that holds none.
	Release *lymrelease.Machine
	// RecordEvent records what happened to an offered release; nil records none.
	RecordEvent func(what string)
	// ReleaseFetchBound is the longest a release fetch may take from its request to its last chunk.
	// Zero means the ReleaseFetchBound constant.
	ReleaseFetchBound time.Duration
}

// Run serves farms and gate calls until ctx ends, or until a drain has no active run left.
// It returns ErrRunning when the hub already has a listener.
// It returns an error for two channels of one name, and for a frame type claimed twice or read by the listener itself.
// It takes farms on the farm socket of opts.Paths and gate calls on the gate call socket, and opens no TCP port.
// A farm socket that cannot be listened on is written to the state record and returned, with the way forward.
// A gate call socket that cannot be listened on is written to the state record, and farms are served without it.
// It returns only once no release install is under way.
func Run(ctx context.Context, opts Options) error {
	if err := checkChannels(opts.Channels); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(opts.Paths.Lock), 0o700); err != nil {
		return fmt.Errorf("farmlisten: create the farm directory: %w", err)
	}
	// The wait lets a probe that holds the lock for a moment pass.
	held, ok, err := filelock.AcquireWithin(opts.Paths.Lock, filelock.ProbeGrace)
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

	record := State{
		PID: os.Getpid(), TokenSHA256: TokenDigest(opts.Token), Started: time.Now().UTC(),
		Provisioned:  append([]farmwire.Toolchain{opts.Toolchain}, opts.ExtraToolchains...),
		BinarySHA256: opts.BinarySHA256,
	}
	farms := newHub(opts, record)
	listener, err := listenSocket(string(opts.Paths.Farms))
	if err != nil {
		farms.record.BindCause = err.Error()
		return errors.Join(err, writeState(opts.Paths, farms.stateRecord()))
	}
	defer listener.Close()
	// The socket is listened on before the state is written, so a call that reads the state finds it.
	socket, err := listenSocket(opts.Paths.Socket)
	if err != nil {
		netlog.Warn("farmlisten: gate calls cannot reach the listener", "err", err)
		farms.record.SocketCause = err.Error()
	} else {
		defer socket.Close()
	}
	if err := writeState(opts.Paths, farms.stateRecord()); err != nil {
		return fmt.Errorf("farmlisten: write the state: %w", err)
	}

	// Every connection has ended once accept returns, so no further offer is taken while these are waited out.
	defer farms.offers.Wait()
	var serving sync.WaitGroup
	defer serving.Wait()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	if socket != nil {
		serving.Go(func() {
			if err := farms.serveSocket(ctx, socket); err != nil {
				netlog.Warn("farmlisten: gate calls are no longer served", "err", err)
			}
		})
	}
	if opts.Draining != nil {
		serving.Go(func() { farms.drainWhen(ctx, opts.Draining, stop) })
	}
	return accept(ctx, listener, farms)
}
