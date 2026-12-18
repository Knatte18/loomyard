// sshd_integration_linux_test.go holds a peer's SSH login to its forced command and ports under a real sshd.

package farmserve_test

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/spawn"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/farmstart"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// sshBound bounds one ssh run against the container.
const sshBound = time.Minute

// loginMachine returns the peer directories of a machine of its own that trusts the tests' release key.
func loginMachine(t *testing.T) peerengine.Dirs {
	t.Helper()
	keys := t.TempDir()
	release := lymrelease.Dirs{State: keys, Credential: filepath.Join(keys, netdirs.CredentialDirName)}
	netkit.OwnKey(t, lymrelease.Machine{Dirs: release}, netkit.Signer(1))
	return peerengine.Dirs{Release: release, State: t.TempDir()}
}

// loginOffer returns the offer the machine name of dirs makes to the farm, which makes its key for the farm.
func loginOffer(t *testing.T, dirs peerengine.Dirs, name string) string {
	t.Helper()
	token, err := peerengine.MakeOffer(dirs, peerengine.OfferRequest{Machine: name, Peer: testMachine, Mode: peerengine.ModeNone})
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestAPeersLoginIsHeldToItsForcedCommandAndPorts(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()

	const (
		destination = "ssh://" + netdirs.FarmUserName + "@farm.test:2222"
		hubOne      = "git@example.com:org/one.git"
		hubTwo      = "git@example.com:org/two.git"
	)
	farm := loginMachine(t)
	farm.PolicyFile = filepath.Join(t.TempDir(), "policy.json")
	// The setup script is written only beside a lym to install, and the test never runs the script.
	farm.Lym = "/unused/lym"
	if _, err := peerengine.MakeOffer(farm, peerengine.OfferRequest{
		Machine: testMachine, Peer: "alpha", SSH: destination, Mode: peerengine.ModeFarmUser, FarmUser: true,
	}); err != nil {
		t.Fatal(err)
	}
	alpha := loginMachine(t)
	if _, _, err := peerengine.Approve(farm, peerengine.Approval{
		Machine: testMachine, Peer: "alpha", Token: loginOffer(t, alpha, "alpha"), Hubs: []string{hubOne, hubTwo}, FarmUser: true,
	}); err != nil {
		t.Fatal(err)
	}
	stranger := loginMachine(t)
	loginOffer(t, stranger, "stranger")

	keys, settings, loginScript := farmkit.SetupSSHD(t, farm)
	server := farmstart.StartSSHD(t, farmstart.SSHD{
		AuthorizedKeys: keys,
		Settings:       settings,
		Login:          loginScript,
		Files:          map[string]string{"policy.json": farm.PolicyFile},
		EntryFlags:     []string{"-test-root", "/tmp", "-test-policy", "/opt/lymnet-test/policy.json"},
	})
	knownHosts := filepath.Join(t.TempDir(), "known_hosts")
	login := func(ctx context.Context, machine peerengine.Dirs, options []string, words ...string) *exec.Cmd {
		options = append([]string{
			"-F", "none", "-o", "ProxyCommand=" + server.ProxyCommand(), "-o", "UserKnownHostsFile=" + knownHosts,
		}, options...)
		return peerengine.SSHCommand(ctx, machine.KeyPath(testMachine), destination, options, words...)
	}
	run := func(machine peerengine.Dirs, options []string, words ...string) (stdout, stderr string, code int) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), sshBound)
		defer cancel()
		cmd := login(ctx, machine, options, words...)
		var out, errs strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &errs
		var exit *exec.ExitError
		if err := spawn.Run(cmd, "ssh"); err != nil && !errors.As(err, &exit) {
			t.Fatal(err)
		}
		return out.String(), errs.String(), cmd.ProcessState.ExitCode()
	}

	stdout, stderr, code := run(alpha, nil, peerengine.EntryPort, hubOne)
	if code != 0 || stdout != "42100\n" {
		t.Fatalf("port = exit %d, stdout %q, stderr %q; want exit 0 printing 42100", code, stdout, stderr)
	}

	stdout, stderr, code = run(alpha, nil, "echo", "ran")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "is none of") {
		t.Errorf("a shell command = exit %d, stdout %q, stderr %q; want the entry's refusal and no output", code, stdout, stderr)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = io.WriteString(conn, "from the host\n")
	}()
	// forwardOptions ask for a reverse forward of port to the listener, and end the session when sshd denies it.
	forwardOptions := func(port int) []string {
		return []string{"-o", "ExitOnForwardFailure=yes", "-R", "localhost:" + strconv.Itoa(port) + ":" + listener.Addr().String()}
	}

	ctx, cancel := context.WithTimeout(context.Background(), sshBound)
	defer cancel()
	forward := login(ctx, alpha, forwardOptions(42101), peerengine.EntryForward)
	var forwardErrors strings.Builder
	forward.Stderr = &forwardErrors
	stdin, err := forward.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	ready, err := forward.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := spawn.Start(forward, "ssh forward"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stdin.Close()
		_ = spawn.Wait(forward, "ssh forward")
	})
	line, err := bufio.NewReader(ready).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != farmwire.ForwardReadyLine {
		t.Fatalf("forward's first line = %q, error %v; want %q", line, err, farmwire.ForwardReadyLine)
	}
	conn, err := server.Dial("127.0.0.1:42101")
	if err != nil {
		t.Fatalf("Dial() of the forwarded port error = %v", err)
	}
	defer conn.Close()
	if err := conn.SetReadDeadline(time.Now().Add(sshBound)); err != nil {
		t.Fatal(err)
	}
	if received, err := bufio.NewReader(conn).ReadString('\n'); received != "from the host\n" {
		t.Errorf("the forwarded port answered %q, error %v; want the host listener's line", received, err)
	}

	stdout, stderr, code = run(alpha, forwardOptions(42102), peerengine.EntryForward)
	if code != 255 || stdout != "" {
		t.Errorf("forward of an unapproved port = exit %d, stdout %q, stderr %q; want ssh's exit 255", code, stdout, stderr)
	}

	stdout, stderr, code = run(stranger, nil, peerengine.EntryPort, hubOne)
	if code != 255 || !strings.Contains(stderr, "Permission denied") {
		t.Errorf("an unnamed key = exit %d, stdout %q, stderr %q; want ssh's refusal of the key", code, stdout, stderr)
	}
}
