// brokercall.go is the client side of the strand broker's verbs:
// one call that retries a daemon that is absent or too old to know the verb, under the caller's cap.

package creelengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// unknownVerbText opens the refusal a daemon answers for a verb it does not know.
// A daemon still on a binary older than the broker answers every broker verb so.
const unknownVerbText = "creel: unknown verb"

// ErrBrokerUnreachable matches, under errors.Is, a broker call that found no daemon to serve it before its cap passed.
var ErrBrokerUnreachable = errors.New("creel: no daemon served the broker call")

// Broker sends one broker request of verb, which IsBrokerVerb accepts, with request as its body.
// It returns the answer the daemon's broker gave.
// The bytes are the broker's own, so the client reads none of them.
// A refusal by the daemon returns as today's daemon refusal, and the call is not repeated.
// A client with no spawn starts no daemon, and the call retries in two cases only, both before the daemon acted on it:
// no daemon answers on the socket, and the daemon refuses the verb as unknown.
// It sleeps on the client's clock between tries.
// The sleep starts at one second and doubles to the connect ceiling, never past retryCap.
// Past retryCap it returns an error matching ErrBrokerUnreachable that names the way forward.
// Each exchange with a daemon is itself bounded by retryCap of real time, on the connection's own deadline.
// A connection that drops or passes that deadline after the request was written returns at once.
// The daemon may already have acted on it, and a second send could act twice.
func (c *Client) Broker(verb string, request json.RawMessage, retryCap time.Duration) (json.RawMessage, error) {
	req := Request{Verb: verb, Claim: c.claim, Broker: request}
	deadline := c.clock.Now().Add(retryCap)
	wait := connectWaitBase
	for {
		conn, err := c.connect()
		var reason string
		if err != nil {
			var lost *connLostError
			if !errors.As(err, &lost) {
				return nil, err
			}
			reason = fmt.Sprintf("%v; the prime dobby starts creel's daemon on its next tick while shuttle.tenting is on or shim,"+
				" and any lym creel verb run from a host shell, such as lym creel inbox, starts it", err)
		} else {
			// A connection that takes no deadline is already broken, which the exchange reports.
			_ = conn.SetDeadline(time.Now().Add(retryCap))
			resp, exchangeErr := c.exchange(conn, req, nil, &waitState{}, nil, nil)
			if exchangeErr == nil {
				return resp.Broker, nil
			}
			var lost *connLostError
			switch {
			case errors.As(exchangeErr, &lost):
				ended := "dropped"
				if errors.Is(exchangeErr, os.ErrDeadlineExceeded) {
					ended = fmt.Sprintf("went unanswered for %s", retryCap)
				}
				return nil, fmt.Errorf("creel: the connection to %s %s after the %s was written, so the daemon may have served it: %w; %s",
					c.geom.SocketPath, ended, verb, exchangeErr, afterAcceptWayForward(verb))
			case errors.Is(exchangeErr, ErrDaemonRefusal) && strings.HasPrefix(exchangeErr.Error(), unknownVerbText):
				reason = fmt.Sprintf("%v; the daemon on %s runs an older lym binary, it exits at its binary check,"+
					" and the dobby's next tick starts the new one, so call again once it has;"+
					" check from a host shell that the dobby starts creel's daemon if it does not", exchangeErr, c.geom.SocketPath)
			default:
				return nil, exchangeErr
			}
		}
		remaining := deadline.Sub(c.clock.Now())
		if remaining < time.Second {
			return nil, fmt.Errorf("%w: gave up after the cap of %s: %s", ErrBrokerUnreachable, retryCap, reason)
		}
		<-c.clock.After(min(wait, remaining))
		wait = min(wait*2, connectWaitCeiling)
	}
}

// afterAcceptWayForward answers what to do when a broker verb's exchange is lost after the daemon may have acted on it.
func afterAcceptWayForward(verb string) string {
	switch verb {
	case VerbBrokerGit:
		return "the operation may have landed, so check with git log and git status before a retry"
	case VerbBrokerSandbox:
		return "the row's child runs on to its end and its write may have landed, so check with the row's read before a retry:" +
			" board get or board list for a board row, config <module> --resolved for a config row, tender status for a tender row," +
			" drift status <slug> for drift defer, and loom status <slug> for loom resume"
	}
	return "take the run's id from a list of the runs, or call lym shuttle join <id>"
}
