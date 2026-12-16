// link.go holds an own-user server's outbound SSH sessions to the senders it serves.
// It asks each sender for its hubs.
// It holds one session per hub, over which that hub's listener is spoken to as over TCP.

package farmserve

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/farmcore"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/peerengine"
)

const (
	// linkPairingBound bounds the one line of a sender's pairing, in bytes.
	linkPairingBound = 32 << 10
	// linkStderrBound bounds the text of an ssh process's standard error that a failed login keeps, in bytes.
	linkStderrBound = 4 << 10
	// hubsAskBound bounds one ask of a sender for its hubs: the connect and the answer.
	hubsAskBound = 30 * time.Second
	// defaultHubsRecheck is the wait between two asks of one sender for its hubs when the options name none.
	defaultHubsRecheck = time.Minute
	// minHubsRecheck is the shortest wait between two asks of one sender.
	minHubsRecheck = time.Second
	// sshLoginFailedExit is the exit code ssh gives when it reaches no command on the destination.
	sshLoginFailedExit = 255
)

// errHubUnlisted says the sender no longer lists the hub a dial loop holds a session for, which ends that loop.
var errHubUnlisted = errors.New("the sender no longer lists the hub")

// Sender is a peer an own-user server reaches by logging in to it over SSH.
type Sender struct {
	// Name is the peer's machine name.
	Name string
	// Destination is the SSH destination the peer takes logins at, empty when its offer names none.
	Destination string
	// Command returns the ssh command that logs in to the sender's destination and asks for words.
	Command func(ctx context.Context, words ...string) *exec.Cmd
}

// hubsRecheck returns the wait between two asks of one sender for its hubs.
func (s *server) hubsRecheck() time.Duration {
	return max(cmp.Or(s.opts.HubsRecheck, defaultHubsRecheck), minHubsRecheck)
}

// pause waits out duration and reports false when the server ended first.
func (s *server) pause(duration time.Duration) bool {
	select {
	case <-s.ctx.Done():
		return false
	case <-s.opts.After(duration):
		return true
	}
}

// senderNamed reads the senders anew and returns the one called name, and false when there is none.
func (s *server) senderNamed(name string) (Sender, bool, error) {
	senders, err := s.opts.OwnUser.Senders()
	if err != nil {
		return Sender{}, false, err
	}
	at := slices.IndexFunc(senders, func(sender Sender) bool { return sender.Name == name })
	if at < 0 {
		return Sender{}, false, nil
	}
	return senders[at], true, nil
}

// followSenders starts a loop for each sender the machine's record approves, and for each one it approves later.
// It reads the senders anew once per hubs recheck, and runs until the server ends.
func (s *server) followSenders() {
	warned := false
	for {
		senders, err := s.opts.OwnUser.Senders()
		switch {
		case err != nil && !warned:
			warned = true
			logger.Warn("farmserve: the senders to serve are not read", "err", err)
		case err != nil:
			logger.Debug("farmserve: the senders to serve are not read", "err", err)
		default:
			warned = false
		}
		for _, sender := range senders {
			s.followSenderOnce(sender.Name)
		}
		if !s.pause(s.hubsRecheck()) {
			return
		}
	}
}

// followSenderOnce starts the loop of the sender called name unless it runs already.
// A name that is no plain name is dropped, since it becomes a directory and part of a key.
func (s *server) followSenderOnce(name string) {
	if !isPlainName(name) {
		logger.Warn("farmserve: a sender's name is not a plain name, so it is not served", "sender", name)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if _, running := s.followed[name]; running {
		return
	}
	s.followed[name] = struct{}{}
	s.loops.Go(func() {
		s.followSender(name)
		s.mu.Lock()
		delete(s.followed, name)
		s.mu.Unlock()
	})
}

// followSender asks the sender called name for its hubs and starts a dial loop for each one that has none.
// It asks at once and then once per hubs recheck, and waits by the options' backoff after a failed ask.
// It returns once the sender is no longer in the record, or the server ends.
// A cause is warned about once per episode and goes to the debug log while it repeats.
func (s *server) followSender(name string) {
	backoff, warned := s.opts.Backoff.First, false
	for s.ctx.Err() == nil {
		sender, found, err := s.senderNamed(name)
		if err == nil && !found {
			return
		}
		wait := s.hubsRecheck()
		if err == nil {
			err = refusalToLogIn(sender, s.opts.Machine)
		}
		asked := err == nil
		if asked {
			var hubs []string
			if hubs, err = s.askHubs(s.ctx, sender); err == nil {
				s.startHubLoops(sender, hubs)
			}
		}
		switch {
		case err == nil:
			backoff, warned = s.opts.Backoff.First, false
		case asked:
			wait = backoff
			backoff = min(2*backoff, s.opts.Backoff.Max)
			warned = logSenderCause(name, err, warned)
		default:
			warned = logSenderCause(name, err, warned)
		}
		if !s.pause(wait) {
			return
		}
	}
}

// logSenderCause logs why a sender is not served and returns whether the cause has been warned about.
func logSenderCause(name string, cause error, warned bool) bool {
	if warned {
		logger.Debug("farmserve: a sender is still not served", "sender", name, "err", cause)
		return true
	}
	logger.Warn("farmserve: a sender is not served", "sender", name, "err", cause)
	return true
}

// refusalToLogIn returns why no login to sender is made, nil when one is.
// machine is this machine's name, which the way forward names.
func refusalToLogIn(sender Sender, machine string) error {
	if sender.Destination == "" {
		return fmt.Errorf("the offer of sender %s names no SSH destination, so this machine cannot log in to it; "+
			"way forward: run `lym peer offer %s --ssh <destination>` on %s with the destination this machine reaches it at, "+
			"then `lym peer approve %s --offer <token>` here with the --hubs and --slots this machine gives it",
			sender.Name, machine, sender.Name, sender.Name)
	}
	if endpoint, ok := farmcore.ParseDestination(sender.Destination); ok && endpoint.User == lymdirs.FarmUserName {
		return fmt.Errorf("sender %s logs in as the farm user %s, which runs `lym farm entry` and serves no hub of a machine that serves "+
			"as its own user; way forward: send that hub's runs from a machine with no farm user", sender.Name, lymdirs.FarmUserName)
	}
	return nil
}

// startHubLoops starts a dial loop of sender for each hub of hubs that has none.
// A hub whose name is no plain name is dropped, since it becomes a directory and part of a key.
func (s *server) startHubLoops(sender Sender, hubs []string) {
	for _, hub := range hubs {
		if !isPlainName(hub) {
			logger.Warn("farmserve: a sender listed a hub whose name is not a plain name", "sender", sender.Name, "hub", hub)
			continue
		}
		key := sender.Name + "/" + hub
		s.mu.Lock()
		_, running := s.linked[key]
		if running || s.closed {
			s.mu.Unlock()
			continue
		}
		s.linked[key] = struct{}{}
		d := newDialer(s.opts, s.sched, s.root, s.machine, s.updates, farmwire.Pairing{Hub: hub, Peer: sender.Name})
		d.open = func(ctx context.Context) (net.Conn, farmwire.Pairing, error) { return s.openHub(ctx, sender.Name, hub) }
		s.loops.Go(func() {
			d.loop(s.ctx)
			s.mu.Lock()
			delete(s.linked, key)
			s.mu.Unlock()
		})
		s.mu.Unlock()
	}
}

// openHub opens a session to the hub called hub of the sender called name, as of the sender's record now.
// It returns errHubUnlisted once the record no longer approves the sender, or the sender no longer lists the hub.
func (s *server) openHub(ctx context.Context, name, hub string) (net.Conn, farmwire.Pairing, error) {
	sender, found, err := s.senderNamed(name)
	switch {
	case err != nil:
		return nil, farmwire.Pairing{}, err
	case !found:
		return nil, farmwire.Pairing{}, fmt.Errorf("%w, since this machine's record no longer approves %s", errHubUnlisted, name)
	}
	if err := refusalToLogIn(sender, s.opts.Machine); err != nil {
		return nil, farmwire.Pairing{}, err
	}
	hubs, err := s.askHubs(ctx, sender)
	if err != nil {
		return nil, farmwire.Pairing{}, err
	}
	if !slices.Contains(hubs, hub) {
		return nil, farmwire.Pairing{}, fmt.Errorf("%w: %s", errHubUnlisted, hub)
	}
	return s.openLink(ctx, sender, hub)
}

// askHubs asks the sender for the hubs its listeners serve this machine.
// It returns the sender's refusal when the sender gives one, and the cause of a failed login otherwise.
func (s *server) askHubs(ctx context.Context, sender Sender) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, hubsAskBound)
	defer cancel()
	cmd := sender.Command(ctx, peerengine.LinkHubs)
	var answered bytes.Buffer
	printed := &boundedText{bound: linkStderrBound}
	cmd.Stdout, cmd.Stderr = &answered, printed
	logger.Debug("farmserve: asking a sender for its hubs", "sender", sender.Name)
	err := cmd.Run()
	logger.Debug("farmserve: the ask of a sender's hubs ended", "sender", sender.Name, "err", err)

	var answer struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Peer  struct {
			Hubs []string `json:"hubs"`
		} `json:"peer"`
	}
	decoded := json.Unmarshal(bytes.TrimSpace(answered.Bytes()), &answer)
	switch {
	case decoded == nil && answer.OK:
		return answer.Peer.Hubs, nil
	case decoded == nil && answer.Error != "":
		return nil, fmt.Errorf("sender %s refused to list its hubs: %s", sender.Name, answer.Error)
	case err == nil && decoded != nil:
		err = fmt.Errorf("the answer is no hub list: %w", decoded)
	case err == nil:
		err = errors.New("the answer holds no hub list")
	}
	return nil, linkFailure(sender, s.opts.Machine, err, printed.String())
}

// openLink logs in to the sender for hub.
// It returns the connection over which the hub's listener is spoken to, with its pairing.
// It reads the one line of the pairing.
// It then joins the session's input and output to one end of an in-memory pipe, whose deadlines the handshake takes.
// Closing the returned connection ends the ssh process, which the server waits on.
func (s *server) openLink(ctx context.Context, sender Sender, hub string) (net.Conn, farmwire.Pairing, error) {
	session, end := context.WithCancel(ctx)
	cmd := sender.Command(session, peerengine.LinkHub, hub)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		end()
		return nil, farmwire.Pairing{}, fmt.Errorf("farmserve: open the session's input: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		end()
		return nil, farmwire.Pairing{}, fmt.Errorf("farmserve: open the session's output: %w", err)
	}
	printed := &boundedText{bound: linkStderrBound}
	cmd.Stderr = printed
	if err := cmd.Start(); err != nil {
		end()
		return nil, farmwire.Pairing{}, linkFailure(sender, s.opts.Machine, err, "")
	}
	logger.Info("farmserve: logged in to a sender for a hub", "sender", sender.Name, "hub", hub)

	reader := bufio.NewReaderSize(stdout, linkPairingBound)
	pairing, err := readLinkPairing(reader, sender.Name, hub, s.opts.HandshakeVersion)
	if err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			// The session closed its output, so its process has ended or is about to, with the exit code that says why.
			if err = cmd.Wait(); err == nil {
				err = errors.New("the session ended before it gave a pairing")
			}
		} else {
			end()
			_ = cmd.Wait()
		}
		end()
		logger.Info("farmserve: the session to a sender for a hub ended", "sender", sender.Name, "hub", hub, "err", err)
		return nil, farmwire.Pairing{}, linkFailure(sender, s.opts.Machine, err, printed.String())
	}

	inner, outer := net.Pipe()
	var copying sync.WaitGroup
	copying.Go(func() {
		_, _ = io.Copy(inner, reader)
		inner.Close()
	})
	copying.Go(func() {
		_, _ = io.Copy(stdin, inner)
		stdin.Close()
	})
	s.loops.Go(func() {
		// Every read of the output is done before Wait closes it.
		copying.Wait()
		err := cmd.Wait()
		end()
		logger.Info("farmserve: the session to a sender for a hub ended", "sender", sender.Name, "hub", hub, "err", err)
	})
	return linkConn{Conn: outer, end: end}, pairing, nil
}

// linkConn is the connection of a session whose close ends the session's ssh process.
type linkConn struct {
	net.Conn
	end context.CancelFunc
}

// Close implements net.Conn by closing the pipe and ending the ssh process.
func (c linkConn) Close() error {
	err := c.Conn.Close()
	c.end()
	return err
}

// readLinkPairing reads the one line a sender's session opens with and returns the pairing it holds.
// The reader keeps every byte after the line, which the handshake reads next.
// It returns the cause of an error envelope.
// It refuses a pairing that names another peer than peer or another hub than hub.
// A sender could otherwise take another peer's slots, hubs and caches.
// A pairing that a server of handshake version cannot serve is refused as any pairing is.
func readLinkPairing(r *bufio.Reader, peer, hub string, version int) (farmwire.Pairing, error) {
	var line []byte
	for {
		chunk, err := r.ReadSlice('\n')
		line = append(line, chunk...)
		switch {
		case len(line) > linkPairingBound:
			return farmwire.Pairing{}, fmt.Errorf("farmserve: the sender's pairing line passes %d bytes", linkPairingBound)
		case err == nil:
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF):
			return farmwire.Pairing{}, fmt.Errorf("farmserve: the session ended before it gave a pairing: %w", io.ErrUnexpectedEOF)
		default:
			return farmwire.Pairing{}, fmt.Errorf("farmserve: read the sender's pairing: %w", err)
		}
		break
	}
	var envelope struct {
		OK    *bool  `json:"ok"`
		Error string `json:"error"`
	}
	if json.Unmarshal(line, &envelope) == nil && envelope.OK != nil && !*envelope.OK {
		return farmwire.Pairing{}, fmt.Errorf("the sender refused the hub %s: %s", hub, envelope.Error)
	}
	pairing, err := farmwire.DecodePairing(bytes.NewReader(line))
	if err != nil {
		return farmwire.Pairing{}, err
	}
	if pairing.Peer != peer {
		return farmwire.Pairing{}, fmt.Errorf("farmserve: the pairing of sender %s names the peer %q, so it is not taken", peer, pairing.Peer)
	}
	if pairing.Hub != hub {
		return farmwire.Pairing{}, fmt.Errorf("farmserve: sender %s gave the pairing of hub %q when asked for hub %q, so it is not taken",
			peer, pairing.Hub, hub)
	}
	return pairing, checkServable(pairing, version)
}

// linkFailure words a failed login to sender, with the text ssh printed.
// machine is this machine's name, which the way forward names.
func linkFailure(sender Sender, machine string, err error, printed string) error {
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != sshLoginFailedExit {
		return fmt.Errorf("farmserve: the session to sender %s failed: %w%s", sender.Name, err, printedSuffix(printed))
	}
	switch {
	case strings.Contains(printed, "REMOTE HOST IDENTIFICATION HAS CHANGED"):
		return fmt.Errorf("farmserve: the host key of sender %s changed; way forward: check that %s is the machine it was, "+
			"then remove its old line from the operator's known_hosts%s", sender.Name, sender.Destination, printedSuffix(printed))
	case strings.Contains(printed, "Permission denied"):
		return fmt.Errorf("farmserve: sender %s refuses this machine's key, as one whose entry names another mode of this machine or none does; "+
			"way forward: run `lym peer offer %s` here and `lym peer approve %s --offer <token>` on the sender, "+
			"where the approval repeats the --hubs and --slots given there before, since an approval without them replaces both%s",
			sender.Name, sender.Name, machine, printedSuffix(printed))
	}
	return fmt.Errorf("farmserve: sender %s at %s does not answer over SSH; way forward: start it, or correct the destination "+
		"with a new offer from it%s", sender.Name, sender.Destination, printedSuffix(printed))
}

// printedSuffix returns what ssh printed as the tail of an error message, empty when it printed nothing.
func printedSuffix(printed string) string {
	if printed = strings.TrimSpace(printed); printed == "" {
		return ""
	}
	return ": " + printed
}

// boundedText keeps the first bound bytes written to it and drops the rest.
type boundedText struct {
	bound int
	buf   bytes.Buffer
}

// Write implements io.Writer by keeping what fits the bound.
func (b *boundedText) Write(p []byte) (int, error) {
	if room := b.bound - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// String returns what was kept.
func (b *boundedText) String() string { return b.buf.String() }
