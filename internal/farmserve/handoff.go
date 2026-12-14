// handoff.go holds both ends of the handoff socket.
// A start that finds the server lock held hands its pairing to the running server.
// The running server joins the pairing or drains for a server of another handshake version or of more slots.

package farmserve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// handoffAttempts bounds how often a start tries the running server's handoff socket, one handoffRetry apart.
// The running server listens on it only once its start probes pass, which takes seconds.
const (
	handoffAttempts = 60
	handoffRetry    = time.Second
)

// handoffDrainCeiling is the longest wait between the tries of a start whose running server drains.
// The wait starts at handoffRetry and doubles while that server goes on draining.
const handoffDrainCeiling = 8 * time.Second

// handoffBound bounds one handoff's exchange, at either end.
const handoffBound = 30 * time.Second

// handoffSocket returns the handoff socket's path in installDir.
func handoffSocket(installDir string) string {
	return filepath.Join(installDir, lymdirs.FarmHandoffSocketName)
}

// handOff hands pairing to the server that holds the lock at lockPath, over its handoff socket.
// The handoff names the slot count opts says this start named, so a server that offers fewer slots drains for it.
// A start that named none sends none.
// It returns no lock and no error once that server has joined the pairing.
// When that server drains instead, it keeps handing over and waits longer between tries.
// It returns the lock held once the lock is free, so this start serves.
// It returns no lock once the server that then runs joins the pairing, and an error once that server refuses it.
// It returns ErrRunning, naming the holder, when the socket answers none of handoffAttempts tries.
// It takes the lock at once when the holder has ended meanwhile.
func handOff(ctx context.Context, opts Options, pairing farmwire.Pairing, lockPath, pidPath string) (*lock.FileLock, error) {
	handoff := farmwire.Handoff{HandshakeVersion: pairing.HandshakeVersion, Pairing: pairing, Slots: opts.NamedSlots}
	var last error
	wait := handoffRetry
	draining := false
	for attempt := 0; draining || attempt < handoffAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-opts.After(wait):
			}
		}
		held, free, err := lock.TryAcquireWriteLock(lockPath)
		if err != nil {
			return nil, fmt.Errorf("farmserve: lock %s: %w", lockPath, err)
		}
		if free {
			return held, nil
		}
		answer, err := sendHandoff(ctx, handoffSocket(opts.InstallDir), handoff)
		if err != nil {
			last = err
			continue
		}
		holder := describeHolder(lockPath, pidPath)
		switch {
		case answer.Joined:
			fmt.Fprintf(opts.Notices, "lym farm: the farm server already running here, %s, serves the pairing of hub %s from now on\n",
				holder, pairing.Hub)
			return nil, nil
		case answer.Draining:
			if !draining {
				fmt.Fprintf(opts.Notices, "lym farm: the farm server already running here, %s, speaks another handshake version "+
					"or offers fewer slots, so it drains; this server starts once that one has ended its active runs and exited\n", holder)
				draining = true
			} else {
				wait = min(2*wait, handoffDrainCeiling)
			}
		default:
			return nil, fmt.Errorf("farmserve: the farm server already running here, %s, refused the pairing: %s", holder, answer.Refusal)
		}
	}
	return nil, fmt.Errorf("%w; its handoff socket answered no try: %v", runningError(lockPath, pidPath), last)
}

// sendHandoff sends handoff over the socket at path and returns the running server's answer.
func sendHandoff(ctx context.Context, path string, handoff farmwire.Handoff) (farmwire.HandoffAnswer, error) {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", path)
	if err != nil {
		return farmwire.HandoffAnswer{}, err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(handoffBound)); err != nil {
		return farmwire.HandoffAnswer{}, err
	}
	if err := json.NewEncoder(conn).Encode(handoff); err != nil {
		return farmwire.HandoffAnswer{}, fmt.Errorf("farmserve: send the handoff: %w", err)
	}
	var answer farmwire.HandoffAnswer
	if err := json.NewDecoder(conn).Decode(&answer); err != nil {
		return farmwire.HandoffAnswer{}, fmt.Errorf("farmserve: read the answer to the handoff: %w", err)
	}
	return answer, nil
}

// listenHandoff listens on the handoff socket of installDir, which only its owner may connect to.
// The caller holds the server lock, so a file already at the socket's path is a dead server's and is removed.
func listenHandoff(installDir string) (net.Listener, error) {
	path := handoffSocket(installDir)
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		listener.Close()
		return nil, err
	}
	return listener, nil
}

// serveHandoffs takes each handoff listener accepts, one at a time, until the server ends.
// It blocks on accept with no timed wake and spawns nothing.
func (s *server) serveHandoffs(listener net.Listener) {
	defer listener.Close()
	stop := context.AfterFunc(s.ctx, func() { listener.Close() })
	defer stop()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if s.ctx.Err() == nil {
				logger.Warn("farmserve: a later start can no longer hand this server its pairing", "err", err)
			}
			return
		}
		s.takeHandoff(conn)
	}
}

// takeHandoff reads one handoff from conn, acts on it and answers, within handoffBound.
func (s *server) takeHandoff(conn net.Conn) {
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(handoffBound)); err != nil {
		return
	}
	answer := s.answerHandoff(conn)
	if err := json.NewEncoder(conn).Encode(answer); err != nil {
		logger.Warn("farmserve: the answer to a handoff was not sent", "err", err)
	}
}

// answerHandoff reads one handoff from r and acts on it.
// A pairing of this server's handshake version joins the server, which serves it from now on.
// It joins when the handoff names no slot count or no more slots than the server offers.
// So hubs that name different counts never replace each other's server, which keeps the larger count.
// A handoff of another version, or of more slots, makes the server drain.
// The handing start then runs once this server has exited.
func (s *server) answerHandoff(r io.Reader) farmwire.HandoffAnswer {
	handoff, err := farmwire.DecodeHandoff(r)
	if err != nil {
		return farmwire.HandoffAnswer{Refusal: err.Error() + "; way forward: run `lym gate farm pair` on the hub's machine, which hands the farm a fresh pairing over SSH"}
	}
	switch {
	case handoff.HandshakeVersion != s.opts.HandshakeVersion:
		s.drain(fmt.Sprintf("a server of handshake version %d", handoff.HandshakeVersion))
		return farmwire.HandoffAnswer{Draining: true}
	case handoff.Slots > s.opts.Slots:
		s.drain(fmt.Sprintf("a server of %d slots, where this one offers %d", handoff.Slots, s.opts.Slots))
		return farmwire.HandoffAnswer{Draining: true}
	}
	if err := checkServable(handoff.Pairing, s.opts.HandshakeVersion); err != nil {
		return farmwire.HandoffAnswer{Refusal: err.Error()}
	}
	if err := s.join(handoff.Pairing); err != nil {
		return farmwire.HandoffAnswer{Refusal: err.Error()}
	}
	logger.Info("farmserve: joined a handed pairing", "hub", handoff.Pairing.Hub)
	return farmwire.HandoffAnswer{Joined: true}
}

// drain makes the server grant nothing new and end once no run holds slots.
// waiting describes the server that waits to start, for the log.
func (s *server) drain(waiting string) {
	s.mu.Lock()
	if s.draining {
		s.mu.Unlock()
		return
	}
	s.draining = true
	s.mu.Unlock()
	// Outside mu, since the scheduler sends each queued lease its refusal over that caller's connection.
	logger.Info("farmserve: draining for a server that waits to start", "server", waiting)
	idle := s.sched.drain()
	s.loops.Go(func() {
		select {
		case <-idle:
			s.stop()
		case <-s.ctx.Done():
		}
	})
}
