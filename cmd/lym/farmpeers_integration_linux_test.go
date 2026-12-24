// farmpeers_integration_linux_test.go has two peer services carry farm connections over a real sshd.
// One machine alone holds a login, and the forced command of that login is the built lym's own.

package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
	"github.com/Knatte18/lymnet/spawn"
	"github.com/Knatte18/lymnet/tailnet"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/farmstart"
	"github.com/Knatte18/lymnet/testkit/netkit"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

const (
	// farmPeersBound bounds each wait of the flow, a login among them.
	farmPeersBound = time.Minute
	// loginDestination is the login of the machine that accepts one, whose user is root in the sshd's container.
	loginDestination = "ssh://root@beta.test:2222"
	// loginDir is the container's directory of the machine that accepts the login.
	loginDir = "/beta"
	// loginLymDir is the container's directory of the built lym.
	loginLymDir = "/beta-lym"
)

// farmEnd is a peerservice.FarmEnd that serves each connection on a pipe with its function.
type farmEnd func(conn net.Conn, pairing farmwire.Pairing)

// ConnectFarm implements peerservice.FarmEnd.
func (e farmEnd) ConnectFarm(_ context.Context, pairing farmwire.Pairing) (net.Conn, error) {
	near, far := net.Pipe()
	go func() {
		defer far.Close()
		e(far, pairing)
	}()
	return near, nil
}

// listenerEnd returns the end of a hub's listener.
// It sends word on each connection and hands the line that comes back to answers.
func listenerEnd(word string, answers chan<- string) farmEnd {
	return func(conn net.Conn, _ farmwire.Pairing) {
		if _, err := fmt.Fprintln(conn, word); err != nil {
			return
		}
		answer, err := bufio.NewReader(conn).ReadString('\n')
		if err != nil {
			return
		}
		select {
		case answers <- strings.TrimSpace(answer):
		default:
		}
		// The connection stays open until its other end closes.
		_, _ = io.Copy(io.Discard, conn)
	}
}

// serverEnd returns the end of a farm server.
// It answers the line of each connection with name, the line and the pairing it was handed.
func serverEnd(name string) farmEnd {
	return func(conn net.Conn, pairing farmwire.Pairing) {
		word, err := bufio.NewReader(conn).ReadString('\n')
		if err != nil {
			return
		}
		_, err = fmt.Fprintln(conn, serverAnswer(name, strings.TrimSpace(word), pairing.Peer, pairing.Origin, pairing.Token))
		if err == nil {
			_, _ = io.Copy(io.Discard, conn)
		}
	}
}

// serverAnswer returns the line the farm server called name answers word with for the hub of origin that peer sends.
func serverAnswer(name, word, peer, origin, token string) string {
	return fmt.Sprintf("%s got %q of %s from %s with token %s", name, word, origin, peer, token)
}

// hubsWithListener is a HubFacts that gives each hub of its reader a token and a stand-in for its listener.
type hubsWithListener struct {
	reader   peerservice.HubFacts
	token    string
	listener peerservice.FarmEnd
}

// Hubs implements peerservice.HubFacts.
func (f hubsWithListener) Hubs() ([]peerservice.Hub, error) {
	hubs, err := f.reader.Hubs()
	for i := range hubs {
		hubs[i].Token, hubs[i].Listener = f.token, f.listener
	}
	return hubs, err
}

// fixedHubs is a HubFacts that always answers with its hubs.
type fixedHubs []peerservice.Hub

// Hubs implements peerservice.HubFacts.
func (h fixedHubs) Hubs() ([]peerservice.Hub, error) { return slices.Clone(h), nil }

// joinedMachine returns the peer directories of a machine under base that joined to send and to run tier runs.
func joinedMachine(t *testing.T, base string) peerengine.Dirs {
	t.Helper()
	dirs := peerengine.UserDirs(filepath.Join(base, "lym"))
	dirs.PolicyFile, dirs.SetupRecordDir = filepath.Join(base, "policy.json"), filepath.Join(base, "setup")
	for _, dir := range []string{dirs.Release.Credential, filepath.Dir(dirs.RecordPath())} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := lymrelease.StoreKey(dirs.Release, netkit.Signer(1)); err != nil {
		t.Fatal(err)
	}
	send := true
	if _, err := peerengine.Join(dirs, peerengine.JoinRequest{Send: &send, FarmFor: &peerengine.FarmFor{All: true}}); err != nil {
		t.Fatal(err)
	}
	return dirs
}

// admitOverLogin records the machine called name in dirs as a peer linked by link.
// far holds that machine's directories, and own is the name of the machine of dirs.
func admitOverLogin(t *testing.T, dirs peerengine.Dirs, own string, far peerengine.Dirs, name string, link peerengine.SSHLink) {
	t.Helper()
	key, err := peerengine.DiscoveryKey(far, own, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	learned, err := peerengine.AdmitPeer(dirs, peerengine.Offer{Machine: name, PublicKey: key}, link, false)
	if err != nil || learned.Verdict != peerengine.LearnAdmitted {
		t.Fatalf("AdmitPeer(%s) = %+v, %v; want it admitted", name, learned, err)
	}
}

// recordedHub makes a hub of origin that names beta as its farm peer, and records it under stateDir.
func recordedHub(t *testing.T, stateDir, origin string, farmEnabled bool) {
	t.Helper()
	hub := hubforge.NewHub(t, ".")
	gitkit.Git(t, hub.PrimeWorktree(), "remote", "set-url", "origin", origin)
	for _, setting := range []struct {
		layer      configengine.Layer
		key, value string
	}{
		{configengine.LayerDefault, "scoper", "go"},
		{configengine.LayerDefault, gateslot.FarmEnabledKey, fmt.Sprint(farmEnabled)},
		{configengine.LayerMachine, gateslot.FarmPeersKey, "[beta]"},
	} {
		pairs := []yamlengine.KV{{Key: setting.key, Value: setting.value}}
		if _, err := configengine.Set(fabricengine.ConfigDirs(hub.Location), gateslot.ConfigSpec(), setting.layer, pairs); err != nil {
			t.Fatal(err)
		}
	}
	records, err := hubregistry.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := records.Record(hubregistry.Entry{HubPath: hub.Path, Shortname: hubforge.TestShortname, RecordedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
}

// runPeerService runs service, on a machine with no tailnet, until the test ends.
// It returns once the service listens for logins.
func runPeerService(t *testing.T, service *peerservice.Discovery) {
	t.Helper()
	listening := make(chan struct{})
	listens := sync.OnceFunc(func() { close(listening) })
	service.Status = func(context.Context) (tailnet.Status, error) { return tailnet.Status{}, tailnet.ErrNoTailscale }
	// The service asks for its first timer once it listens.
	service.After = func(wait time.Duration) <-chan time.Time {
		listens()
		return time.After(wait)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- service.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run() = %v; want nil once its context ends", err)
		}
	})
	select {
	case <-listening:
	case <-time.After(farmPeersBound):
		t.Fatalf("the peer service of %s did not start", service.Machine)
	}
}

// Not parallel: the service runs the ssh of PATH, which the test replaces.
func TestFarmConnectionsCrossBothWaysOverOneLogin(t *testing.T) {
	tiergate.Require(t, 1)

	const (
		sentHub  = "https://example.invalid/alpha.git"
		farmOff  = "https://example.invalid/farm-off.git"
		askedHub = "https://example.invalid/beta.git"
	)
	alphaToken, betaToken := strings.Repeat("a1", 32), strings.Repeat("b2", 32)

	alpha := joinedMachine(t, t.TempDir())
	recordedHub(t, alpha.State, sentHub, true)
	recordedHub(t, alpha.State, farmOff, false)

	// Beta's link socket and authorized keys file show in the container of the sshd that guards its login.
	betaBase := farmkit.ShortDir(t)
	beta := joinedMachine(t, betaBase)
	beta.AuthorizedKeys = filepath.Join(betaBase, "authorized_keys")
	beta.Lym = loginDir + "/login"
	built := lymbin.Build(t)
	login := "#!/bin/sh\nLYM_STATE_HOME=" + loginDir + "\nexport LYM_STATE_HOME\nexec " +
		filepath.Join(loginLymDir, filepath.Base(built)) + ` "$@"` + "\n"
	if err := os.WriteFile(filepath.Join(betaBase, "login"), []byte(login), 0o755); err != nil {
		t.Fatal(err)
	}
	admitOverLogin(t, alpha, "alpha", beta, "beta", peerengine.SSHLink{Destination: loginDestination})
	admitOverLogin(t, beta, "beta", alpha, "alpha", peerengine.SSHLink{Admitted: true})
	server := farmstart.StartSSHD(t, farmstart.SSHD{
		Settings: "Port 2222\nAuthorizedKeysFile " + loginDir + "/authorized_keys\n",
		Binds:    map[string]string{loginDir: betaBase, loginLymDir: filepath.Dir(built)},
	})

	// The service runs ssh with its own options, so the way into the container comes from ssh's configuration file.
	realSSH, err := exec.LookPath(peerengine.SSHProgram)
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	config := filepath.Join(bin, "ssh_config")
	if err := os.WriteFile(config, []byte("ProxyCommand "+server.ProxyCommand()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wrapper := "#!/bin/sh\nexec '" + realSSH + "' -F '" + config + `' "$@"` + "\n"
	if err := os.WriteFile(filepath.Join(bin, peerengine.SSHProgram), []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	// A first login confirms the host key, as the operator does, and finds that the key runs no command of its own.
	ctx, cancel := context.WithTimeout(context.Background(), farmPeersBound)
	defer cancel()
	first := peerengine.SSHCommand(ctx, alpha.KeyPath("beta"), loginDestination,
		[]string{"-o", "UserKnownHostsFile=" + alpha.HostKeyPath("beta")}, "echo", "ran")
	var said strings.Builder
	first.Stdout, first.Stderr = &said, &said
	if err := spawn.Run(first, "ssh"); err == nil || !strings.Contains(said.String(), "is not one this verb serves") {
		t.Fatalf("ssh with another command = %v, output %q; want the command refused by lym", err, said.String())
	}

	fromBeta, fromAlpha := make(chan string, 1), make(chan string, 1)
	runPeerService(t, &peerservice.Discovery{
		Dirs: beta, Machine: "beta", Operator: "root", FarmServer: serverEnd("beta"),
		Facts: fixedHubs{{
			Origin: askedHub, Peers: []string{"alpha"}, Name: "be", Row: "go", Token: betaToken, Listener: listenerEnd("run two", fromAlpha),
		}},
	})
	runPeerService(t, &peerservice.Discovery{
		Dirs: alpha, Machine: "alpha", Operator: "operator", FarmServer: serverEnd("alpha"),
		Facts: hubsWithListener{
			reader: hubFactsReader{State: func() (string, error) { return alpha.State, nil }},
			token:  alphaToken, listener: listenerEnd("run one", fromBeta),
		},
	})

	for _, crossing := range []struct {
		name    string
		answers <-chan string
		want    string
	}{
		{"from the machine that logs in", fromBeta, serverAnswer("beta", "run one", "alpha", sentHub, alphaToken)},
		{"to the machine that logs in", fromAlpha, serverAnswer("alpha", "run two", "beta", askedHub, betaToken)},
	} {
		select {
		case got := <-crossing.answers:
			if got != crossing.want {
				t.Errorf("the farm connection %s answered %q; want %q", crossing.name, got, crossing.want)
			}
		case <-time.After(farmPeersBound):
			t.Errorf("no farm connection passed %s", crossing.name)
		}
	}

	record, err := peerengine.ReadRecord(beta)
	if err != nil {
		t.Fatal(err)
	}
	var named []string
	for _, peer := range record.Peers {
		for _, hub := range peer.Hubs {
			named = append(named, hub.Origin)
		}
	}
	if !slices.Equal(named, []string{sentHub}) {
		t.Errorf("the hubs alpha named to beta = %q; want %q alone, since the other hub's farm is off", named, sentHub)
	}
}
