// farmsocket.go holds both ends of the farm server's unix socket.
// The machine's peer service hands the server each hub's farm connection on it.

package farmserve

import (
	"bytes"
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

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
)

const (
	// farmSocketMode lets the operator's user connect to a farm user's server, which then checks who connected.
	farmSocketMode = 0o666
	// farmLineBound bounds the line that opens a farm connection, and the line that answers it, in bytes.
	farmLineBound = 32 << 10
	// farmOpeningBound bounds the exchange of those two lines.
	farmOpeningBound = 30 * time.Second
	// farmAcceptRetry is the wait after a connection the server could not accept.
	farmAcceptRetry = time.Second
)

// farmAnswer answers the pairing that opens a farm connection.
type farmAnswer struct {
	// Refusal says why the server does not serve the pairing, empty when it does.
	Refusal string `json:"refusal,omitempty"`
}

// FarmServer reaches the farm server of this machine on its unix socket.
type FarmServer struct {
	// StatusDirs are the directories a server may keep its socket in, one per serving mode.
	StatusDirs []string
}

// ConnectFarm connects to the server that runs and has it serve pairing's hub over the connection.
func (f FarmServer) ConnectFarm(ctx context.Context, pairing farmwire.Pairing) (net.Conn, error) {
	conn, err := f.dial(ctx)
	if err != nil {
		return nil, err
	}
	if err := openFarm(ctx, conn, pairing); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

// dial connects to the socket of the server that runs.
func (f FarmServer) dial(ctx context.Context) (net.Conn, error) {
	var dialer net.Dialer
	var refused error
	for _, dir := range f.StatusDirs {
		conn, err := dialer.DialContext(ctx, "unix", farmSocketPath(dir))
		if err == nil {
			return conn, nil
		}
		refused = errors.Join(refused, err)
	}
	return nil, fmt.Errorf("farmserve: no farm server answers on this machine: %w", refused)
}

// openFarm sends pairing over conn and returns an error unless the server answers that it serves it.
func openFarm(ctx context.Context, conn net.Conn, pairing farmwire.Pairing) error {
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()
	if err := exchangeOpening(conn, pairing); err != nil {
		return fmt.Errorf("farmserve: open the hub's farm connection: %w", err)
	}
	if !stop() {
		return fmt.Errorf("farmserve: open the farm connection: %w", context.Cause(ctx))
	}
	return conn.SetDeadline(time.Time{})
}

// exchangeOpening sends the server opening as the line that opens conn, and returns an error unless it is accepted.
// It leaves the deadline of the exchange on conn.
func exchangeOpening(conn net.Conn, opening any) error {
	if err := conn.SetDeadline(time.Now().Add(farmOpeningBound)); err != nil {
		return fmt.Errorf("bound the opening: %w", err)
	}
	if err := json.NewEncoder(conn).Encode(opening); err != nil {
		return fmt.Errorf("send the farm server the opening line: %w", err)
	}
	line, err := readLine(conn)
	if err != nil {
		return fmt.Errorf("read the farm server's answer: %w", err)
	}
	var answer farmAnswer
	if err := json.Unmarshal(line, &answer); err != nil {
		return fmt.Errorf("decode the farm server's answer: %w", err)
	}
	if answer.Refusal != "" {
		return fmt.Errorf("the farm server refused it: %s", answer.Refusal)
	}
	return nil
}

// readLine reads one line of at most farmLineBound bytes from r, without its newline.
// It reads no byte past the newline, since the farm connection's own bytes follow it.
func readLine(r io.Reader) ([]byte, error) {
	var line []byte
	next := make([]byte, 1)
	for {
		if _, err := io.ReadFull(r, next); err != nil {
			return nil, err
		}
		if next[0] == '\n' {
			return line, nil
		}
		if len(line) == farmLineBound {
			return nil, fmt.Errorf("the line passes %d bytes", farmLineBound)
		}
		line = append(line, next[0])
	}
}

// farmSocketPath returns the path of the server's socket in statusDir.
func farmSocketPath(statusDir string) string {
	return filepath.Join(statusDir, netdirs.FarmServerSocketName)
}

// listenFarms listens on the server's socket in the status directory of opts, which it makes where the server may.
// The caller holds the server lock, so a file already at the socket's path is a dead server's and is removed.
func listenFarms(opts Options) (net.Listener, error) {
	readyStatusDir(opts)
	path := farmSocketPath(opts.StatusDir)
	refuse := func(err error) error {
		forward := "run `lym peer start` on this machine and the root step it prints, which makes the directory, " +
			"then start the farm again"
		if opts.OwnUser != nil {
			forward = "make the directory writable for this user, then run `lym machine start`"
		}
		return fmt.Errorf("farmserve: cannot take farm connections on the socket %s: %w; way forward: %s", path, err, forward)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, refuse(err)
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, refuse(err)
	}
	if err := os.Chmod(path, farmSocketMode); err != nil {
		listener.Close()
		return nil, refuse(err)
	}
	return listener, nil
}

// answers reports whether a farm server takes connections on the socket in statusDir.
func answers(ctx context.Context, statusDir string) bool {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", farmSocketPath(statusDir))
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// acceptFarms serves each farm connection listener accepts until the server ends.
// It blocks on accept with no timed wake, but for a wait after a connection it could not accept.
func (s *server) acceptFarms(listener net.Listener) {
	stop := context.AfterFunc(s.ctx, func() { listener.Close() })
	defer stop()
	for {
		conn, err := listener.Accept()
		switch {
		case s.ctx.Err() != nil:
			if err == nil {
				_ = conn.Close()
			}
			return
		case err != nil:
			netlog.Warn("farmserve: a farm connection was not accepted", "err", err)
			select {
			case <-s.ctx.Done():
				return
			case <-s.opts.After(farmAcceptRetry):
			}
		default:
			s.loops.Go(func() { s.takeFarm(conn) })
		}
	}
}

// takeFarm reads the pairing conn opens with, answers it and serves conn as its hub's farm connection until it ends.
// A connection that opens with a hold holds the server's grants until it ends instead.
// It closes a connection of any user but the one the machine's peer service runs as, unanswered.
func (s *server) takeFarm(conn net.Conn) {
	stop := context.AfterFunc(s.ctx, func() { conn.Close() })
	defer stop()
	if err := s.checkConnector(conn); err != nil {
		netlog.Debug("farmserve: closed a farm connection", "err", err)
		_ = conn.Close()
		return
	}
	line, err := readOpening(conn)
	if err == nil && asksHold(line) {
		s.holdGrants(conn)
		return
	}
	var pairing farmwire.Pairing
	if err == nil {
		pairing, err = s.servablePairing(line)
	}
	answer := farmAnswer{}
	if err != nil {
		answer.Refusal = err.Error()
		netlog.Warn("farmserve: refused a farm connection", "err", err)
	}
	sent := json.NewEncoder(conn).Encode(answer)
	if err != nil || sent != nil || conn.SetDeadline(time.Time{}) != nil {
		_ = conn.Close()
		return
	}
	s.hubOf(pairing).take(s.ctx, conn, pairing)
}

// checkConnector returns an error unless the user that connected conn owns the machine's peer policy.
// The operator's user writes that policy, and the peer service runs as that user.
func (s *server) checkConnector(conn net.Conn) error {
	owner, err := ownerOf(s.opts.PolicyFile)
	if errors.Is(err, fs.ErrNotExist) {
		owner, err = ownerOf(filepath.Dir(s.opts.PolicyFile))
	}
	if err != nil {
		return fmt.Errorf("farmserve: find the user the peer service runs as: %w", err)
	}
	connector, err := connectorOf(conn)
	if err != nil {
		return err
	}
	if connector != owner {
		return fmt.Errorf("farmserve: user %d connected, and the peer service runs as user %d", connector, owner)
	}
	return nil
}

// readOpening reads the line conn opens with, within farmOpeningBound.
func readOpening(conn net.Conn) ([]byte, error) {
	if err := conn.SetDeadline(time.Now().Add(farmOpeningBound)); err != nil {
		return nil, err
	}
	line, err := readLine(conn)
	if err != nil {
		return nil, fmt.Errorf("farmserve: read the line a farm connection opens with: %w", err)
	}
	return line, nil
}

// servablePairing decodes the pairing line holds, and refuses one the server cannot serve.
func (s *server) servablePairing(line []byte) (farmwire.Pairing, error) {
	pairing, err := farmwire.DecodePairing(bytes.NewReader(line))
	if err != nil {
		return farmwire.Pairing{}, err
	}
	return pairing, checkServable(pairing, s.opts.HandshakeVersion)
}

// checkServable returns an error naming the field of pairing that a server of handshake version cannot serve.
func checkServable(pairing farmwire.Pairing, version int) error {
	if pairing.HandshakeVersion != version {
		return fmt.Errorf("farmserve: pairing field handshake_version is %d, and this farm server speaks %d; "+
			"way forward: install one build's lym on both machines", pairing.HandshakeVersion, version)
	}
	// The hub and peer names become directory names, so they must not reach outside the peers directory.
	if !isPlainName(pairing.Hub) {
		return fmt.Errorf("farmserve: pairing field hub %q is not a plain name", pairing.Hub)
	}
	if !isPlainName(pairing.Peer) {
		return fmt.Errorf("farmserve: pairing field peer %q is not a plain name", pairing.Peer)
	}
	if pairing.Origin == "" {
		return errors.New("farmserve: pairing field origin is empty")
	}
	return nil
}

// isPlainName reports whether name is one path element that names no directory but itself.
func isPlainName(name string) bool {
	return name == filepath.Base(name) && name != ".." && name != "."
}
