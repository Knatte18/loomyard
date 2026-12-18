// sshd_integration_linux_test.go holds a peer's SSH login to its forced command and ports under a real sshd.
// It also keeps the ports of a forward that outlives its key parked.

package farmserve_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
	// The peer setup script is written beside a lym to install, and the test never runs the script.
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

	if _, err := peerengine.WriteRootSteps(farm, peerengine.RootSteps{Port: "2222", FarmUser: true}); err != nil {
		t.Fatal(err)
	}
	settings, keysCommand, loginScript := farmkit.SetupSSHD(t, farm)
	// The farm user's authorized keys stay empty: sshd asks the keys command, which sshd runs as the farm user.
	// The keys mode refuses to run as root, so every login below also holds that sshd runs it as that user.
	server := farmstart.StartSSHD(t, farmstart.SSHD{
		Settings:    settings,
		KeysCommand: keysCommand,
		Login:       loginScript,
		Files:       map[string]string{"policy.json": farm.PolicyFile},
		EntryFlags:  []string{"-test-root", "/tmp", "-test-policy", "/opt/lymnet-test/policy.json"},
	})
	knownHosts := filepath.Join(t.TempDir(), "known_hosts")
	loginTo := func(ctx context.Context, destination string, machine peerengine.Dirs, options []string, words ...string) *exec.Cmd {
		options = append([]string{
			"-F", "none", "-o", "ProxyCommand=" + server.ProxyCommand(), "-o", "UserKnownHostsFile=" + knownHosts,
		}, options...)
		return peerengine.SSHCommand(ctx, machine.KeyPath(testMachine), destination, options, words...)
	}
	login := func(ctx context.Context, machine peerengine.Dirs, options []string, words ...string) *exec.Cmd {
		return loginTo(ctx, destination, machine, options, words...)
	}
	runTo := func(destination string, machine peerengine.Dirs, options []string, words ...string) (stdout, stderr string, code int) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), sshBound)
		defer cancel()
		cmd := loginTo(ctx, destination, machine, options, words...)
		var out, errs strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &errs
		var exit *exec.ExitError
		if err := spawn.Run(cmd, "ssh"); err != nil && !errors.As(err, &exit) {
			t.Fatal(err)
		}
		return out.String(), errs.String(), cmd.ProcessState.ExitCode()
	}
	run := func(machine peerengine.Dirs, options []string, words ...string) (stdout, stderr string, code int) {
		t.Helper()
		return runTo(destination, machine, options, words...)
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

	// Each of the drop-in's Match User block and the wrapper's user check refuses this login alone.
	stdout, stderr, code = runTo("ssh://nobody@farm.test:2222", alpha, nil, peerengine.EntryPort, hubOne)
	if code != 255 || !strings.Contains(stderr, "Permission denied") {
		t.Errorf("the approved key as another account = exit %d, stdout %q, stderr %q; want ssh's refusal of the key", code, stdout, stderr)
	}
}

func TestARevokedKeysHeldForwardKeepsItsPortsParked(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()

	const (
		destination  = "ssh://" + netdirs.FarmUserName + "@farm.test:2222"
		hubOne       = "git@example.com:org/one.git"
		hubTwo       = "git@example.com:org/two.git"
		policyMount  = "/opt/lymnet-test/policy"
		listenerLine = "from the host\n"
	)
	farm := loginMachine(t)
	policyDir := t.TempDir()
	// The farm user reads the policy through the bound directory.
	if err := os.Chmod(policyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	farm.PolicyFile = filepath.Join(policyDir, "policy.json")
	// The peer setup script is written beside a lym to install, and the test never runs the script.
	farm.Lym = "/unused/lym"
	farm.BootIDFile = filepath.Join(t.TempDir(), "boot_id")
	if err := os.WriteFile(farm.BootIDFile, []byte("boot-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	farm.SetupRecordDir = t.TempDir()
	setupRecord := fmt.Sprintf(`{"revision":%d,"boot":"boot-0","port":"2222"}`, peerengine.KeysDropInRevision)
	if err := os.WriteFile(filepath.Join(farm.SetupRecordDir, netdirs.PeerSetupRecordName), []byte(setupRecord), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := peerengine.MakeOffer(farm, peerengine.OfferRequest{
		Machine: testMachine, Peer: "alpha", SSH: destination, Mode: peerengine.ModeFarmUser, FarmUser: true,
	}); err != nil {
		t.Fatal(err)
	}

	// approve approves peer for hubs from the offer of machine and returns the ports pinned for it.
	approve := func(peer string, machine peerengine.Dirs, hubs ...string) []int {
		t.Helper()
		record, _, err := peerengine.Approve(farm, peerengine.Approval{
			Machine: testMachine, Peer: peer, Token: loginOffer(t, machine, peer), Hubs: hubs, FarmUser: true,
		})
		if err != nil {
			t.Fatalf("Approve(%s) error = %v", peer, err)
		}
		var ports []int
		for _, approved := range record.Peers {
			if approved.Name != peer {
				continue
			}
			for _, hub := range approved.Hubs {
				ports = append(ports, hub.Port)
			}
		}
		return ports
	}
	alpha, beta := loginMachine(t), loginMachine(t)
	if ports := approve("alpha", alpha, hubOne, hubTwo); !slices.Equal(ports, []int{42100, 42101}) {
		t.Fatalf("alpha's ports = %v; want [42100 42101]", ports)
	}
	if ports := approve("beta", beta, hubOne); !slices.Equal(ports, []int{42102}) {
		t.Fatalf("beta's ports = %v; want [42102]", ports)
	}

	if _, err := peerengine.WriteRootSteps(farm, peerengine.RootSteps{Port: "2222", FarmUser: true}); err != nil {
		t.Fatal(err)
	}
	settings, keysCommand, loginScript := farmkit.SetupSSHD(t, farm)
	server := farmstart.StartSSHD(t, farmstart.SSHD{
		Settings:    settings,
		KeysCommand: keysCommand,
		Login:       loginScript,
		Binds:       map[string]string{policyMount: policyDir},
		EntryFlags:  []string{"-test-root", "/tmp", "-test-policy", policyMount + "/policy.json"},
	})
	knownHosts := filepath.Join(t.TempDir(), "known_hosts")
	login := func(ctx context.Context, machine peerengine.Dirs, options []string, words ...string) *exec.Cmd {
		options = append([]string{
			"-F", "none", "-o", "ProxyCommand=" + server.ProxyCommand(), "-o", "UserKnownHostsFile=" + knownHosts,
		}, options...)
		return peerengine.SSHCommand(ctx, machine.KeyPath(testMachine), destination, options, words...)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_, _ = io.WriteString(conn, listenerLine)
			conn.Close()
		}
	}()

	// reach reports why a connection to port of the container does not end at the listener, nil when it does.
	reach := func(port int) error {
		conn, err := server.Dial("127.0.0.1:" + strconv.Itoa(port))
		if err != nil {
			return err
		}
		defer conn.Close()
		if err := conn.SetReadDeadline(time.Now().Add(sshBound)); err != nil {
			return err
		}
		if received, err := bufio.NewReader(conn).ReadString('\n'); received != listenerLine {
			return fmt.Errorf("port %d answered %q, error %v", port, received, err)
		}
		return nil
	}
	// holdPort keeps an `ssh -N -R` of port to the listener open until the test ends, and returns once it carries.
	// Such a connection opens no session, so sshd runs no forced command for it.
	holdPort := func(machine peerengine.Dirs, port int) {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		cmd := login(ctx, machine, []string{
			"-N", "-o", "ExitOnForwardFailure=yes", "-R", "localhost:" + strconv.Itoa(port) + ":" + listener.Addr().String(),
		})
		var stderr strings.Builder
		cmd.Stderr = &stderr
		if err := spawn.Start(cmd, "ssh held forward"); err != nil {
			cancel()
			t.Fatal(err)
		}
		exited := make(chan struct{})
		go func() {
			defer close(exited)
			_ = spawn.Wait(cmd, "ssh held forward")
		}()
		t.Cleanup(func() {
			cancel()
			<-exited
		})
		deadline := time.After(sshBound)
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			err := reach(port)
			if err == nil {
				return
			}
			select {
			case <-exited:
				t.Fatalf("the forward of port %d ended: %s", port, stderr.String())
			case <-deadline:
				t.Fatalf("the forward of port %d never carried: %v", port, err)
			case <-tick.C:
			}
		}
	}
	wantRefusedKey := func(name string, machine peerengine.Dirs) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), sshBound)
		defer cancel()
		cmd := login(ctx, machine, nil, peerengine.EntryPort, hubOne)
		var stderr strings.Builder
		cmd.Stderr = &stderr
		var exit *exec.ExitError
		if err := spawn.Run(cmd, "ssh"); err != nil && !errors.As(err, &exit) {
			t.Fatal(err)
		}
		if code := cmd.ProcessState.ExitCode(); code != 255 || !strings.Contains(stderr.String(), "Permission denied") {
			t.Errorf("a login with %s = exit %d, stderr %q; want ssh's refusal of the key", name, code, stderr.String())
		}
	}

	holdPort(alpha, 42100)
	if ports := approve("alpha", loginMachine(t), hubOne, hubTwo); !slices.Equal(ports, []int{42103, 42104}) {
		t.Errorf("alpha's ports after its key change = %v; want [42103 42104]", ports)
	}
	wantRefusedKey("alpha's old key", alpha)
	if err := reach(42100); err != nil {
		t.Errorf("alpha's held forward after its key change: %v; want it to carry still", err)
	}

	holdPort(beta, 42102)
	if _, _, err := peerengine.Revoke(farm, "beta", true); err != nil {
		t.Fatal(err)
	}
	wantRefusedKey("beta's revoked key", beta)
	if err := reach(42102); err != nil {
		t.Errorf("beta's held forward after its revoke: %v; want it to carry still", err)
	}
	if ports := approve("gamma", loginMachine(t), hubOne); !slices.Equal(ports, []int{42105}) {
		t.Errorf("gamma's ports = %v; want [42105], none of beta's or alpha's old ones", ports)
	}
}
