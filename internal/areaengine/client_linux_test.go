// client_linux_test.go covers the supervisor client against a server in the test process, over a real unix socket.

package areaengine_test

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// servedArea is a supervisor socket served in the test process, and the peers and verbs its handler saw.
type servedArea struct {
	stateDir string
	// stop ends the server and returns once every handler call has returned.
	stop func()

	mu    sync.Mutex
	peers []int
	verbs []areaengine.Verb
}

// serveArea serves the supervisor socket of a fresh state directory until the test ends.
// The directory has a short path, since a long test name in t.TempDir's path overruns a unix socket path's limit.
func serveArea(t *testing.T) *servedArea {
	t.Helper()
	stateDir, err := lymtemp.MkdirTemp("a")
	if err != nil {
		t.Fatalf("MkdirTemp() error = %v; want nil", err)
	}
	t.Cleanup(func() { os.RemoveAll(stateDir) })
	area := &servedArea{stateDir: stateDir}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: areaengine.SupervisorSocket(area.stateDir), Net: "unix"})
	if err != nil {
		t.Fatalf("ListenUnix() error = %v; want nil", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() {
		served <- areaengine.Serve(ctx, listener, func(peer areaengine.Peer, req areaengine.Request) areaengine.Answer {
			area.mu.Lock()
			defer area.mu.Unlock()
			area.peers = append(area.peers, peer.PID)
			area.verbs = append(area.verbs, req.Verb)
			return areaengine.Answer{OK: true, Cgroup: req.Worktree}
		})
	}()
	area.stop = sync.OnceFunc(func() {
		cancel()
		if err := <-served; err != nil {
			t.Errorf("Serve() error = %v; want nil", err)
		}
	})
	t.Cleanup(area.stop)
	return area
}

// record writes a supervisor record naming pid into the area's state directory.
func (a *servedArea) record(t *testing.T, pid int) {
	t.Helper()
	if err := areaengine.WriteRecord(a.stateDir, areaengine.Record{PID: pid, Scope: "lym-area-lym-hub-0123abcd.scope"}); err != nil {
		t.Fatalf("WriteRecord() error = %v; want nil", err)
	}
}

// call sends req over a fresh Dial and returns the answer.
func (a *servedArea) call(t *testing.T, req areaengine.Request) areaengine.Answer {
	t.Helper()
	client, err := areaengine.Dial(a.stateDir)
	if err != nil {
		t.Fatalf("Dial() error = %v; want nil", err)
	}
	defer client.Close()
	answer, err := client.Call(req)
	if err != nil {
		t.Fatalf("Call(%s) error = %v; want nil", req.Verb, err)
	}
	return answer
}

// TestClient covers the host-side peer check, the unknown verb's refusal and the record's tolerance of unknown keys.
func TestClient(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("RecordedPeerIsAnswered", func(t *testing.T) {
		t.Parallel()
		area := serveArea(t)
		area.record(t, os.Getpid())
		answer := area.call(t, areaengine.Request{Verb: areaengine.VerbBoot, Worktree: "/hub/main"})
		area.stop()
		if !answer.OK || answer.Cgroup != "/hub/main" {
			t.Errorf("Call(boot) = %+v; want OK with the handler's answer", answer)
		}
		if len(area.peers) != 1 || area.peers[0] != os.Getpid() || area.verbs[0] != areaengine.VerbBoot {
			t.Errorf("handler saw peers %v and verbs %v; want [%d] and [boot]", area.peers, area.verbs, os.Getpid())
		}
	})

	t.Run("OtherPeerIsRefusedBeforeAnythingIsSent", func(t *testing.T) {
		t.Parallel()
		area := serveArea(t)
		area.record(t, os.Getpid()+1)
		_, err := areaengine.Dial(area.stateDir)
		area.stop()
		if err == nil || !strings.Contains(err.Error(), "lym area stop") {
			t.Errorf("Dial() error = %v; want a refusal naming `lym area stop`", err)
		}
		if len(area.peers) != 0 {
			t.Errorf("handler saw peers %v; want no request", area.peers)
		}
	})

	t.Run("NoRecordIsRefused", func(t *testing.T) {
		t.Parallel()
		area := serveArea(t)
		_, err := areaengine.Dial(area.stateDir)
		if err == nil || !strings.Contains(err.Error(), "lym area start") {
			t.Errorf("Dial() error = %v; want a refusal naming `lym area start`", err)
		}
	})

	t.Run("UnknownVerbIsRefused", func(t *testing.T) {
		t.Parallel()
		area := serveArea(t)
		area.record(t, os.Getpid())
		answer := area.call(t, areaengine.Request{Verb: "no-such-verb"})
		area.stop()
		if answer.OK || len(area.peers) != 0 {
			t.Errorf("Call(no-such-verb) = %+v with %d handler calls; want a refusal and none", answer, len(area.peers))
		}
		for _, want := range []string{"boot", "attach-scope", "cap-memory", "kill-scope", "slack-relay", "lym area stop", "lym area start"} {
			if !strings.Contains(answer.Refusal, want) {
				t.Errorf("Call(no-such-verb) refusal = %q; want it to name %q", answer.Refusal, want)
			}
		}
	})

	t.Run("RecordWithUnknownKeyReadsBack", func(t *testing.T) {
		t.Parallel()
		stateDir := t.TempDir()
		written := `{"pid": 42, "scope": "lym-area-lym-hub-0123abcd.scope", "added_later": true}`
		writeFile(t, filepath.Join(stateDir, "supervisor.json"), written)
		record, found, err := areaengine.ReadRecord(stateDir)
		if err != nil || !found || record.PID != 42 || record.Scope != "lym-area-lym-hub-0123abcd.scope" {
			t.Errorf("ReadRecord() = %+v, %v, %v; want pid 42 and its scope", record, found, err)
		}
	})
}
