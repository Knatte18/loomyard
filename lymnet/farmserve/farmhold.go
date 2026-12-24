// farmhold.go holds both ends of a hold on the farm server: a connection under which the server grants no new run.

package farmserve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"
)

// holdRetry is the wait before a hold whose server ended is asked for again.
const holdRetry = time.Second

// holdReason is the hold a queue report names while the machine's peer service holds the server.
const holdReason = "restart: the farm's machine changes its lym once the farm's active runs end; new runs wait for it"

// errHoldLost says the server ended while a hold waited on it.
var errHoldLost = errors.New("farmserve: the farm server ended under the hold")

// farmHold is the line that opens a hold, in place of a pairing.
type farmHold struct {
	Hold bool `json:"hold"`
}

// HoldRuns has the server that runs grant no new run, and returns once no run holds its slots.
// The server grants runs again once resume is called.
// Where no server runs there is nothing to hold, and it returns at once.
func (f FarmServer) HoldRuns(ctx context.Context) (resume func(), err error) {
	for {
		conn, err := f.dial(ctx)
		if ctx.Err() != nil {
			if err == nil {
				_ = conn.Close()
			}
			return nil, ctx.Err()
		}
		if err != nil {
			return func() {}, nil
		}
		err = awaitHeld(ctx, conn)
		if err == nil {
			return func() { _ = conn.Close() }, nil
		}
		_ = conn.Close()
		switch {
		case ctx.Err() != nil:
			return nil, fmt.Errorf("farmserve: hold the farm server's runs: %w", ctx.Err())
		case !errors.Is(err, errHoldLost):
			return nil, err
		}
		select {
		case <-ctx.Done():
		case <-time.After(holdRetry):
		}
	}
}

// awaitHeld opens a hold over conn and returns once the server says that no run holds its slots.
func awaitHeld(ctx context.Context, conn net.Conn) error {
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err := exchangeOpening(conn, farmHold{Hold: true}); err != nil {
		return fmt.Errorf("farmserve: hold the farm server's runs: %w", err)
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return fmt.Errorf("%w: %w", errHoldLost, err)
	}
	if _, err := readLine(conn); err != nil {
		return fmt.Errorf("%w: %w", errHoldLost, err)
	}
	if !stop() {
		return context.Cause(ctx)
	}
	return nil
}

// asksHold reports whether the line that opens a farm connection asks for a hold.
func asksHold(line []byte) bool {
	var hold farmHold
	return json.Unmarshal(line, &hold) == nil && hold.Hold
}

// holdGrants holds every new grant until conn ends.
// It answers conn at once, and with a second line once no run holds slots.
func (s *server) holdGrants(conn net.Conn) {
	defer conn.Close()
	idle, resume := s.sched.pause(holdReason)
	defer resume()
	if json.NewEncoder(conn).Encode(farmAnswer{}) != nil || conn.SetDeadline(time.Time{}) != nil {
		return
	}
	ended := make(chan struct{})
	s.loops.Go(func() {
		defer close(ended)
		_, _ = conn.Read(make([]byte, 1))
	})
	select {
	case <-ended:
		return
	case <-idle:
	}
	if json.NewEncoder(conn).Encode(farmAnswer{}) != nil {
		return
	}
	<-ended
}
