// protocol.go defines the supervisor's wire protocol, one JSON object per line over a unix socket, and serves it.
// It also defines the start request the supervisor sends the area's launcher over their socket pair.

package areaengine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// Verb names what a request asks the supervisor to do.
type Verb string

// The verbs a supervisor serves.
const (
	// VerbBoot asks for the area's tmux server, and for a worktree's session when the request names one.
	VerbBoot Verb = "boot"
	// VerbAttachScope asks the supervisor to move the caller into a scope of its own, as an attach client.
	VerbAttachScope Verb = "attach-scope"
	// VerbCapMemory asks for a scope of the area that caps the memory of a process.
	VerbCapMemory Verb = "cap-memory"
	// VerbKillScope asks the supervisor to kill every process of a scope of the area.
	VerbKillScope Verb = "kill-scope"
	// VerbSlackRelay asks the supervisor to act on the area's Slack relay.
	VerbSlackRelay Verb = "slack-relay"
	// VerbWindow asks for a terminal window on the host attached to a worktree's session.
	VerbWindow Verb = "window"
	// VerbHibernate asks the supervisor to hibernate the machine.
	VerbHibernate Verb = "hibernate"
	// VerbDeploy asks the supervisor to record a landed commit as the pending deploy.
	VerbDeploy Verb = "deploy"
	// VerbRules asks for the area's Landlock ruleset, which a session narrows its own domain below.
	VerbRules Verb = "rules"
	// VerbBeamStart asks for a beam start in a worktree, run with no wait on it, its output in a file of its own.
	VerbBeamStart Verb = "beam-start"
)

// servedVerbs is every Verb a request may carry.
var servedVerbs = []Verb{
	VerbBoot, VerbAttachScope, VerbCapMemory, VerbKillScope, VerbSlackRelay, VerbWindow, VerbHibernate, VerbDeploy, VerbRules, VerbBeamStart,
}

// BeamStartAll is the action of a beam start that starts the prime and every beam this machine owns.
const BeamStartAll = "all"

// restartWayForward is the way past a supervisor that is gone or answers for another one.
const restartWayForward = "way forward: run `lym area stop`, then `lym area start`, from a host shell"

// maxRequestBytes bounds the request line a supervisor reads, since any process that reaches its socket writes it.
const maxRequestBytes = 64 << 10

// Request is one request to a supervisor.
// Verb says which of the other fields it reads, and the others stay empty.
type Request struct {
	// Verb is what the request asks for.
	Verb Verb `json:"verb"`
	// Worktree is the path of the worktree whose session a boot brings up, or empty for the server alone.
	// For a window it is the name of a worktree directly under the hub root.
	// For a beam start it is the path of the worktree the start runs in.
	Worktree string `json:"worktree,omitempty"`
	// Commit is the full id of the landed commit a deploy request records.
	Commit string `json:"commit,omitempty"`
	// PID is the process a memory cap moves, or the attach client a wait names.
	PID int `json:"pid,omitempty"`
	// Limit is the memory cap in bytes.
	Limit int64 `json:"limit,omitempty"`
	// Kind is the kind of the scope a memory cap makes.
	Kind ScopeKind `json:"kind,omitempty"`
	// Cgroup is the cgroup path of the scope to kill.
	Cgroup string `json:"cgroup,omitempty"`
	// Action is what a Slack relay, attach-scope or beam start request does.
	Action string `json:"action,omitempty"`
	// Argument is the argument of a Slack relay action, or the beam slug a beam start names.
	Argument string `json:"argument,omitempty"`
	// Timeout is how long the caller waits for the answer, or 0 for the default deadline.
	// It stays with the caller and is not sent.
	Timeout time.Duration `json:"-"`
}

// Answer is a supervisor's answer to one request.
type Answer struct {
	// OK reports whether the supervisor did what the request asked.
	OK bool `json:"ok"`
	// Refusal says why OK is false, and names the way forward.
	Refusal string `json:"refusal,omitempty"`
	// Cgroup is the cgroup path of the scope a request made.
	Cgroup string `json:"cgroup,omitempty"`
	// Rules is the area's Landlock ruleset, which an attach client restricts itself with and a session narrows below.
	Rules []Rule `json:"rules,omitempty"`
	// TmuxSocketDir is the directory of the hub's tmux socket, which an attach client connects in.
	TmuxSocketDir string `json:"tmux_socket_dir,omitempty"`
	// RelayStatus is the status of the area's Slack relay.
	RelayStatus string `json:"relay_status,omitempty"`
	// PID is the process id of the process a beam start started.
	PID int `json:"pid,omitempty"`
	// Output is the path, relative to the hub root, of the file that takes the standard output of a beam start.
	Output string `json:"output,omitempty"`
}

// Peer is the process at the other end of a connection, as the kernel recorded it when it connected.
type Peer struct {
	// PID is the peer's process id.
	PID int
	// PIDFD is a descriptor that keeps naming the peer's process, or -1 when the kernel hands out none.
	PIDFD int
}

// Serve answers the requests of every connection listener accepts, one request per connection, until ctx ends.
// It answers a request of an unknown verb, or one that is no JSON request, with a refusal, and calls handle for the rest.
// The peer's PIDFD is closed once the answer is written, so a handler that keeps it duplicates it.
// Connections are served concurrently, so handle is safe for concurrent use.
// Serve closes listener and returns once every call of handle has returned:
// nil when ctx ended, and the accept error otherwise.
// A transient accept error is logged and retried after a short delay instead of ending Serve.
func Serve(ctx context.Context, listener *net.UnixListener, handle func(peer Peer, req Request) Answer) error {
	var connections sync.WaitGroup
	defer connections.Wait()
	defer listener.Close()
	stop := context.AfterFunc(ctx, func() { listener.Close() })
	defer stop()
	var acceptFailures logger.Episode
	for {
		conn, err := listener.AcceptUnix()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if !isTransientAcceptError(err) {
				return fmt.Errorf("area: accept a connection to the supervisor: %w", err)
			}
			acceptFailures.Fail("area: a connection to the supervisor was not accepted, so it tries again", "err", err)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(acceptRetryDelay):
			}
			continue
		}
		acceptFailures.Recover("area: the supervisor accepts connections again")
		connections.Go(func() { serveConnection(ctx, conn, handle) })
	}
}

// acceptRetryDelay is how long Serve waits after a transient accept failure before it accepts again.
const acceptRetryDelay = 100 * time.Millisecond

// isTransientAcceptError reports whether err is an accept failure that a later accept can outlive.
// Examples are a momentary shortage of descriptors or memory, and a connection the peer dropped before it was accepted.
func isTransientAcceptError(err error) bool {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	for _, transient := range []error{syscall.EMFILE, syscall.ENFILE, syscall.ECONNABORTED, syscall.ENOBUFS, syscall.ENOMEM} {
		if errors.Is(err, transient) {
			return true
		}
	}
	return false
}

// serveConnection reads the one request of conn, writes its answer and closes conn.
// A connection that sends no whole line gets no answer.
func serveConnection(ctx context.Context, conn *net.UnixConn, handle func(peer Peer, req Request) Answer) {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if err := conn.SetReadDeadline(time.Now().Add(callTimeout)); err != nil {
		return
	}
	line, err := bufio.NewReader(io.LimitReader(conn, maxRequestBytes)).ReadBytes('\n')
	if err != nil {
		return
	}
	peer, err := readPeer(conn)
	if err != nil {
		writeAnswer(conn, refusal(fmt.Sprintf("area: the supervisor cannot tell who asks: %v; %s", err, restartWayForward)))
		return
	}
	defer peer.close()
	writeAnswer(conn, answerLine(line, peer, handle))
}

// answerLine decodes the request on line and answers it, through handle for a verb a supervisor serves.
func answerLine(line []byte, peer Peer, handle func(peer Peer, req Request) Answer) Answer {
	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		return refusal(fmt.Sprintf("area: the request is no JSON request: %v; %s", err, restartWayForward))
	}
	if !slices.Contains(servedVerbs, req.Verb) {
		names := make([]string, len(servedVerbs))
		for i, verb := range servedVerbs {
			names[i] = string(verb)
		}
		return refusal(fmt.Sprintf("area: the supervisor serves no verb %q, only %s; %s, so the supervisor runs the installed binary",
			req.Verb, strings.Join(names, ", "), restartWayForward))
	}
	return handle(peer, req)
}

// refusal answers a request that is not done, saying why.
func refusal(text string) Answer {
	return Answer{Refusal: text}
}

// writeAnswer writes answer to conn as one line.
// A peer that stopped reading loses the answer, which it learns from its own side of the connection.
func writeAnswer(conn *net.UnixConn, answer Answer) {
	if err := conn.SetWriteDeadline(time.Now().Add(callTimeout)); err != nil {
		return
	}
	_ = json.NewEncoder(conn).Encode(answer)
}

// StartRequest asks the area's launcher to start one process as its child.
// The launcher's socket pair carries the ruleset it restricts itself with as its first message, a JSON array of Rule.
// Its second message is the hub root, a JSON string.
// Every message after them is a StartRequest, answered by one StartAnswer.
type StartRequest struct {
	// Argv is the program to start and its arguments.
	Argv []string `json:"argv"`
	// Dir is the working directory of the process, relative to the hub root, entered without following a symbolic link.
	Dir string `json:"dir"`
	// Wait holds the answer back until the process has exited.
	Wait bool `json:"wait,omitempty"`
	// Output is the path, relative to the hub root, of the file that takes the standard output of a process not waited on.
	// The file is created or emptied with no symbolic link followed.
	// An empty Output discards that output.
	Output string `json:"output,omitempty"`
}

// StartAnswer is the launcher's answer to one StartRequest.
type StartAnswer struct {
	// PID is the process id of the started child.
	PID int `json:"pid,omitempty"`
	// Error says why no child started, and is empty when one did.
	Error string `json:"error,omitempty"`
}
