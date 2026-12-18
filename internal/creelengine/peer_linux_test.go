// peer_linux_test.go pins the daemon's refusal of a peer whose process exited before its request was read.
// A helper process connects to the daemon's socket and hands the connection to the test.
// The helper is this test binary run again with the socket's path in its environment.
// The package's TestMain runs its body.

package creelengine_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// connectFromExitedHelper starts the helper, receives its connection to socketPath, and waits for the helper to exit.
// With reap set the helper is reaped before the connection is returned; otherwise it is left a zombie until cleanup.
func connectFromExitedHelper(t *testing.T, socketPath string, reap bool) net.Conn {
	t.Helper()
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatalf("Socketpair: %v", err)
	}
	parentEnd := pair[0]
	t.Cleanup(func() { _ = unix.Close(parentEnd) })
	childEnd := os.NewFile(uintptr(pair[1]), "helper-end")
	var output bytes.Buffer
	cmd := execkit.Command(os.Args[0])
	cmd.Env = append(os.Environ(), creelengine.HelperSocketEnv+"="+socketPath)
	cmd.ExtraFiles = []*os.File{childEnd}
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatalf("start the helper: %v", err)
	}
	_ = childEnd.Close()
	reaped := false
	t.Cleanup(func() {
		if !reaped {
			_ = cmd.Wait()
		}
	})

	oob := make([]byte, unix.CmsgSpace(4))
	n, oobn, _, _, err := unix.Recvmsg(parentEnd, make([]byte, 1), oob, 0)
	if err != nil || n == 0 {
		t.Fatalf("Recvmsg = %d bytes, %v; want the helper's connection; helper output: %q", n, err, output.String())
	}
	messages, err := unix.ParseSocketControlMessage(oob[:oobn])
	if err != nil || len(messages) != 1 {
		t.Fatalf("ParseSocketControlMessage = %v, %v; want one message", messages, err)
	}
	rights, err := unix.ParseUnixRights(&messages[0])
	if err != nil || len(rights) != 1 {
		t.Fatalf("ParseUnixRights = %v, %v; want one descriptor", rights, err)
	}
	received := os.NewFile(uintptr(rights[0]), "helper-connection")
	conn, err := net.FileConn(received)
	_ = received.Close()
	if err != nil {
		t.Fatalf("FileConn: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	if reap {
		reaped = true
		if err := cmd.Wait(); err != nil {
			t.Fatalf("the helper failed: %v; output: %q", err, output.String())
		}
		return conn
	}
	// WNOWAIT returns once the helper has exited and leaves it unreaped.
	var info unix.Siginfo
	for {
		err := unix.Waitid(unix.P_PID, cmd.Process.Pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			t.Fatalf("Waitid(%d): %v", cmd.Process.Pid, err)
		}
		return conn
	}
}

func TestDaemon_PeerGone(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	tests := []struct {
		name string
		reap bool
	}{
		{"ARequestFromAPeerThatExitedAndWasReapedIsRefused", true},
		{"ARequestFromAPeerThatExitedAndWasNotReapedIsRefused", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, false)
			r.start()
			conn := connectFromExitedHelper(t, r.geom.SocketPath, tt.reap)
			if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
				t.Fatalf("SetDeadline: %v", err)
			}
			if _, err := conn.Write([]byte(`{"verb":"log"}` + "\n")); err != nil {
				t.Fatalf("write the request: %v", err)
			}
			answer, err := bufio.NewReader(conn).ReadBytes('\n')
			if err != nil {
				t.Fatalf("read the answer: %v", err)
			}
			var resp creelengine.Response
			if err := json.Unmarshal(answer, &resp); err != nil {
				t.Fatalf("decode %q: %v", answer, err)
			}
			if resp.OK || !strings.Contains(resp.Error, "exited before") {
				t.Errorf("log from an exited peer answered %+v; want a refusal that the process exited before its request was read", resp)
			}
		})
	}
}
