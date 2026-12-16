// farmlink.go relays a peer's login session to the farm listener of one hub of this machine.
// An own-user runner reaches the hubs it serves through it.

package gatecli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// RelayFarmLink starts the farm listener of the hub of location unless one is live and relays a session to it.
// It first writes the hub's pairing to out as one JSON line, with the listener's address as its one candidate.
// It then copies in to the listener and the listener to out until either side ends, closing the other.
// peer is the machine the session belongs to, which the pairing names as the farm.
// It refuses, before it writes anything, a hub that is not paired: one with no listen address or no readable token.
// Any error it returns before the pairing is written leaves out untouched.
func RelayFarmLink(ctx context.Context, location *lymcwd.Location, peer string, in io.Reader, out io.Writer) error {
	cfg, err := gateslot.LoadConfig(configDirs(location, true))
	if err != nil {
		return fmt.Errorf("read the hub's gate config: %w; way forward: take the step it names, then ask again", err)
	}
	pairWayForward := "way forward: run `lym gate farm pair` from " + location.WorktreePath() + ", then ask again"
	if cfg.Farm.Listen == "" {
		return fmt.Errorf("the hub is not paired, since %s is empty; %s", keyName(gateslot.FarmListenKey), pairWayForward)
	}
	if _, err := readFarmToken(farmTokenPath(location)); err != nil {
		return fmt.Errorf("the hub is not paired: %w; %s", err, pairWayForward)
	}
	if err := ensureFarmListener(location); err != nil {
		return fmt.Errorf("start the hub's farm listener: %w; way forward: ask again", err)
	}
	state, live, err := readListener(farmPaths(location))
	if err != nil {
		return fmt.Errorf("read the farm listener's state: %w; way forward: ask again", err)
	}
	if !live {
		return errors.New("the hub's farm listener is not bound; way forward: ask again")
	}
	address, err := listenerDialAddress(state.Address)
	if err != nil {
		return err
	}
	digest, err := runningBinaryDigest()
	if err != nil {
		return fmt.Errorf("digest the running lym: %w", err)
	}
	pairing, err := hubFarmPairing(location, peer, cfg.Scoper, digest, []string{address})
	if err != nil {
		return err
	}
	line, err := json.Marshal(pairing)
	if err != nil {
		return fmt.Errorf("encode the pairing: %w", err)
	}
	var dialer net.Dialer
	connection, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return fmt.Errorf("dial the hub's farm listener at %s: %w; way forward: ask again", address, err)
	}
	defer connection.Close()
	if _, err := out.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("write the pairing: %w", err)
	}
	return copyBothWays(ctx, connection, in, out)
}

// listenerDialAddress returns the address that reaches a listener bound to address from this machine.
// A listener on every interface is reached on the loopback.
func listenerDialAddress(address string) (string, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return "", fmt.Errorf("read the port of the listener's address %s: %w", address, err)
	}
	if bindsEveryInterface(host) {
		host = loopbackHost
	}
	return net.JoinHostPort(host, port), nil
}

// copyBothWays copies in to connection and connection to out until either direction ends or ctx ends.
// The caller closes connection, which ends the other direction.
func copyBothWays(ctx context.Context, connection net.Conn, in io.Reader, out io.Writer) error {
	ended := make(chan error, 2)
	go func() {
		_, err := io.Copy(connection, in)
		ended <- err
	}()
	go func() {
		_, err := io.Copy(out, connection)
		ended <- err
	}()
	select {
	case err := <-ended:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
