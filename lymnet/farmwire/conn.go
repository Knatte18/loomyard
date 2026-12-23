// conn.go holds the token handshake of a connection and the sequenced frames of one, under a MAC or sealed.

package farmwire

import (
	"context"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// MaxFrameBytes caps the body of a frame.
const MaxFrameBytes = 64 << 10

// MaxPackBytes bounds the pack one run may send ahead of its files, which the farm reads whole into memory.
const MaxPackBytes = 1 << 30

// headerBytes is the length of a frame header: type, run id, sequence number and body length.
const headerBytes = 1 + 4 + 8 + 4

// Frame is one message of a connection.
type Frame struct {
	Type FrameType
	// RunID names the run a run frame belongs to; other frames leave it 0.
	RunID uint32
	Body  []byte
}

// ErrProof says the peer did not prove that it holds the token or the private key it claims.
var ErrProof = errors.New("farmwire: the peer's proof does not verify")

// ErrBadMAC says a frame was not the next one the peer sent: its MAC, its seal or its sequence number is wrong.
var ErrBadMAC = errors.New("farmwire: a frame's MAC or sequence number does not verify")

// Conn is an authenticated connection that carries frames.
// Send and Close are safe for concurrent use; Receive is for one goroutine at a time.
type Conn struct {
	conn   net.Conn
	timing Timing

	// sealer and opener encrypt the frames each way; both are nil on a connection whose frames carry a MAC instead.
	sealer, opener          cipher.AEAD
	sendKey, receiveKey     []byte
	sendLabel, receiveLabel string

	sending      sync.Mutex
	sendSequence uint64
	// sent is set when a frame other than a heartbeat was sent in the current heartbeat period.
	sent            atomic.Bool
	receiveSequence uint64

	closing  sync.Once
	closeErr error
	done     chan struct{}
}

// Handshake proves to the peer on conn that this end, playing role, holds token, and checks the peer's proof of it.
// It draws this end's challenge from random.
// On any failure it closes conn.
// It returns ErrProof for a proof that does not verify and ctx's error when ctx ends.
// For a peer that stays silent it returns an error wrapping os.ErrDeadlineExceeded.
// The returned connection sends heartbeats until it is closed.
func Handshake(ctx context.Context, conn net.Conn, role Role, token []byte, random io.Reader, timing Timing) (*Conn, error) {
	own, err := NewChallenge(random)
	if err != nil {
		conn.Close()
		return nil, err
	}
	peer := make([]byte, ChallengeBytes)
	if err := exchange(ctx, conn, timing, own, peer); err != nil {
		return nil, err
	}

	peerRole, farmChallenge, callerChallenge := RoleCaller, own, peer
	if role == RoleCaller {
		peerRole, farmChallenge, callerChallenge = RoleFarm, peer, own
	}
	peerProof := make([]byte, sha256.Size)
	if err := exchange(ctx, conn, timing, Proof(token, role, farmChallenge, callerChallenge), peerProof); err != nil {
		return nil, err
	}
	if !hmac.Equal(peerProof, Proof(token, peerRole, farmChallenge, callerChallenge)) {
		conn.Close()
		return nil, ErrProof
	}

	c := &Conn{conn: conn, timing: timing, done: make(chan struct{})}
	farmToCaller, callerToFarm := SessionKeys(token, farmChallenge, callerChallenge)
	c.sendKey, c.sendLabel, c.receiveKey, c.receiveLabel = farmToCaller, farmToCallerLabel, callerToFarm, callerToFarmLabel
	if role == RoleCaller {
		c.sendKey, c.sendLabel, c.receiveKey, c.receiveLabel = callerToFarm, callerToFarmLabel, farmToCaller, farmToCallerLabel
	}
	go c.heartbeats()
	return c, nil
}

// exchange writes send to conn while it reads len(receive) bytes into receive, and closes conn on any failure.
// The two run side by side, so two ends that both write first never block each other.
func exchange(ctx context.Context, conn net.Conn, timing Timing, send, receive []byte) error {
	results := make(chan error, 2)
	go func() {
		_, err := conn.Write(send)
		results <- err
	}()
	go func() {
		_, err := io.ReadFull(conn, receive)
		results <- err
	}()
	expired := timing.After(timing.Silence)
	var failure error
	for pending := 2; pending > 0; {
		select {
		case err := <-results:
			pending--
			if err != nil && failure == nil {
				failure = fmt.Errorf("farmwire: handshake: %w", err)
				conn.Close()
			}
		case <-expired:
			expired = nil
			if failure == nil {
				failure = fmt.Errorf("farmwire: the peer sent no handshake bytes within %s: %w", timing.Silence, os.ErrDeadlineExceeded)
				conn.Close()
			}
		case <-ctx.Done():
			if failure == nil {
				failure = ctx.Err()
				conn.Close()
			}
			// Closing conn ends both goroutines, and a done context would be selected again at once.
			for ; pending > 0; pending-- {
				<-results
			}
		}
	}
	return failure
}

// Send writes frame to the peer.
// It refuses a body over MaxFrameBytes and closes the connection when the write fails.
func (c *Conn) Send(frame Frame) error {
	if len(frame.Body) > MaxFrameBytes {
		return fmt.Errorf("farmwire: a frame body of %d bytes passes the cap of %d bytes", len(frame.Body), MaxFrameBytes)
	}
	c.sent.Store(true)
	return c.write(frame)
}

// write seals frame under the next sequence number and writes it in one call.
func (c *Conn) write(frame Frame) error {
	c.sending.Lock()
	defer c.sending.Unlock()

	wire := make([]byte, headerBytes, headerBytes+len(frame.Body)+sha256.Size)
	wire[0] = byte(frame.Type)
	binary.BigEndian.PutUint32(wire[1:], frame.RunID)
	binary.BigEndian.PutUint64(wire[5:], c.sendSequence)
	binary.BigEndian.PutUint32(wire[13:], uint32(len(frame.Body)))
	if c.sealer != nil {
		wire = c.sealer.Seal(wire, frameNonce(c.sendSequence), frame.Body, wire[:headerBytes])
	} else {
		wire = append(wire, frame.Body...)
		wire = append(wire, frameMAC(c.sendKey, c.sendLabel, c.sendSequence, frame)...)
	}
	c.sendSequence++
	if _, err := c.conn.Write(wire); err != nil {
		c.Close()
		return fmt.Errorf("farmwire: send a frame: %w", err)
	}
	return nil
}

// Receive returns the peer's next frame that is no heartbeat.
// Every failure closes the connection:
// ErrBadMAC for a frame that does not verify, an error wrapping os.ErrDeadlineExceeded for a silent peer,
// and an error for a body announced over MaxFrameBytes or a broken connection.
func (c *Conn) Receive() (Frame, error) {
	for {
		var frame Frame
		err := c.readWithinSilence(func() error {
			var err error
			frame, err = c.read()
			return err
		})
		if err != nil {
			c.Close()
			return Frame{}, err
		}
		if frame.Type != FrameHeartbeat {
			return frame, nil
		}
	}
}

// read reads and verifies one frame.
func (c *Conn) read() (Frame, error) {
	header := make([]byte, headerBytes)
	if _, err := io.ReadFull(c.conn, header); err != nil {
		return Frame{}, fmt.Errorf("farmwire: receive a frame header: %w", err)
	}
	length := binary.BigEndian.Uint32(header[13:])
	if length > MaxFrameBytes {
		return Frame{}, fmt.Errorf("farmwire: the peer announced a frame body of %d bytes, over the cap of %d bytes", length, MaxFrameBytes)
	}
	trailer := sha256.Size
	if c.opener != nil {
		trailer = c.opener.Overhead()
	}
	rest := make([]byte, int(length)+trailer)
	if _, err := io.ReadFull(c.conn, rest); err != nil {
		return Frame{}, fmt.Errorf("farmwire: receive a frame body: %w", err)
	}
	frame := Frame{Type: FrameType(header[0]), RunID: binary.BigEndian.Uint32(header[1:])}
	sequence := binary.BigEndian.Uint64(header[5:])
	if c.opener != nil {
		body, err := c.opener.Open(rest[:0], frameNonce(sequence), rest, header)
		if err != nil {
			return Frame{}, ErrBadMAC
		}
		frame.Body = body
	} else {
		frame.Body = rest[:length]
		if !hmac.Equal(rest[length:], frameMAC(c.receiveKey, c.receiveLabel, sequence, frame)) {
			return Frame{}, ErrBadMAC
		}
	}
	if sequence != c.receiveSequence {
		return Frame{}, ErrBadMAC
	}
	c.receiveSequence++
	return frame, nil
}

// frameNonce returns the nonce of the sealed frame numbered sequence; each direction has a key of its own.
func frameNonce(sequence uint64) []byte {
	nonce := make([]byte, 12)
	binary.BigEndian.PutUint64(nonce[4:], sequence)
	return nonce
}

// SetSilence sets how long a read may go without a whole frame before the connection ends.
// It takes effect from the next Receive, and the goroutine that calls Receive must be the one that calls it.
func (c *Conn) SetSilence(silence time.Duration) {
	c.timing.Silence = silence
}

// Close ends the connection and stops its heartbeats.
func (c *Conn) Close() error {
	c.closing.Do(func() {
		close(c.done)
		c.closeErr = c.conn.Close()
	})
	return c.closeErr
}

// frameMAC returns the MAC of frame sent in the direction label as number sequence, under that direction's key.
func frameMAC(key []byte, label string, sequence uint64, frame Frame) []byte {
	var numbers [13]byte
	binary.BigEndian.PutUint64(numbers[0:], sequence)
	binary.BigEndian.PutUint32(numbers[8:], frame.RunID)
	numbers[12] = byte(frame.Type)
	return sum(key, []byte(label), numbers[:], frame.Body)
}
