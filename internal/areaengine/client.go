// client.go connects to an area's supervisor, from outside the area and from inside it, and sends it a request.

package areaengine

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// callTimeout bounds one request and its answer, and each side's wait on a connection that sends nothing.
const callTimeout = 30 * time.Second

// NoDeadline is the Request.Timeout of a call that waits for its answer for as long as the connection holds.
const NoDeadline time.Duration = -1

// startWayForward is the way to bring up a supervisor where none was recorded.
const startWayForward = "way forward: run `lym area start` from a host shell"

// Client is one connection to a supervisor, which carries one request and its answer.
// It is not safe for concurrent use.
type Client struct {
	conn   *net.UnixConn
	reader *bufio.Reader
}

// Dial connects a process outside the area to the supervisor recorded in the area state directory stateDir.
// It refuses when no supervisor is recorded or none answers on the socket.
// It also refuses when the process that listens on the socket is not the recorded one, and then it sends nothing.
// Each refusal names the way forward.
func Dial(stateDir string) (*Client, error) {
	record, found, err := ReadRecord(stateDir)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("area: no supervisor is recorded in %s; %s", stateDir, startWayForward)
	}
	client, err := DialInside(stateDir)
	if err != nil {
		return nil, err
	}
	peer, err := readPeer(client.conn)
	if err != nil {
		client.conn.Close()
		return nil, fmt.Errorf("area: tell who listens on the supervisor socket: %w; %s", err, restartWayForward)
	}
	defer peer.close()
	if peer.PID != record.PID {
		client.conn.Close()
		return nil, fmt.Errorf("area: process %d listens on the supervisor socket, and the recorded supervisor is process %d; %s",
			peer.PID, record.PID, restartWayForward)
	}
	return client, nil
}

// DialInside connects a process inside the area to the supervisor of the area state directory stateDir.
// It reads no record and checks no peer.
// A process inside cannot read the directory, and only the supervisor can bind a socket there.
// A failed connect means the supervisor is gone, and the error names the way forward.
func DialInside(stateDir string) (*Client, error) {
	socket := SupervisorSocket(stateDir)
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("area: the area's supervisor is gone: %w; %s", err, restartWayForward)
	}
	return &Client{conn: conn, reader: bufio.NewReader(conn)}, nil
}

// Call sends req and waits for its answer, for req.Timeout, the default deadline or, with NoDeadline, without limit.
// A request the supervisor refused is an Answer with OK false and no error.
// The error says no answer came, and names the way forward.
func (c *Client) Call(req Request) (Answer, error) {
	timeout := req.Timeout
	if timeout == 0 {
		timeout = callTimeout
	}
	var deadline time.Time
	if timeout > 0 {
		deadline = time.Now().Add(timeout)
	}
	answer, err := c.exchange(req, deadline)
	if err != nil {
		return Answer{}, fmt.Errorf("area: the supervisor gave no answer to %s: %w; %s", req.Verb, err, restartWayForward)
	}
	return answer, nil
}

// exchange writes req as one line and reads the answer's line, both before deadline unless it is zero.
func (c *Client) exchange(req Request, deadline time.Time) (Answer, error) {
	if err := c.conn.SetDeadline(deadline); err != nil {
		return Answer{}, err
	}
	if err := json.NewEncoder(c.conn).Encode(req); err != nil {
		return Answer{}, err
	}
	line, err := c.reader.ReadBytes('\n')
	if err != nil {
		return Answer{}, err
	}
	var answer Answer
	if err := json.Unmarshal(line, &answer); err != nil {
		return Answer{}, err
	}
	return answer, nil
}

// Close closes the connection.
func (c *Client) Close() error {
	return c.conn.Close()
}

// HubRulesFromInside asks the supervisor of the area keyed hubKey for the area's Landlock ruleset.
// It runs inside that area.
func HubRulesFromInside(hubKey string) ([]Rule, error) {
	answer, err := callFromInside(hubKey, Request{Verb: VerbRules})
	if err != nil {
		return nil, err
	}
	return answer.Rules, nil
}

// callFromInside sends req to the supervisor of the area keyed hubKey over a connection of its own.
// It answers the supervisor's answer, and fails on a refusal.
func callFromInside(hubKey string, req Request) (Answer, error) {
	userStateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return Answer{}, fmt.Errorf("area: the per-user lym state directory does not resolve: %w; way forward: set HOME to an absolute path", err)
	}
	client, err := DialInside(StateDir(userStateDir, hubKey))
	if err != nil {
		return Answer{}, err
	}
	defer client.Close()
	answer, err := client.Call(req)
	if err != nil {
		return Answer{}, err
	}
	if !answer.OK {
		return Answer{}, errors.New(answer.Refusal)
	}
	return answer, nil
}
