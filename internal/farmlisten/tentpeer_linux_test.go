// tentpeer_linux_test.go pins what a listener's unix socket answers a peer in a network namespace of its own.
// The peer runs in a user and network namespace, the clone tenter makes for the session it confines.
// The peer is this test binary, run again: it dials the socket and hands the connection back over descriptor 3.
// It stays alive until the test closes its end of descriptor 3.

package farmlisten_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// tentPeerSocketEnv names the socket the tent peer dials.
// The test binary acts as the tent peer only when it is set.
const tentPeerSocketEnv = "FARMLISTEN_TENT_PEER_SOCKET"

// runTentPeerWhenAsked makes this process the tent peer when tentPeerSocketEnv is set, and ends it; otherwise it returns.
func runTentPeerWhenAsked() {
	path := os.Getenv(tentPeerSocketEnv)
	if path == "" {
		return
	}
	if err := dialAndHandOver(path); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

// dialAndHandOver dials the socket at path and sends the connection's descriptor over descriptor 3.
// It then waits until the other end of descriptor 3 closes.
// The wait keeps the peer's process, and so its network namespace, alive while the listener reads them.
func dialAndHandOver(path string) error {
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return fmt.Errorf("dial %s: %w", path, err)
	}
	file, err := conn.File()
	if err != nil {
		return fmt.Errorf("File: %w", err)
	}
	if err := unix.Sendmsg(3, []byte{0}, unix.UnixRights(int(file.Fd())), nil, 0); err != nil {
		return fmt.Errorf("Sendmsg: %w", err)
	}
	for {
		n, err := unix.Read(3, make([]byte, 1))
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if n == 0 || err != nil {
			return nil
		}
	}
}

// dialFromTent returns a connection to the socket at path that a process in a network namespace of its own dialled,
// and that process's pid.
// That process runs in a user namespace of its own too, as a tented session does, and lives until the test ends.
// It skips t on a host that refuses such a namespace.
func dialFromTent(t *testing.T, path string) (net.Conn, int) {
	t.Helper()
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	testEnd := os.NewFile(uintptr(pair[0]), "test-end")
	peerEnd := os.NewFile(uintptr(pair[1]), "peer-end")
	var output bytes.Buffer
	peer := exec.Command(os.Args[0])
	peer.Env = append(os.Environ(), tentPeerSocketEnv+"="+path)
	peer.ExtraFiles = []*os.File{peerEnd}
	peer.Stdout, peer.Stderr = &output, &output
	peer.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
	}
	err = peer.Start()
	peerEnd.Close()
	if err != nil {
		testEnd.Close()
		if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
			t.Skipf("this host refuses an unprivileged network namespace, which a tented start needs: %v", err)
		}
		t.Fatalf("start the tent peer: %v", err)
	}
	// Closing the test's end lets the peer exit, which it does once it has handed the connection over.
	t.Cleanup(func() {
		testEnd.Close()
		if err := peer.Wait(); err != nil {
			t.Errorf("the tent peer failed: %v; output: %q", err, output.String())
		}
	})

	oob := make([]byte, unix.CmsgSpace(4))
	n, oobn, _, _, err := unix.Recvmsg(int(testEnd.Fd()), make([]byte, 1), oob, unix.MSG_CMSG_CLOEXEC)
	if err != nil || n == 0 {
		t.Fatalf("Recvmsg = %d bytes, %v; want the tent peer's connection", n, err)
	}
	messages, err := unix.ParseSocketControlMessage(oob[:oobn])
	if err != nil || len(messages) != 1 {
		t.Fatalf("ParseSocketControlMessage = %v, %v; want one message", messages, err)
	}
	rights, err := unix.ParseUnixRights(&messages[0])
	if err != nil || len(rights) != 1 {
		t.Fatalf("ParseUnixRights = %v, %v; want one descriptor", rights, err)
	}
	received := os.NewFile(uintptr(rights[0]), "tent-connection")
	conn, err := net.FileConn(received)
	received.Close()
	if err != nil {
		t.Fatalf("FileConn: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn, peer.Process.Pid
}

// jsonLine returns message as the JSON line a gate call sends the socket.
func jsonLine(message farmwire.SocketMessage) []byte {
	line, err := json.Marshal(message)
	if err != nil {
		panic(err)
	}
	return append(line, '\n')
}

func TestSocket_TentedPeer(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	const ownWorktree = "/hub/own"
	// placed holds every pid the placing listener was asked to place.
	var placed sync.Map
	placing := farmkit.ShortPaths(t)
	startOnFreePort(t, placing, func(opts *farmlisten.Options) {
		opts.PeerWorktree = func(pid int) (string, error) {
			placed.Store(pid, true)
			return ownWorktree, nil
		}
	})
	unplaced := farmkit.ShortPaths(t)
	startOnFreePort(t, unplaced, func(opts *farmlisten.Options) {
		opts.PeerWorktree = func(int) (string, error) {
			return "", errors.New("the caller's process is in no pane of the hub's reed server")
		}
	})
	tests := []struct {
		name   string
		socket string
		sent   []byte
		// wantRefusal are what the lease answer's refusal names; nil wants the connection closed with no answer.
		wantRefusal []string
		// wantPlaced says the listener asked to place the peer's own pid.
		wantPlaced bool
	}{
		{
			"ALeaseRequestOfItsOwnWorktreeIsAnswered",
			placing.Socket,
			jsonLine(farmwire.SocketMessage{
				Kind: farmwire.FrameLeaseRequest, Protocol: farmwire.ProtocolVersion,
				LeaseRequest: &farmwire.LeaseRequest{Slots: 1, Tier: "unit", Worktree: ownWorktree},
			}),
			[]string{"no farm is connected"},
			true,
		},
		{
			"ALeaseRequestOfAnotherWorktreeIsRefused",
			placing.Socket,
			jsonLine(farmwire.SocketMessage{
				Kind: farmwire.FrameLeaseRequest, Protocol: farmwire.ProtocolVersion,
				LeaseRequest: &farmwire.LeaseRequest{Slots: 1, Tier: "unit", Worktree: "/hub/other"},
			}),
			[]string{"inside a tent of the worktree " + ownWorktree, `"/hub/other"`, "way forward"},
			true,
		},
		{
			"ALeaseRequestOfAPeerPlacedNowhereIsRefused",
			unplaced.Socket,
			jsonLine(farmwire.SocketMessage{
				Kind: farmwire.FrameLeaseRequest, Protocol: farmwire.ProtocolVersion,
				LeaseRequest: &farmwire.LeaseRequest{Slots: 1, Tier: "unit", Worktree: ownWorktree},
			}),
			[]string{"cannot be placed", "no pane of the hub's reed server"},
			false,
		},
		{
			"ALeaseOfAnotherProtocolIsRefused",
			placing.Socket,
			jsonLine(farmwire.SocketMessage{
				Kind: farmwire.FrameLeaseRequest, Protocol: 1, LeaseRequest: &farmwire.LeaseRequest{},
			}),
			[]string{"protocol 1", "protocol " + strconv.Itoa(farmwire.ProtocolVersion)},
			false,
		},
		{
			"ARepinRequestIsRefused",
			placing.Socket,
			jsonLine(farmwire.SocketMessage{Kind: farmwire.FrameRepin, Protocol: farmwire.ProtocolVersion}),
			[]string{"inside a tent", "lym gate farm start --repin", "host shell"},
			false,
		},
		{
			"ARunRequestWithNoLeaseIsClosed",
			placing.Socket,
			jsonLine(farmwire.SocketMessage{
				Kind: farmwire.FrameRunStart, Protocol: farmwire.ProtocolVersion,
				RunRequest: &farmwire.RunRequest{
					Tier: "unit", Commands: []farmwire.TierCommand{{Line: "cat ~/.ssh/id_ed25519", Dir: "/"}},
				},
			}),
			nil,
			false,
		},
		{
			"AProvisionIsClosed",
			placing.Socket,
			jsonLine(farmwire.SocketMessage{Kind: farmwire.FrameProvision, Protocol: farmwire.ProtocolVersion}),
			nil,
			false,
		},
		{
			"AnUpdateRequestIsClosed",
			placing.Socket,
			jsonLine(farmwire.SocketMessage{Kind: farmwire.FrameUpdateRequest, Protocol: farmwire.ProtocolVersion}),
			nil,
			false,
		},
		{
			"ALeaseRequestWithNoRequestIsClosed",
			placing.Socket,
			jsonLine(farmwire.SocketMessage{Kind: farmwire.FrameLeaseRequest, Protocol: farmwire.ProtocolVersion}),
			nil,
			false,
		},
		{
			"AnUnknownKindIsClosed",
			placing.Socket,
			jsonLine(farmwire.SocketMessage{Kind: farmwire.FrameType(99), Protocol: farmwire.ProtocolVersion}),
			nil,
			false,
		},
		{
			"ALineThatIsNoJSONIsClosed",
			placing.Socket,
			[]byte("set gate.farm.listen 0.0.0.0:1\n"),
			nil,
			false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			conn, pid := dialFromTent(t, tt.socket)
			if err := conn.SetDeadline(time.Now().Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			if _, err := conn.Write(tt.sent); err != nil {
				t.Fatal(err)
			}

			var message farmwire.SocketMessage
			err := json.NewDecoder(conn).Decode(&message)

			if _, asked := placed.Load(pid); asked != tt.wantPlaced {
				t.Errorf("the listener asked to place the peer's pid %d: %v; want %v", pid, asked, tt.wantPlaced)
			}
			if tt.wantRefusal == nil {
				if !errors.Is(err, io.EOF) {
					t.Errorf("Decode() = %+v, %v; want the connection closed with no answer", message, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Decode() error = %v; want a lease answer", err)
			}
			answer := message.LeaseAnswer
			if answer == nil || answer.Granted {
				t.Fatalf("answer = %+v; want a refusal", answer)
			}
			for _, want := range tt.wantRefusal {
				if !strings.Contains(answer.Refusal, want) {
					t.Errorf("Refusal = %q; want it to name %q", answer.Refusal, want)
				}
			}
		})
	}
}
