// bootstrap.go tells a bootstrap request from a farm's handshake on the listener's address.
// It answers the request with the farm server binary the request names.

package farmlisten

import (
	"bytes"
	"crypto/sha256"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/logger"
)

// bootstrapBound bounds the whole answer to one bootstrap request, the binary's bytes included.
const bootstrapBound = 5 * time.Minute

// bootstrapDigestLine is the length of what follows a bootstrap request's opening: a SHA-256 in hex and a newline.
const bootstrapDigestLine = 2*sha256.Size + 1

// replayedConn is a connection whose reads first return bytes already read from it.
type replayedConn struct {
	net.Conn
	reader io.Reader
}

// Read implements io.Reader by reading the replayed bytes before the connection's own.
func (c *replayedConn) Read(p []byte) (int, error) { return c.reader.Read(p) }

// route reads the opening of raw within the silence bound and reports whether it opens a bootstrap request.
// For a request it returns raw, past its opening.
// Otherwise it returns a connection that yields the opening again, for the handshake.
// The handshake's challenge is random, so it opens as a bootstrap request with no practical chance.
func (h *hub) route(raw net.Conn) (net.Conn, bool, error) {
	opening := make([]byte, len(farmwire.BootstrapRequest))
	if err := raw.SetReadDeadline(time.Now().Add(h.opts.Timing.Silence)); err != nil {
		return nil, false, err
	}
	if _, err := io.ReadFull(raw, opening); err != nil {
		return nil, false, err
	}
	if string(opening) == farmwire.BootstrapRequest {
		return raw, true, nil
	}
	if err := raw.SetReadDeadline(time.Time{}); err != nil {
		return nil, false, err
	}
	return &replayedConn{Conn: raw, reader: io.MultiReader(bytes.NewReader(opening), raw)}, false, nil
}

// serveBootstrap answers the bootstrap request on conn, past its opening, and closes conn.
// It writes the kept farm server binary of the digest the request names.
// A start script of an earlier build fetches the server that way.
// A digest it keeps no binary of, or a request not whole within the silence bound, gets no answer.
func (h *hub) serveBootstrap(conn net.Conn) {
	defer conn.Close()
	remote := conn.RemoteAddr().String()
	line := make([]byte, bootstrapDigestLine)
	if _, err := io.ReadFull(conn, line); err != nil {
		logger.Debug("farmlisten: a bootstrap request was not whole", "remote", remote, "err", err)
		return
	}
	digest := string(line[:len(line)-1])
	if line[len(line)-1] != '\n' || !farmwire.IsHex256(digest) || h.opts.Binaries == "" {
		logger.Warn("farmlisten: a bootstrap request names no farm server binary the hub keeps", "remote", remote)
		return
	}
	binary, err := os.Open(filepath.Join(h.opts.Binaries, digest))
	if err != nil {
		logger.Warn("farmlisten: a bootstrap request names no farm server binary the hub keeps",
			"remote", remote, "sha256", digest, "err", err)
		return
	}
	defer binary.Close()
	if err := conn.SetDeadline(time.Now().Add(bootstrapBound)); err != nil {
		return
	}
	written, err := io.Copy(conn, binary)
	logger.Info("farmlisten: answered a bootstrap request", "remote", remote, "sha256", digest, "bytes", written, "err", err)
}
