// sshlink.go carries a link over the operator's SSH login:
// the socket on which a peer that logs in is served, and the sessions this machine opens to the peers it logs in to.

package peerservice

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/spawn"
)

// sshReap bounds the wait for an ssh session whose input is closed to end.
// It also bounds the wait for what an ended session leaves holding its output.
const sshReap = 5 * time.Second

// LinkSocketPath returns the path of the unix socket on which the peer service serves a peer that logged in over SSH.
func LinkSocketPath(dirs peerengine.Dirs) string {
	return filepath.Join(dirs.State, netdirs.PeersDirName, netdirs.PeerLinkSocketName)
}

// listenSocket listens on the link socket while the loop holds no listener on it.
// Only the operator's user reaches the socket.
func (l *loop) listenSocket() {
	if l.socket != nil {
		return
	}
	d := l.discovery
	listener, err := listenUnix(LinkSocketPath(d.Dirs))
	if err != nil {
		d.warnOnce("socket", "peerservice: discovery does not serve a peer that logs in over SSH; it tries again at the next read", err)
		return
	}
	d.clearWarning("socket")
	l.socket = listener
	l.work.Add(1)
	go l.acceptSocket(listener)
}

// listenUnix listens on the unix socket at path, in place of one an ended process left, in a directory of mode 0700.
func listenUnix(path string) (net.Listener, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return net.Listen("unix", path)
}

// acceptSocket answers the sessions that arrive on the link socket until it closes.
func (l *loop) acceptSocket(listener net.Listener) {
	defer l.work.Done()
	l.acceptEach(listener, func(conn net.Conn) {
		l.answer(conn, func(err error) {
			d := l.discovery
			if err != nil {
				d.warnOnce("exchange over SSH", "peerservice: a session over SSH opened no link", err)
				return
			}
			d.clearWarning("exchange over SSH")
		}, connectionRoute{ssh: true})
	})
}

// dialSSHPeers starts a round of sessions to the peers with an SSH destination that no link of its own is open to.
// While a round runs, a call with again set asks that round to run once more, and any other call starts nothing.
func (l *loop) dialSSHPeers(again bool) {
	waiting := l.sshPeersWaiting()
	if len(waiting) == 0 {
		return
	}
	l.dialMu.Lock()
	defer l.dialMu.Unlock()
	if l.sshDialling {
		l.sshRedial = l.sshRedial || again
		return
	}
	l.sshDialling = true
	l.work.Add(1)
	go l.runSSHRounds(waiting)
}

// sshPeersWaiting returns the peers of the record that have an SSH destination and no direct link.
func (l *loop) sshPeersWaiting() []peerengine.Peer {
	d := l.discovery
	record, err := peerengine.ReadRecord(d.Dirs)
	if err != nil {
		d.warnOnce("record", "peerservice: the peer record is not read", err)
		return nil
	}
	var waiting []peerengine.Peer
	for _, peer := range record.Peers {
		if peer.SSHLink.Destination != "" && !d.linkedDirectly(peer.Name) {
			waiting = append(waiting, peer)
		}
	}
	return waiting
}

// runSSHRounds opens a session to each of waiting, and runs one more round for as long as one is asked for.
func (l *loop) runSSHRounds(waiting []peerengine.Peer) {
	defer l.work.Done()
	for {
		for _, peer := range waiting {
			if l.ctx.Err() != nil {
				break
			}
			l.dialSSHPeer(peer)
		}
		l.dialMu.Lock()
		if !l.sshRedial || l.ctx.Err() != nil {
			l.sshDialling, l.sshRedial = false, false
			l.dialMu.Unlock()
			return
		}
		l.sshRedial = false
		l.dialMu.Unlock()
		waiting = l.sshPeersWaiting()
	}
}

// dialSSHPeer opens a session to peer and its link, and records a refused login or host key as the meeting's cause.
// A peer whose host key is recorded may be tried at several destinations.
// The one that links replaces a recorded address of a local network, and never a host name or a public address.
func (l *loop) dialSSHPeer(peer peerengine.Peer) {
	d := l.discovery
	key := "ssh " + peer.Name
	refused := false
	for _, login := range d.loginsTo(peer) {
		if l.ctx.Err() != nil {
			return
		}
		conn, err := d.dialSSHFunc()(l.ctx, d.Dirs, login)
		if err != nil {
			d.warnOnce(key, "peerservice: no SSH session to a peer starts", err)
			continue
		}
		err = d.exchange(l.ctx, conn, connectionRoute{ssh: true, peer: peer.Name})
		if err == nil {
			d.clearWarning(key)
			if login.SSHLink != peer.SSHLink && AtLocalAddress(peer.SSHLink.Destination) {
				err := peerengine.RecordSSHDestination(d.Dirs, peer.Name, peer.PublicKey, login.SSHLink.Destination)
				if err != nil {
					d.warnOnce("record", "peerservice: the new address of a peer is not recorded", err)
				}
			}
			return
		}
		// The close waits for the session's end, after which its refusal is known.
		_ = conn.Close()
		d.warnOnce(key, "peerservice: an SSH session to a peer opened no link", err)
		if session, ok := conn.(interface{ refused() (login, hostKey bool) }); ok {
			loginRefused, hostKeyRefused := session.refused()
			// An address of a local network may be another machine's by now, whose host key says nothing of the peer.
			movable := peer.SSHLink.HostKey != "" && AtLocalAddress(login.SSHLink.Destination)
			refused = refused || loginRefused || hostKeyRefused && !movable
		}
	}
	if refused {
		if err := d.recordRefusal(peer.Name, peer.PublicKey, CauseSSHRefused); err != nil {
			d.warnOnce("record", "peerservice: a refused SSH login is not recorded", err)
		}
	}
}

// sshConn is the connection that the standard streams of one ssh session make.
type sshConn struct {
	command     *exec.Cmd
	destination string
	// in takes what the session sends, and out gives what it receives.
	in, out *os.File
	// diagnostics holds what ssh wrote to its standard error; it is complete once the session has ended.
	diagnostics bytes.Buffer
	closing     sync.Once
}

// dialSSH logs in to peer's destination with this machine's key for it and returns the session as a connection.
// The login asks for nothing.
// The login takes the host key the operator confirmed for the peer and no other.
func dialSSH(ctx context.Context, dirs peerengine.Dirs, peer peerengine.Peer) (net.Conn, error) {
	options := []string{
		"IdentitiesOnly=yes", "BatchMode=yes", "ConnectTimeout=" + strconv.Itoa(peerengine.SSHConnectSeconds),
		"StrictHostKeyChecking=yes", `UserKnownHostsFile="` + dirs.HostKeyPath(peer.Name) + `"`,
		"GlobalKnownHostsFile=/dev/null", "ControlPath=none",
		"ServerAliveInterval=" + strconv.Itoa(peerengine.SSHAliveSeconds),
		"ServerAliveCountMax=" + strconv.Itoa(peerengine.SSHAliveCount),
	}
	if peer.SSHLink.HostKey != "" {
		// The recorded ed25519 key is the one kind of key the known-hosts file holds.
		options = append(options, "HostKeyAlgorithms="+ssh.KeyAlgoED25519)
	}
	args := []string{"-i", dirs.KeyPath(peer.Name)}
	for _, option := range options {
		args = append(args, "-o", option)
	}
	args = append(args, "--", peer.SSHLink.Destination, peerengine.LinkPeer)

	session := &sshConn{command: spawn.Command(ctx, "ssh", args...), destination: peer.SSHLink.Destination}
	stdin, in, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("open the input of the ssh session: %w", err)
	}
	defer stdin.Close()
	out, stdout, err := os.Pipe()
	if err != nil {
		_ = in.Close()
		return nil, fmt.Errorf("open the output of the ssh session: %w", err)
	}
	defer stdout.Close()
	session.in, session.out = in, out
	session.command.Stdin, session.command.Stdout, session.command.Stderr = stdin, stdout, &session.diagnostics
	session.command.WaitDelay = sshReap
	if err := spawn.Start(session.command, "the ssh session to a peer"); err != nil {
		_, _ = in.Close(), out.Close()
		return nil, fmt.Errorf("start ssh to %s: %w", peer.SSHLink.Destination, err)
	}
	return session, nil
}

// Read implements net.Conn.
func (c *sshConn) Read(p []byte) (int, error) { return c.out.Read(p) }

// Write implements net.Conn.
func (c *sshConn) Write(p []byte) (int, error) { return c.in.Write(p) }

// Close implements net.Conn.
// It returns once the session has ended, and ends a session that does not end by itself.
func (c *sshConn) Close() error {
	c.closing.Do(func() {
		_ = c.in.Close()
		ended := make(chan struct{})
		go func() {
			defer close(ended)
			// The session ended by itself or by the kill, so its status says nothing.
			_ = c.command.Wait()
		}()
		// ssh forwards what was written before it sees its input end, so a kill at once could lose it.
		select {
		case <-ended:
		case <-time.After(sshReap):
			_ = c.command.Process.Kill()
			<-ended
		}
		_ = c.out.Close()
	})
	return nil
}

// refused reports whether the closed session's login was turned down, and whether the host key was.
func (c *sshConn) refused() (login, hostKey bool) {
	said := c.diagnostics.String()
	return strings.Contains(said, "Permission denied"),
		strings.Contains(said, "Host key verification failed") || strings.Contains(said, "REMOTE HOST IDENTIFICATION HAS CHANGED")
}

// LocalAddr implements net.Conn.
func (c *sshConn) LocalAddr() net.Addr { return &net.UnixAddr{Net: "ssh"} }

// RemoteAddr implements net.Conn.
func (c *sshConn) RemoteAddr() net.Addr { return &net.UnixAddr{Name: c.destination, Net: "ssh"} }

// SetDeadline implements net.Conn.
func (c *sshConn) SetDeadline(t time.Time) error {
	return errors.Join(c.SetReadDeadline(t), c.SetWriteDeadline(t))
}

// SetReadDeadline implements net.Conn.
func (c *sshConn) SetReadDeadline(t time.Time) error { return c.out.SetReadDeadline(t) }

// SetWriteDeadline implements net.Conn.
func (c *sshConn) SetWriteDeadline(t time.Time) error { return c.in.SetWriteDeadline(t) }
