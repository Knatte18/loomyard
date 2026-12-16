// run.go holds the listener's entry point: its options, the one-listener lock, the binds and what it then serves.

package farmlisten

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymrelease"
)

// ErrRunning says another listener holds the hub's listener lock.
var ErrRunning = errors.New("farmlisten: the hub's farm listener is already running")

// ReplaceListenerVerb names the verb under `lym gate farm` that replaces a listener of another lym binary.
const ReplaceListenerVerb = "replace-listener"

// Options is what one listener works with.
type Options struct {
	// Addr is the host:port the listener binds.
	Addr string
	// Token is the token every farm must prove it holds.
	Token []byte
	// Peer is this machine's name for the one farm machine the listener holds; empty holds any that proves the token.
	Peer string
	// Candidates returns the addresses a connected farm is told to dial from now on.
	Candidates func() []string
	// Forward is the SSH session the listener keeps to carry a farm's connection to it.
	// Nil keeps none, for a farm that dials the listener's address.
	Forward *Forward
	// Paths are the listener's files.
	Paths Paths
	// Provision is what the hub's runs need on a farm, which every farm that connects is told.
	Provision Provision
	// Languages is the language table whose farm blocks say how each toolchain distribution the listener sends travels.
	Languages langtable.Table
	// Binaries is the directory that keeps the farm server binaries a pairing of the hub named.
	// Each is kept under its SHA-256 in hex.
	// The bootstrap request is answered from it; empty answers none.
	Binaries string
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
	// PeerWorktree returns the root of the worktree of the strand whose pane holds the process pid.
	// It places the process by records no tented session can write.
	// An error says why the process places nowhere.
	// Nil places no process, so every tented gate call is refused.
	PeerWorktree func(pid int) (string, error)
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
// A bind of the address that fails is written to the state record and returned, with the way forward.
// A socket that cannot be listened on is written to the state record, and farms are served without it.
// Once bound it keeps opts.Forward's session, when set, until it returns, and it drains once it gives that session up.
// It returns only once no release install is under way.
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

	record := State{
		PID: os.Getpid(), Address: opts.Addr, TokenSHA256: TokenDigest(opts.Token), Started: time.Now().UTC(), Farms: []Farm{},
		Provisioned:  append([]farmwire.Toolchain{opts.Provision.Toolchain}, opts.Provision.extraToolchains()...),
		BinarySHA256: opts.BinarySHA256, Peer: opts.Peer,
	}
	if opts.Forward != nil {
		record.Forward = &ForwardState{Destination: opts.Forward.Destination}
	}
	listener, err := net.Listen("tcp", opts.Addr)
	if err != nil {
		cause := fmt.Errorf("farmlisten: cannot listen on %s: %w; way forward: run `lym gate farm pair`, "+
			"which picks a free port when the one in %s is held",
			opts.Addr, err, configengine.KeyName(gaterun.ConfigModule, gateslot.FarmListenKey))
		record.BindCause = cause.Error()
		return errors.Join(cause, writeState(opts.Paths, record))
	}
	defer listener.Close()
	// The socket is listened on before the state is written, so a call that reads the state finds it.
	socket, err := listenSocket(opts.Paths.Socket)
	if err != nil {
		logger.Warn("farmlisten: gate calls cannot reach the listener", "err", err)
		record.SocketCause = err.Error()
	} else {
		defer socket.Close()
	}
	if err := writeState(opts.Paths, record); err != nil {
		return fmt.Errorf("farmlisten: write the state: %w", err)
	}

	farms := newHub(opts, record)
	// Every connection has ended once accept returns, so no further offer is taken while these are waited out.
	defer farms.offers.Wait()
	var serving sync.WaitGroup
	defer serving.Wait()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	if socket != nil {
		serving.Go(func() {
			if err := farms.serveSocket(ctx, socket); err != nil {
				logger.Warn("farmlisten: gate calls are no longer served", "err", err)
			}
		})
	}
	draining := opts.Draining
	if opts.Forward != nil {
		forward := *opts.Forward
		serving.Go(func() {
			if cause := farms.keepForward(ctx, forward); cause != "" {
				farms.giveUpForward(cause)
			}
		})
		draining = farms.drainingWithForward(draining)
	}
	if draining != nil {
		serving.Go(func() { farms.drainWhen(ctx, draining, stop) })
	}
	return accept(ctx, listener, farms)
}
