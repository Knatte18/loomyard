// repin.go implements the repin a start of the hub's farm asks its listener for.
// The start leaves a mark and asks over the unix socket, and the listener sends the held farm the repin.

package farmlisten

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymrelease"
	"github.com/Knatte18/loomyard/internal/machinename"
)

// MarkRepin leaves the mark that asks the listener of paths to send its farm a new release pin.
// The listener sends the pin at every farm connection until the farm names it as pinned, and then removes the mark.
// An asked repin of a farm whose Hello named that key or no key removes the mark once the pin is sent.
func MarkRepin(paths Paths) error {
	if err := os.MkdirAll(filepath.Dir(paths.Repin), 0o700); err != nil {
		return fmt.Errorf("farmlisten: mark the repin: %w", err)
	}
	if err := os.WriteFile(paths.Repin, nil, 0o600); err != nil {
		return fmt.Errorf("farmlisten: mark the repin: %w", err)
	}
	return nil
}

// AskRepin asks the live listener of paths to send the farm it holds the repin that the mark asks for.
// It returns once the listener has taken the request, which a listener that holds no farm does too.
// A refused request and a listener that cannot be asked return an error.
func AskRepin(ctx context.Context, paths Paths) error {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", paths.Socket)
	if err != nil {
		return fmt.Errorf("farmlisten: dial the farm listener: %w", err)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	request := farmwire.SocketMessage{Kind: farmwire.FrameRepin, Protocol: farmwire.ProtocolVersion}
	if err := json.NewEncoder(conn).Encode(request); err != nil {
		return fmt.Errorf("farmlisten: ask the farm listener for the repin: %w", err)
	}
	var answer farmwire.SocketMessage
	if err := json.NewDecoder(conn).Decode(&answer); err != nil {
		return fmt.Errorf("farmlisten: read the farm listener's answer to the repin: %w", err)
	}
	if answer.Kind != farmwire.FrameRepin || answer.LeaseAnswer == nil {
		return fmt.Errorf("farmlisten: the farm listener answered the repin with a message of kind %d", answer.Kind)
	}
	if refusal := answer.LeaseAnswer.Refusal; refusal != "" {
		return errors.New("farmlisten: " + refusal)
	}
	return nil
}

// answerRepin takes the repin request of the socket peer, which speaks protocol, and answers it.
// The answer's refusal is empty once the request is taken.
func (h *hub) answerRepin(client *socketClient, peer socketPeer, protocol int) {
	// An exited peer goes first: its pid may name another process, so whether it was tented is not to be trusted.
	refusal := exitedPeerRefusal(peer)
	switch {
	case protocol != farmwire.ProtocolVersion:
		refusal = fmt.Sprintf("the repin request speaks protocol %d and the farm listener protocol %d",
			protocol, farmwire.ProtocolVersion)
	case refusal != "":
	case peer.tented:
		refusal = "the repin is asked from inside a tent; way forward: run `lym gate farm start --repin` from a host shell"
	default:
		h.repinHeld()
	}
	answer := farmwire.SocketMessage{Kind: farmwire.FrameRepin, LeaseAnswer: &farmwire.LeaseAnswer{Refusal: refusal}}
	if err := client.send(answer); err != nil {
		logger.Debug("farmlisten: a repin request's answer was not sent", "refusal", refusal, "err", err)
	}
}

// repinHeld sends the first peer's held farm the repin the mark asks for, naming the release key this machine trusts.
// It sends nothing with no farm held, with a farm that takes no releases or on a machine that trusts no key.
func (h *hub) repinHeld() {
	machine := h.opts.Release
	if machine == nil {
		return
	}
	trust, linked, err := lymrelease.Trusted(machine.Dirs)
	if err != nil {
		logger.Warn("farmlisten: the release trust is not read", "err", err)
	}
	if !linked {
		return
	}
	name, err := machinename.Name()
	if err != nil {
		logger.Warn("farmlisten: this machine's name is not read", "err", err)
	}
	h.mu.Lock()
	held := h.links[0].held
	takes, pinned := false, ""
	if held != nil {
		takes, pinned = held.takesReleases, held.releasePin
	}
	h.mu.Unlock()
	if !takes {
		return
	}
	key := lymrelease.EncodeKey(trust.Key)
	// The pin goes even to a farm whose Hello named the key, since another hub may have repinned it since.
	// A farm that holds the key keeps the connection, so the mark would otherwise wait for a later Hello.
	// That Hello may name another machine's later repin.
	// A farm whose Hello named no key may hold this one by now, pinned from this listener's own report.
	if h.repin(held, "", farmwire.Repin{Machine: name, PublicKey: key}) && (pinned == key || pinned == "") {
		h.removeRepinMark()
	}
}
