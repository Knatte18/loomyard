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

// joinLoginFarm joins the farm machine of farm to run tier runs for every linked sender.
func joinLoginFarm(t *testing.T, farm peerengine.Dirs) {
	t.Helper()
	join := peerengine.JoinRequest{FarmFor: &peerengine.FarmFor{All: true}, FarmUser: true}
	if _, err := peerengine.Join(farm, join); err != nil {
		t.Fatal(err)
	}
}

// loginWord returns what the machine name of dirs says of itself to the farm, naming origins as its hubs.
// It makes the machine's key for the farm.
func loginWord(t *testing.T, dirs peerengine.Dirs, name string, origins ...string) peerengine.Offer {
	t.Helper()
	request := peerengine.OfferRequest{Machine: name, Peer: testMachine, Mode: peerengine.ModeNone}
	for _, origin := range origins {
		request.Hubs = append(request.Hubs, peerengine.OfferHub{Origin: origin})
	}
	word, err := peerengine.BuildOffer(dirs, request)
	if err != nil {
		t.Fatal(err)
	}
	return word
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
	joinLoginFarm(t, farm)
	alpha := loginMachine(t)
	farmkit.LinkPeer(t, farm, true, loginWord(t, alpha, "alpha", hubOne, hubTwo))
	stranger := loginMachine(t)
	loginWord(t, stranger, "stranger")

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

	// The forced command serves the entry's words and runs no shell command.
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
		t.Errorf("forward of an unpinned port = exit %d, stdout %q, stderr %q; want ssh's exit 255", code, stdout, stderr)
	}

	stdout, stderr, code = run(stranger, nil, peerengine.EntryPort, hubOne)
	if code != 255 || !strings.Contains(stderr, "Permission denied") {
		t.Errorf("an unnamed key = exit %d, stdout %q, stderr %q; want ssh's refusal of the key", code, stdout, stderr)
	}

	// Each of the drop-in's Match User block and the wrapper's user check refuses this login alone.
	stdout, stderr, code = runTo("ssh://nobody@farm.test:2222", alpha, nil, peerengine.EntryPort, hubOne)
	if code != 255 || !strings.Contains(stderr, "Permission denied") {
		t.Errorf("the linked key as another account = exit %d, stdout %q, stderr %q; want ssh's refusal of the key", code, stdout, stderr)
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
	joinLoginFarm(t, farm)
	setupRecord := fmt.Sprintf(`{"revision":%d,"boot":"boot-0","port":"2222"}`, peerengine.KeysDropInRevision)
	if err := os.WriteFile(filepath.Join(farm.SetupRecordDir, netdirs.PeerSetupRecordName), []byte(setupRecord), 0o600); err != nil {
		t.Fatal(err)
	}

	// link links peer, the machine of machine, which names hubs, and returns the ports pinned for it.
	link := func(peer string, machine peerengine.Dirs, hubs ...string) []int {
		t.Helper()
		farmkit.LinkPeer(t, farm, true, loginWord(t, machine, peer, hubs...))
		record, err := peerengine.ReadRecord(farm)
		if err != nil {
			t.Fatal(err)
		}
		var ports []int
		for _, linked := range record.Peers {
			if linked.Name != peer {
				continue
			}
			for _, hub := range linked.Hubs {
				ports = append(ports, hub.Port)
			}
		}
		return ports
	}
	alpha := loginMachine(t)
	if ports := link("alpha", alpha, hubOne); !slices.Equal(ports, []int{42100}) {
		t.Fatalf("alpha's ports = %v; want [42100]", ports)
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
	holdPort(alpha, 42100)
	if _, _, err := peerengine.ForgetPeer(farm, "alpha", true); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), sshBound)
	defer cancel()
	cmd := login(ctx, alpha, nil, peerengine.EntryPort, hubOne)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	var exit *exec.ExitError
	if err := spawn.Run(cmd, "ssh"); err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	if code := cmd.ProcessState.ExitCode(); code != 255 || !strings.Contains(stderr.String(), "Permission denied") {
		t.Errorf("a login with the forgotten key = exit %d, stderr %q; want ssh's refusal of the key", code, stderr.String())
	}
	if err := reach(42100); err != nil {
		t.Errorf("alpha's held forward after the forget: %v; want it to carry still", err)
	}
	if ports := link("gamma", loginMachine(t), hubOne); !slices.Equal(ports, []int{42101}) {
		t.Errorf("gamma's ports = %v; want [42101], not alpha's parked one", ports)
	}
}
