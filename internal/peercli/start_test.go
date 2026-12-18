// start_test.go covers `lym peer start` over the recorded systemd boundary and temporary directories.

package peercli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
)

// startEnvelope is the part of a start's output the tests read.
type startEnvelope struct {
	Error string `json:"error"`
	Peer  struct {
		Mode      string            `json:"mode"`
		SSHPort   string            `json:"ssh_port"`
		Scripts   map[string]string `json:"scripts"`
		Units     []string          `json:"units"`
		Started   []string          `json:"started"`
		RootSteps []string          `json:"root_steps"`
		Next      string            `json:"next"`
	} `json:"peer"`
}

// start runs `lym peer start` with args and returns the exit code and the decoded output.
func (h *harness) start(t *testing.T, args ...string) (int, startEnvelope) {
	t.Helper()
	code, out := h.run(t, append([]string{"start"}, args...)...)
	var envelope startEnvelope
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		t.Fatalf("start output %q is not JSON: %v", out, err)
	}
	return code, envelope
}

// startServing runs `lym peer start` on a machine whose own-user farm server already runs, so no start probe is reached.
func (h *harness) startServing(t *testing.T) {
	t.Helper()
	h.systemd.SetState(netdirs.OwnFarmServerUnitName, "active")
	if code, got := h.start(t); code != 0 {
		t.Fatalf("start exit = %d, error %q; want 0", code, got.Error)
	}
}

// callsHolding returns the recorded systemd commands that contain every one of words.
func (h *harness) callsHolding(words ...string) []string {
	var held []string
	for _, call := range h.systemd.Calls {
		if !slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(call, word) }) {
			held = append(held, call)
		}
	}
	return held
}

// unitText returns the text of the unit file called name that the machine's start wrote.
func (h *harness) unitText(t *testing.T, name string) string {
	t.Helper()
	text, err := os.ReadFile(filepath.Join(h.unitDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func TestPeerStart(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const wslDistroName = "Ubuntu-24.04"
	inWSL := func(h *harness) {
		h.d.wsl = func() (string, bool) { return wslDistroName, true }
	}

	t.Run("an own-user machine keeps both units, lingers and starts only the peer service, and a second run changes nothing", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, "neve", false)
		h.systemd.SetState(netdirs.OwnFarmServerUnitName, "active")
		h.d.stateEnv = func() []string { return []string{`LYM_STATE_HOME=/srv/my "state" 100%`} }

		code, got := h.start(t)

		if code != 0 || got.Peer.Mode != "own-user" || got.Peer.SSHPort != "22" || got.Peer.Next != "nothing else to do" {
			t.Fatalf("start = exit %d, %+v; want exit 0, own-user mode, port 22 and nothing else to do", code, got)
		}
		service, server := h.unitText(t, netdirs.PeerServiceUnitName), h.unitText(t, netdirs.OwnFarmServerUnitName)
		for _, unit := range []string{service, server} {
			for _, want := range []string{
				`Environment="LYM_STATE_HOME=/srv/my \"state\" 100%%"` + "\n",
				`ExecStart="/opt/operator/lym" farm `,
			} {
				if !strings.Contains(unit, want) {
					t.Errorf("unit = %q; want it to hold %q", unit, want)
				}
			}
		}
		for _, want := range []string{"Restart=always", "RestartPreventExitStatus=3\n"} {
			if !strings.Contains(service, want) {
				t.Errorf("peer service unit = %q; want it to hold %q", service, want)
			}
		}
		for _, want := range []string{"Restart=on-failure", "RestartPreventExitStatus=3 4\n"} {
			if !strings.Contains(server, want) {
				t.Errorf("farm server unit = %q; want it to hold %q", server, want)
			}
		}
		wantCalls := []struct {
			call  string
			times int
		}{
			{"loginctl enable-linger operator", 1},
			{"systemctl --user enable " + netdirs.PeerServiceUnitName, 1},
			{"systemctl --user start " + netdirs.PeerServiceUnitName, 1},
			{"systemctl --user enable " + netdirs.OwnFarmServerUnitName, 0},
			{"systemctl --user start " + netdirs.OwnFarmServerUnitName, 0},
		}
		for _, tt := range wantCalls {
			if held := h.callsHolding(tt.call); len(held) != tt.times {
				t.Errorf("recorded calls holding %q = %q; want %d", tt.call, held, tt.times)
			}
		}
		if !h.record(t).PeerService {
			t.Error("record.PeerService = false after a start; want true")
		}

		before := len(h.systemd.Calls)
		code, again := h.start(t)
		if code != 0 || again.Peer.Next != "nothing else to do" {
			t.Fatalf("second start = exit %d, %+v; want exit 0 and nothing else to do", code, again)
		}
		for _, call := range h.systemd.Calls[before:] {
			if strings.Contains(call, " enable") || strings.Contains(call, " start ") || strings.Contains(call, "daemon-reload") {
				t.Errorf("second start ran %q; want only reads", call)
			}
		}
		for _, line := range again.Peer.Started {
			if strings.Contains(line, "outside") {
				t.Errorf("start line %q names a process outside its unit; want none", line)
			}
		}
	})

	t.Run("a tent refuses it and leaves the record, and a strand does not", func(t *testing.T) {
		t.Parallel()
		tent := newHarness(t, "neve", true)
		tent.d.inTent = func() bool { return true }
		code, got := tent.start(t)
		if code == 0 || !strings.Contains(got.Error, "outside the tent") {
			t.Errorf("start in a tent = exit %d, error %q; want a refusal naming a shell outside the tent", code, got.Error)
		}
		if diff := cmp.Diff(peerengine.Record{}, tent.record(t)); diff != "" || len(tent.systemd.Calls) != 0 {
			t.Errorf("a refused start changed the record (-want +got):\n%s\nor ran %q", diff, tent.systemd.Calls)
		}

		strand := newHarness(t, "neve", true)
		strand.d.strandName = func() string { return "weaver-1" }
		if code, got := strand.start(t); code != 0 {
			t.Errorf("start under a strand = exit %d, error %q; want 0", code, got.Error)
		}
	})

	t.Run("WSL with no distribution name is refused naming wsl.exe", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, "neve", true)
		h.d.wsl = func() (string, bool) { return "", true }
		code, got := h.start(t)
		if code == 0 || !strings.Contains(got.Error, "wsl.exe -d <distro>") {
			t.Errorf("start = exit %d, error %q; want a refusal naming `wsl.exe -d <distro>`", code, got.Error)
		}
		// An own-user machine gets no Windows script, so it needs no distribution name.
		if code, out := h.run(t, "serve", "on", "--own-user"); code != 0 {
			t.Fatalf("serve on --own-user exit = %d, output %q; want 0", code, out)
		}
		h.startServing(t)
	})

	t.Run("a recorded own-user mode and a serve off stay, and serve off starts no farm server", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, "neve", true)
		for _, args := range [][]string{{"serve", "on", "--own-user"}, {"serve", "off"}} {
			if code, out := h.run(t, args...); code != 0 {
				t.Fatalf("%v exit = %d, output %q; want 0", args, code, out)
			}
		}

		code, got := h.start(t)

		record := h.record(t)
		if code != 0 || record.Mode != peerengine.ModeOwnUser || !record.ServingOff {
			t.Errorf("start = exit %d, error %q, record mode %q, serving off %v; want 0, own-user and a serve off kept",
				code, got.Error, record.Mode, record.ServingOff)
		}
		if held := h.callsHolding("start " + netdirs.OwnFarmServerUnitName); len(held) != 0 {
			t.Errorf("a serve off ran %q; want no farm server start", held)
		}
	})

	t.Run("a machine that refuses lingering names the root step", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, "neve", true)
		h.systemd.RefuseLinger()
		code, got := h.start(t)
		if want := "loginctl enable-linger operator"; code != 0 || !strings.Contains(got.Peer.Next, want) {
			t.Errorf("start = exit %d, next %q; want it to name `%s`", code, got.Peer.Next, want)
		}
	})

	t.Run("after a start a farm-user machine's offer names the farm user and port, 2222 and no host in WSL", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			wsl  bool
			// want is the offer's destination, with a placeholder host filled in for an offer that names none.
			want string
		}{
			{"OffWSL", false, "ssh://lymfarm@" + harnessAddress + ":22"},
			{"InWSL", true, "ssh://lymfarm@windows-host:2222"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newHarness(t, "neve", true)
				if tt.wsl {
					inWSL(h)
				}
				if code, got := h.start(t); code != 0 {
					t.Fatalf("start exit = %d, error %q; want 0", code, got.Error)
				}

				offer, err := peerengine.ReadOffer(h.offerToken(t, "septim"))

				if err != nil {
					t.Fatal(err)
				}
				if got := offer.WithHost("windows-host").SSH; got != tt.want {
					t.Errorf("offer destination = %q; want %q", got, tt.want)
				}
				if _, err := os.Stat(h.dirs.SetupScriptPath()); err != nil {
					t.Errorf("the peer setup script is missing after a start: %v", err)
				}
			})
		}
	})

	t.Run("WSL with no farm user records no mode and names the Windows script, and with a farm user it names both scripts", func(t *testing.T) {
		t.Parallel()
		bare := newHarness(t, "neve", false)
		inWSL(bare)
		code, got := bare.start(t)
		record := bare.record(t)
		if code != 0 || record.Mode != "" || record.PeerService || got.Peer.Scripts["windows"] == "" || got.Peer.Scripts["peer_setup"] != "" {
			t.Errorf("start = exit %d, error %q, record mode %q, peer service %v, scripts %v; "+
				"want only the Windows script written and no mode or service", code, got.Error, record.Mode, record.PeerService, got.Peer.Scripts)
		}
		if len(got.Peer.RootSteps) != 1 || !strings.HasPrefix(got.Peer.RootSteps[0], "Windows script") || len(bare.systemd.Calls) != 0 {
			t.Errorf("start root steps = %q, calls %q; want the Windows script alone and nothing started", got.Peer.RootSteps, bare.systemd.Calls)
		}

		farm := newHarness(t, "neve", true)
		inWSL(farm)
		code, got = farm.start(t)
		if want := `\\wsl.localhost\` + wslDistroName + `\`; !strings.HasPrefix(got.Peer.Scripts["windows_host"], want) {
			t.Errorf("start scripts = %v; want the Windows script's path on the Windows host, under %s", got.Peer.Scripts, want)
		}
		if code != 0 || got.Peer.SSHPort != "2222" || len(got.Peer.RootSteps) != 2 ||
			!strings.Contains(got.Peer.RootSteps[1], "sudo sh "+farm.dirs.SetupScriptPath()) {
			t.Errorf("start = exit %d, port %q, root steps %q; want port 2222 and the Windows script then `sudo sh` of the peer setup script",
				code, got.Peer.SSHPort, got.Peer.RootSteps)
		}
	})
}
