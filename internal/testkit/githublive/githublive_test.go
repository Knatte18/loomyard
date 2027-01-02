// githublive_test.go tests which requests that got no answer the watch notes as a fault of the service.
// It reads no GitHub: each request goes to a port of this machine that nothing listens on.

package githublive

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAnswerWatch_NotesARequestThatGotNoAnswer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen on a free port: %v", err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatalf("close the listener: %v", err)
	}
	expired, cancelExpired := context.WithDeadline(t.Context(), time.Unix(0, 0))
	t.Cleanup(cancelExpired)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()

	for _, tt := range []struct {
		name          string
		ctx           context.Context
		alreadyFailed bool
		want          bool
	}{
		{name: "a refused connection", ctx: t.Context(), want: true},
		{name: "a timeout", ctx: expired, want: true},
		{name: "a request the test cancelled", ctx: cancelled},
		{name: "a refused connection after the test failed", ctx: t.Context(), alreadyFailed: true},
	} {
		watch := &answerWatch{failed: func() bool { return tt.alreadyFailed }}
		req, err := http.NewRequestWithContext(tt.ctx, http.MethodGet, "http://"+address+"/pulls", nil)
		if err != nil {
			t.Fatalf("build the request: %v", err)
		}
		if resp, err := watch.RoundTrip(req); err == nil {
			_ = resp.Body.Close()
			t.Fatalf("RoundTrip() of %s got an answer; want an error", tt.name)
		}
		if fault := watch.lastFault(); (fault != "") != tt.want {
			t.Errorf("lastFault() after %s = %q; want one noted: %v", tt.name, fault, tt.want)
		}
	}
}
