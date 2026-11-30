// farm_test.go covers the parts of `lym gate farm` that need no hub and spawn nothing.

package gatecli

import (
	"bytes"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestEnsureFarmToken(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	path := filepath.Join(t.TempDir(), "farm", "token")
	want := bytes.Repeat([]byte{0xab}, 32)

	got, err := ensureFarmToken(path, bytes.NewReader(want))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("ensureFarmToken() = %x, %v; want %x", got, err, want)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != strings.Repeat("ab", 32) {
		t.Errorf("token file = %q, %v; want 64 hex digits of ab", data, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 && filepath.Separator == '/' {
		t.Errorf("token file mode = %o; want 600", mode)
	}

	again, err := ensureFarmToken(path, iotest.ErrReader(errors.New("a second token was drawn")))
	if err != nil || !bytes.Equal(again, want) {
		t.Errorf("second ensureFarmToken() = %x, %v; want %x", again, err, want)
	}

	if err := os.WriteFile(path, []byte("abab"), 0o600); err != nil {
		t.Fatal(err)
	}
	corrupt, err := ensureFarmToken(path, iotest.ErrReader(errors.New("a token was drawn over a corrupt file")))
	if corrupt != nil || err == nil || !strings.Contains(err.Error(), path+" holds no farm token; way forward: remove that file") {
		t.Errorf("ensureFarmToken() of a corrupt file = %x, %v; want a refusal naming the file to remove", corrupt, err)
	}
}

// A record naming a running process is not enough: the listener holds its lock while it runs.
func TestFarmStatusReadsALiveListenerByItsLock(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	location := &lymcwd.Location{HubPath: t.TempDir()}
	paths := farmPaths(location)
	record := farmlisten.State{PID: os.Getpid(), Address: "0.0.0.0:7", Farms: []farmlisten.Farm{{Machine: "septim"}}}
	if err := state.WriteJSON(paths.State, paths.State+".lock", record); err != nil {
		t.Fatal(err)
	}
	requireStatus := func(live bool, farms int) {
		t.Helper()
		status, err := farmStatus(location)
		if err != nil {
			t.Fatalf("farmStatus() error = %v", err)
		}
		if got := status["farms"].([]map[string]any); status["live"] != live || len(got) != farms {
			t.Errorf("farmStatus() = %v; want live %v with %d farms", status, live, farms)
		}
	}

	requireStatus(false, 0)

	held, err := lock.AcquireWriteLock(paths.Lock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { held.Release() })
	requireStatus(true, 1)
}

// listenPort opens a wildcard listener and returns it with its address.
func listenPort(t *testing.T) (net.Listener, string) {
	t.Helper()
	listener, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	return listener, net.JoinHostPort("0.0.0.0", strconv.Itoa(listener.Addr().(*net.TCPAddr).Port))
}

func TestPickListenAddress(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	bind := func(address string) (net.Listener, error) { return net.Listen("tcp", address) }
	noBind := func(address string) (net.Listener, error) {
		return nil, errors.New("a held address was bound: " + address)
	}
	freeListener, free := listenPort(t)
	freeListener.Close()
	_, taken := listenPort(t)
	tests := []struct {
		name        string
		written     string
		held        bool
		bind        func(string) (net.Listener, error)
		wantChanged bool
	}{
		{"Empty", "", false, bind, true},
		{"FreePortKept", free, false, bind, false},
		{"HeldByTheListenerKept", taken, true, noBind, false},
		{"PortTakenByAnother", taken, false, bind, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			address, changed, err := pickListenAddress(tt.written, tt.held, tt.bind)
			if err != nil || changed != tt.wantChanged {
				t.Fatalf("pickListenAddress(%q) = %q, %v, %v; want changed %v", tt.written, address, changed, err, tt.wantChanged)
			}
			if !tt.wantChanged {
				if address != tt.written {
					t.Errorf("pickListenAddress(%q) = %q; want it kept", tt.written, address)
				}
				return
			}
			host, port, err := net.SplitHostPort(address)
			if err != nil || host != "0.0.0.0" || port == "0" || address == tt.written {
				t.Errorf("pickListenAddress(%q) = %q; want 0.0.0.0 with a new port", tt.written, address)
			}
		})
	}
}

func TestWriteListenAddress(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dirs := configengine.Dirs{Anchor: t.TempDir(), Board: t.TempDir()}
	hubFile := configengine.ConfigFile(dirs.Board, configModule)
	if err := os.MkdirAll(filepath.Dir(hubFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hubFile, []byte(gateslot.ConfigTemplate()), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := writeListenAddress(dirs, "0.0.0.0:41234"); err != nil {
		t.Fatalf("writeListenAddress() error = %v", err)
	}

	cfg, err := gateslot.LoadConfig(dirs)
	if err != nil || cfg.Farm.Listen != "0.0.0.0:41234" {
		t.Errorf("LoadConfig().Farm.Listen = %q, %v; want 0.0.0.0:41234", cfg.Farm.Listen, err)
	}
	machineFile, _ := configengine.LayerFile(dirs, gateslot.ConfigSpec(), configengine.LayerMachine)
	data, err := os.ReadFile(machineFile)
	if err != nil || !strings.Contains(string(data), "0.0.0.0:41234") {
		t.Errorf("machine file = %q, %v; want it to hold the address", data, err)
	}
}

func TestRenderPairCommand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	ips := []string{"127.0.0.1", "::1"}
	for i := range 40 {
		ips = append(ips, "10.20.30."+strconv.Itoa(i+1))
	}
	candidates, err := farmCandidates(41000,
		func() (string, error) { return "neve", nil },
		func() ([]net.Addr, error) { return interfaceAddrs(ips...), nil })
	if err != nil {
		t.Fatal(err)
	}
	token := hex.EncodeToString(bytes.Repeat([]byte{0xcd}, 32))
	digest := strings.Repeat("e", 64)
	pairing := farmwire.Pairing{
		Hub: "ly", Token: token, SHA256: digest, HandshakeVersion: farmwire.HandshakeVersion,
		InstallDir: "/var/lib/lymfarm", Candidates: candidates,
	}

	command := renderPairCommand(pairing)

	const target = "wsl -d Ubuntu -u root -- bash /var/lib/lymfarm/start-ly"
	before, rest, opened := strings.Cut(command, "@'\n")
	program, after, closed := strings.Cut(rest, "\n'@ | wsl -d Ubuntu -u root -- bash\n")
	if !opened || !closed || before != "" {
		t.Fatalf("command = %q; want it to open by piping the install program into wsl", command)
	}
	if !strings.Contains(program, token) || !strings.Contains(program, digest) {
		t.Errorf("install program = %q; want the token and digest", program)
	}
	for _, secret := range append([]string{token, digest}, candidates...) {
		if strings.Contains(after, secret) {
			t.Errorf("command outside the piped program holds %q", secret)
		}
	}
	if !strings.Contains(after, "$target = '"+target+"'\n") || !strings.Contains(after, "$shortcut.Save()\n") {
		t.Errorf("command after the pipe = %q; want the shortcut created with target %q", after, target)
	}
	for _, line := range []string{
		"$shortcut.TargetPath = (Get-Command wsl.exe).Source",
		"$shortcut.Arguments = $target.Substring(4)",
	} {
		if !strings.Contains(after, line+"\n") {
			t.Errorf("command after the pipe = %q; want the line %q", after, line)
		}
	}
	if !strings.HasSuffix(after, "\n"+target) {
		t.Errorf("command ends %q; want the run of %q", after, target)
	}
	for _, loopback := range []string{"127.0.0.1", "[::1]"} {
		if strings.Contains(command, loopback) {
			t.Errorf("command names the loopback address %s", loopback)
		}
	}
}

// interfaceAddrs returns the interface addresses of the IP texts.
func interfaceAddrs(ips ...string) []net.Addr {
	addrs := make([]net.Addr, len(ips))
	for i, ip := range ips {
		addrs[i] = &net.IPNet{IP: net.ParseIP(ip), Mask: net.CIDRMask(8, 32)}
	}
	return addrs
}

func TestFarmCandidates(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	listFailure := errors.New("no interfaces")
	tests := []struct {
		name    string
		addrs   []net.Addr
		listErr error
		want    []string
	}{
		{
			"LANAndLoopback", interfaceAddrs("127.0.0.1", "192.168.1.5", "::1", "fd00::2"), nil,
			[]string{"neve:41000", "192.168.1.5:41000", "[fd00::2]:41000"},
		},
		{"LoopbackOnly", interfaceAddrs("127.0.0.1", "127.0.1.1", "::1"), nil, []string{"neve:41000"}},
		{"ListingFails", nil, listFailure, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := farmCandidates(41000,
				func() (string, error) { return "neve", nil },
				func() ([]net.Addr, error) { return tt.addrs, tt.listErr })
			if !errors.Is(err, tt.listErr) {
				t.Errorf("farmCandidates() error = %v; want %v", err, tt.listErr)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("farmCandidates() = %q; want %q", got, tt.want)
			}
		})
	}
}
