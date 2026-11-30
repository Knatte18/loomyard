// dial.go holds the loop that keeps one connection to a pairing's caller.

package farmserve

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/logger"
)

// redialFloor separates the start of a lost connection's dial from the redial after it,
// so a connection that ends right after its handshake never spins the loop.
const redialFloor = time.Second

// dialer is the state of one pairing's dial loop.
type dialer struct {
	opts    Options
	pairing farmwire.Pairing
	token   []byte
	// proofWarned is set once a failed proof was warned about, until a handshake completes.
	proofWarned bool
}

// dialLoop holds a connection to the pairing's caller until ctx ends.
// While no candidate completes the handshake it waits from the backoff's first value, doubling to its maximum.
// It spawns nothing.
func dialLoop(ctx context.Context, opts Options, pairing farmwire.Pairing) {
	// The pairing parser has checked that the token is hex.
	token, err := hex.DecodeString(pairing.Token)
	if err != nil {
		panic(err)
	}
	d := &dialer{opts: opts, pairing: pairing, token: token}
	backoff := opts.Backoff.First
	for ctx.Err() == nil {
		conn, dialled := d.pass(ctx)
		if conn == nil {
			if ctx.Err() != nil || !d.wait(ctx, backoff) {
				return
			}
			backoff = min(2*backoff, opts.Backoff.Max)
			continue
		}
		backoff = opts.Backoff.First
		d.serve(ctx, conn)
		if ctx.Err() != nil {
			return
		}
		if rest := redialFloor - opts.Now().Sub(dialled); rest > 0 && !d.wait(ctx, rest) {
			return
		}
	}
}

// wait waits out duration and reports false when ctx ended first.
func (d *dialer) wait(ctx context.Context, duration time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-d.opts.After(duration):
		return true
	}
}

// pass dials the candidates in order and returns the first connection that completes the handshake.
// It also returns the time that connection's dial started.
// It returns a nil connection when no candidate completes the handshake.
func (d *dialer) pass(ctx context.Context) (*farmwire.Conn, time.Time) {
	for _, address := range d.pairing.Candidates {
		if ctx.Err() != nil {
			break
		}
		started := d.opts.Now()
		raw, err := d.opts.Dial(ctx, "tcp", address)
		if err != nil {
			logger.Debug("farmserve: a candidate refused the dial", "hub", d.pairing.Hub, "address", address, "err", err)
			continue
		}
		conn, err := farmwire.Handshake(ctx, raw, farmwire.RoleFarm, d.token, rand.Reader, d.opts.Timing)
		if err != nil {
			d.logFailedHandshake(address, err)
			continue
		}
		d.proofWarned = false
		logger.Info("farmserve: connected", "hub", d.pairing.Hub, "address", address)
		return conn, started
	}
	return nil, time.Time{}
}

// logFailedHandshake logs a handshake that failed, warning once per episode about a proof that does not verify.
func (d *dialer) logFailedHandshake(address string, err error) {
	if errors.Is(err, farmwire.ErrProof) && !d.proofWarned {
		d.proofWarned = true
		logger.Warn("farmserve: a candidate does not hold the pairing's token", "hub", d.pairing.Hub, "address", address, "err", err)
		return
	}
	logger.Debug("farmserve: a handshake failed", "hub", d.pairing.Hub, "address", address, "err", err)
}

// serve says Hello over conn and reads it until it ends or ctx does.
func (d *dialer) serve(ctx context.Context, conn *farmwire.Conn) {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	hello, err := json.Marshal(farmwire.Hello{
		BuildID: d.opts.BuildID, Protocol: farmwire.ProtocolVersion, Slots: d.opts.Slots, Machine: d.opts.Machine,
	})
	if err != nil {
		panic(err)
	}
	err = conn.Send(farmwire.Frame{Type: farmwire.FrameHello, Body: hello})
	for err == nil {
		var frame farmwire.Frame
		if frame, err = conn.Receive(); err == nil && frame.Type == farmwire.FrameCandidates {
			d.replaceCandidates(frame.Body)
		}
	}
	logger.Info("farmserve: the connection ended", "hub", d.pairing.Hub, "err", err)
}

// replaceCandidates makes the addresses of a candidates message the pairing's own, in memory and on disk.
func (d *dialer) replaceCandidates(body []byte) {
	var message farmwire.Candidates
	if err := json.Unmarshal(body, &message); err != nil || len(message.Addresses) == 0 {
		logger.Warn("farmserve: ignored a candidate list that names no address", "hub", d.pairing.Hub, "err", err)
		return
	}
	if slices.Equal(message.Addresses, d.pairing.Candidates) {
		return
	}
	d.pairing.Candidates = message.Addresses
	if err := storePairing(d.opts.InstallDir, d.pairing); err != nil {
		logger.Warn("farmserve: the new candidate list is used but not stored", "hub", d.pairing.Hub, "err", err)
	}
}
