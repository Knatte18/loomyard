// farm_test.go covers the parts of `lym gate farm` that need no hub and spawn nothing.

package gatecli

import (
	"bytes"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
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
// The listener here runs in the test's process, which goes on after the listener ends.
func TestFarmStatusReadsALiveListenerByItsLock(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// below are directories under the hub, which can push the socket path past its limit.
		below string
		// socketCause is what the socket cause names; empty means the socket listens.
		socketCause string
		// reason is what the reason of the running listener names.
		reason string
	}{
		{"ASocketThatListens", "h", "", "no farm is connected"},
		{"ASocketPathPastTheLimit", strings.Repeat("d", 108), "hub path", "hub path"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir, err := lymtemp.MkdirTemp("h")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.RemoveAll(dir); err != nil {
					t.Errorf("remove the hub directory: %v", err)
				}
			})
			location := &lymcwd.Location{HubPath: filepath.Join(dir, tt.below)}
			var opts farmlisten.Options
			var stop func()
			// status is the farm object, with up, reason and socket_cause checked and taken out.
			status := func(reason string) map[string]any {
				t.Helper()
				got, err := farmStatus(location)
				if err != nil {
					t.Fatalf("farmStatus() error = %v", err)
				}
				gotReason, _ := got["reason"].(string)
				cause, _ := got["socket_cause"].(string)
				if got["up"] != false || !strings.Contains(gotReason, reason) || !strings.Contains(cause, tt.socketCause) || (tt.socketCause == "" && cause != "") {
					t.Errorf("farmStatus() = %v; want it down for %q with a socket cause naming %q", got, reason, tt.socketCause)
				}
				delete(got, "up")
				delete(got, "reason")
				delete(got, "socket_cause")
				return got
			}
			opts, stop = farmkit.StartOnFreePort(t, farmPaths(location))
			want := map[string]any{"address": opts.Addr, "live": true, "farms": []map[string]any{}}
			if got := status(tt.reason); !reflect.DeepEqual(got, want) {
				t.Errorf("farmStatus() of a running listener = %v; want %v", got, want)
			}

			stop()

			want["live"] = false
			if got := status("next `lym gate test` call"); !reflect.DeepEqual(got, want) {
				t.Errorf("farmStatus() of an ended listener = %v; want %v", got, want)
			}
		})
	}
}

func TestFarmStatusNamesTheHoldOfTheFarmsQueue(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		hold string
	}{
		{"AQueueReportWithAHold", "trim: the caches hold 9000 MB, over their bound of 8192 MB"},
		{"AQueueReportWithNoHold", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir, err := lymtemp.MkdirTemp("h")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.RemoveAll(dir); err != nil {
					t.Errorf("remove the hub directory: %v", err)
				}
			})
			location := &lymcwd.Location{HubPath: filepath.Join(dir, "h")}
			paths := farmPaths(location)
			farmkit.StartOnFreePort(t, paths)
			record, found, err := farmlisten.ReadState(paths)
			if err != nil || !found {
				t.Fatalf("ReadState() = %v, %v; want the listener's record", found, err)
			}
			// The listener rewrites its record only when a farm connects or its queue changes, which no farm does here.
			record.Farms = []farmlisten.Farm{{Machine: "farm-one", Protocol: farmwire.ProtocolVersion, Slots: 2}}
			record.Queue = &farmwire.QueueReport{Slots: 2, Hold: tt.hold}
			if err := state.WriteJSON(paths.State, paths.State+".lock", record); err != nil {
				t.Fatal(err)
			}

			got, err := farmStatus(location)

			if err != nil || got["up"] != true {
				t.Fatalf("farmStatus() = %v, %v; want a farm that is up", got, err)
			}
			hold, present := got["hold"]
			if present != (tt.hold != "") || (present && hold != tt.hold) {
				t.Errorf("farmStatus() hold = %v, present %v; want %q, present only when the queue report holds one", hold, present, tt.hold)
			}
		})
	}
}

func TestRereadListenerConfig(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	last := gateslot.Config{Farm: gateslot.FarmConfig{Enabled: true, Listen: "0.0.0.0:7"}}
	template := gateslot.FarmConfig{Enabled: false, Listen: "", Packages: []string{"gcc", "git", "tmux", "jq"}, TierParallel: map[string]map[string]int{}}
	tests := []struct {
		name    string
		hubFile string
		// machineFile is the machine layer's file; empty leaves it absent.
		machineFile string
		want        gateslot.FarmConfig
	}{
		{"AReadableFileIsRead", gateslot.ConfigTemplate(), "", template},
		{"AnEmptyFileKeepsTheLast", "", "", last.Farm},
		{"AWhitespaceFileKeepsTheLast", "\n  \n", "", last.Farm},
		{"AnUnparseableFileKeepsTheLast", "farm: [\n", "", last.Farm},
		{"AnEmptyMachineFileKeepsTheLast", gateslot.ConfigTemplate(), "\n", last.Farm},
		{"ACommentOnlyMachineFileIsRead", gateslot.ConfigTemplate(), "# no key\n", template},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dirs := configengine.Dirs{Anchor: t.TempDir(), Board: t.TempDir()}
			hubFile := configengine.ConfigFile(dirs.Board, configModule)
			if err := os.MkdirAll(filepath.Dir(hubFile), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(hubFile, []byte(tt.hubFile), 0o644); err != nil {
				t.Fatal(err)
			}
			if tt.machineFile != "" {
				machineFile := configengine.MachineFile(dirs.Board, configModule)
				if err := os.MkdirAll(filepath.Dir(machineFile), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(machineFile, []byte(tt.machineFile), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			if got := rereadListenerConfig(dirs, last).Farm; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("rereadListenerConfig().Farm = %+v; want %+v", got, tt.want)
			}
		})
	}
}

func TestListenerDrainCause(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const bound = "0.0.0.0:7"
	paired := gateslot.Config{Farm: gateslot.FarmConfig{Enabled: true, Listen: bound}}
	disabled, moved := paired, paired
	disabled.Farm.Enabled = false
	moved.Farm.Listen = "0.0.0.0:8"
	tests := []struct {
		name     string
		replaced bool
		cfg      gateslot.Config
		digest   string
		// want is what the cause names; empty means no drain.
		want string
	}{
		{"AReplacedBinary", true, paired, "a", "binary was replaced"},
		{"TheFarmTurnedOff", false, disabled, "a", "gate.farm.enabled"},
		{"AnotherListenAddress", false, moved, "a", "gate.farm.listen"},
		{"AnotherToken", false, paired, "b", filepath.Join(".lym", "farm", "token")},
		{"NothingChanged", false, paired, "a", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			drains, cause := listenerDrainCause(tt.replaced, tt.cfg, bound, "a", tt.digest)
			if drains != (tt.want != "") || !strings.Contains(cause, tt.want) || (tt.want == "" && cause != "") {
				t.Errorf("listenerDrainCause() = %v, %q; want a cause naming %q", drains, cause, tt.want)
			}
		})
	}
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
